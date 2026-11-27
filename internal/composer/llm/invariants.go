package llm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// CheckInvariants checks the requests of one conversation, in order, against
// the rules a real provider enforces, and names every violation it finds
// (joined, one per line). A scripted mock records requests and a test runs
// this over them, so a loop bug that a real API would answer with a 400, or
// with silently dropped thinking, fails offline.
//
// The rules:
//  1. System and Tools are byte-identical in every request: a thinking
//     block's signature binds them.
//  2. Each request extends the one before it: the earlier messages are a
//     prefix, assistant content byte for byte. An identical request is fine,
//     it is a re-issue after max_tokens or invalid tool input.
//  3. An assistant message with tool_use blocks is followed by a user message
//     that starts with exactly one tool_result per tool_use, in the same
//     order. Text may only follow the results.
//  4. A tool_result answers a tool_use of the assistant message right before
//     it.
//  5. A system message, the append-only way to add context to a
//     conversation, follows a user message and is the last entry or is
//     followed by an assistant message. It holds text only: results are
//     user content.
func CheckInvariants(reqs []TurnRequest) error {
	v := &violations{seen: make(map[string]bool)}
	for i, r := range reqs {
		if i > 0 {
			v.frozen(i, reqs[0], r)
			v.appendOnly(i, reqs[i-1], r)
		}
		v.turnTaking(i, r.Messages)
		v.systemPlacement(i, r.Messages)
	}
	return v.err()
}

type violations struct {
	errs []error
	seen map[string]bool
}

func (v *violations) err() error { return errors.Join(v.errs...) }

// add records a violation under the request that first shows it.
func (v *violations) add(request int, format string, args ...any) {
	v.errs = append(v.errs, fmt.Errorf("request %d: "+format, append([]any{request}, args...)...))
}

// addOnce is add for violations of a message, which every later request
// repeats because it carries the same history.
func (v *violations) addOnce(request int, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if v.seen[msg] {
		return
	}
	v.seen[msg] = true
	v.add(request, "%s", msg)
}

// frozen is rule 1.
func (v *violations) frozen(i int, first, r TurnRequest) {
	if r.System != first.System {
		v.add(i, "system prompt differs from request 0; it must stay byte-identical for the whole conversation")
	}
	a, errA := json.Marshal(first.Tools)
	b, errB := json.Marshal(r.Tools)
	if errA != nil || errB != nil {
		v.add(i, "tools cannot be encoded for comparison: %v", errors.Join(errA, errB))
		return
	}
	if !bytes.Equal(a, b) {
		v.add(i, "tools differ from request 0; they must stay byte-identical for the whole conversation")
	}
}

// appendOnly is rule 2.
func (v *violations) appendOnly(i int, prev, cur TurnRequest) {
	if len(cur.Messages) < len(prev.Messages) {
		v.add(i, "%d messages, fewer than the %d of request %d: history is append-only", len(cur.Messages), len(prev.Messages), i-1)
	}
	for j := range min(len(prev.Messages), len(cur.Messages)) {
		if d := diffMessage(prev.Messages[j], cur.Messages[j]); d != "" {
			v.add(i, "messages[%d] was edited since request %d: %s; earlier messages must never change", j, i-1, d)
		}
	}
}

// diffMessage says how two messages differ, or returns "" when they are equal.
func diffMessage(a, b Message) string {
	switch {
	case a.Role != b.Role:
		return fmt.Sprintf("role %q became %q", a.Role, b.Role)
	case !bytes.Equal(a.Raw, b.Raw):
		return fmt.Sprintf("raw content differs at byte %d (assistant turns must be replayed byte for byte)", firstDiff(a.Raw, b.Raw))
	case !slices.EqualFunc(a.Blocks, b.Blocks, equalBlock):
		return "blocks differ"
	}
	return ""
}

func equalBlock(a, b Block) bool {
	return a.Type == b.Type && a.Text == b.Text && a.ToolUseID == b.ToolUseID && a.ToolName == b.ToolName &&
		bytes.Equal(a.Input, b.Input) && a.Content == b.Content && a.IsError == b.IsError
}

func firstDiff(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

// turnTaking is rules 3 and 4, over one request's messages.
func (v *violations) turnTaking(i int, msgs []Message) {
	// toolUses[j] holds the tool_use IDs of assistant message j; unreadable[j]
	// marks one whose raw content could not be parsed, so that what follows
	// it is not blamed for IDs nobody could read.
	toolUses := make([][]string, len(msgs))
	unreadable := make([]bool, len(msgs))
	for j, m := range msgs {
		if m.Role != RoleAssistant {
			continue
		}
		ids, err := toolUseIDs(m.Raw)
		if err != nil {
			unreadable[j] = true
			v.addOnce(i, "messages[%d]: assistant raw content is not a JSON array of content blocks: %v", j, err)
			continue
		}
		toolUses[j] = ids
	}

	for j, m := range msgs {
		if want := toolUses[j]; len(want) > 0 {
			switch {
			case j+1 >= len(msgs):
				v.addOnce(i, "messages[%d]: assistant tool_use has no following message, so its tool_results are missing", j)
			case msgs[j+1].Role != RoleUser:
				v.addOnce(i, "messages[%d]: an assistant message with tool_use must be followed by a user message, got %q", j, msgs[j+1].Role)
			default:
				v.results(i, j+1, want, msgs[j+1].Blocks)
			}
		}

		var before []string
		if j > 0 {
			if unreadable[j-1] {
				continue
			}
			before = toolUses[j-1]
		}
		for _, b := range m.Blocks {
			if b.Type == BlockToolResult && !slices.Contains(before, b.ToolUseID) {
				v.addOnce(i, "messages[%d]: tool_result for %s matches no tool_use of the assistant message before it", j, b.ToolUseID)
			}
		}
	}
}

// systemPlacement is rule 5, over one request's messages.
func (v *violations) systemPlacement(i int, msgs []Message) {
	for j, m := range msgs {
		if m.Role != RoleSystem {
			continue
		}
		switch {
		case j == 0:
			v.addOnce(i, "messages[%d]: a system message must follow a user message, but it is the first message", j)
		case msgs[j-1].Role != RoleUser:
			v.addOnce(i, "messages[%d]: a system message must follow a user message, but it follows a %s message", j, msgs[j-1].Role)
		}
		if j+1 < len(msgs) && msgs[j+1].Role != RoleAssistant {
			v.addOnce(i, "messages[%d]: a system message must be the last entry or be followed by an assistant message, but it is followed by a %s message", j, msgs[j+1].Role)
		}
		for _, b := range m.Blocks {
			if b.Type != BlockText {
				v.addOnce(i, "messages[%d]: a system message holds a %s block; only text is allowed", j, b.Type)
			}
		}
	}
}

// results checks that blocks (message j) lead with one tool_result per
// wanted ID, in order.
func (v *violations) results(i, j int, want []string, blocks []Block) {
	var got []string
	firstOther := -1
	misplaced := false
	for k, b := range blocks {
		switch {
		case b.Type == BlockToolResult:
			got = append(got, b.ToolUseID)
			misplaced = misplaced || firstOther >= 0
		case firstOther < 0:
			firstOther = k
		}
	}
	if misplaced {
		v.addOnce(i, "messages[%d]: a %s block comes before some tool_results; the results must come first", j, blocks[firstOther].Type)
	}

	count := make(map[string]int, len(got))
	for _, id := range got {
		count[id]++
	}
	var present []string
	for _, id := range want {
		if count[id] == 0 {
			v.addOnce(i, "messages[%d]: missing tool_result for tool_use %s", j, id)
			continue
		}
		present = append(present, id)
		if count[id] > 1 {
			v.addOnce(i, "messages[%d]: duplicate tool_result for tool_use %s", j, id)
		}
	}

	// Unknown IDs are rule 4's to report; here only the order of the known ones.
	inOrder := slices.DeleteFunc(dedupe(got), func(id string) bool { return !slices.Contains(want, id) })
	if !slices.Equal(inOrder, present) {
		v.addOnce(i, "messages[%d]: tool_results are out of order: got %s, want %s",
			j, strings.Join(inOrder, ", "), strings.Join(present, ", "))
	}
}

// dedupe drops repeated IDs, keeping the first of each.
func dedupe(ids []string) []string {
	var out []string
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// toolUseIDs reads the IDs of the tool_use blocks of an assistant message's
// raw content.
func toolUseIDs(raw json.RawMessage) ([]string, error) {
	var blocks []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, err
	}
	if blocks == nil {
		return nil, errors.New("not a JSON array")
	}
	var ids []string
	for _, b := range blocks {
		if b.Type == string(BlockToolUse) {
			ids = append(ids, b.ID)
		}
	}
	return ids, nil
}
