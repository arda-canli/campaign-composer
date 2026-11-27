package composer

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// maxTextRunes is the longest brief, message or answer.
const maxTextRunes = 1000

// answeredResult is what ask_marketer gets back when the marketer answers.
// It is neutral on purpose: the answer is the marketer's own text and goes
// in a text block after the results, never inside a tool_result, where the
// model may read it as untrusted tool output.
const answeredResult = `{"status":"answered","note":"the marketer's answer is in their message below"}`

// nudge is sent once when Claude ends its turn without calling a tool: the
// marketer sees none of its text, so only a tool call counts.
const nudge = "The marketer sees none of your text. Call propose_campaign now with the proposal, or ask_marketer with one question if you cannot propose."

// start builds the messages a run adds before the model is called, and
// checks the input. The conversation is append-only and its prefix frozen, so
// the facts that change (the date, the CRM's size) are never edited into
// earlier messages: they come as role=system messages placed after the user
// message, where the provider allows them.
func (r *run) start() ([]llm.Message, *Failure) {
	in := r.in
	text := strings.TrimSpace(in.Text)
	switch {
	case in.Kind != KindBrief && in.Kind != KindMessage && in.Kind != KindAnswer:
		return nil, &Failure{Code: CodeInvalidInput, Message: msgInternal}
	case text == "":
		return nil, &Failure{Code: CodeInvalidInput, Message: "There is nothing to send: write a brief or a message first."}
	case utf8.RuneCountInString(text) > maxTextRunes:
		return nil, &Failure{Code: CodeInputTooLong, Message: msgTooLong}
	}

	if in.Kind == KindBrief {
		if len(in.History) > 0 || len(in.Owed) > 0 {
			return nil, &Failure{Code: CodeInvalidInput, Message: msgInternal}
		}
		return []llm.Message{
			userText("The marketer's brief:\n" + text),
			// A system message, so it carries system authority and the
			// marketer's text cannot imitate it.
			systemText(r.e.briefContext(in)),
		}, nil
	}

	if len(in.History) == 0 {
		return nil, &Failure{Code: CodeInvalidInput, Message: msgInternal}
	}
	if err := owedMatches(in.History, in.Owed); err != nil {
		return nil, &Failure{Code: CodeInvalidInput, Message: msgInternal}
	}

	blocks := make([]llm.Block, 0, len(in.Owed)+2)
	for _, o := range in.Owed {
		content := o.Content
		if o.Fill && content == "" {
			if in.Kind != KindAnswer || o.ToolName != toolAsk {
				return nil, &Failure{Code: CodeOwedUnfilled, Message: msgInternal}
			}
			content = answeredResult
		}
		blocks = append(blocks, llm.Block{Type: llm.BlockToolResult, ToolUseID: o.ToolUseID, Content: content, IsError: o.IsError})
	}
	if len(in.Edits) > 0 {
		blocks = append(blocks, llm.Block{Type: llm.BlockText, Text: editsText(in.Edits)})
	}
	lead := "The marketer says:\n"
	if in.Kind == KindAnswer {
		lead = "The marketer answers your question:\n"
	}
	blocks = append(blocks, llm.Block{Type: llm.BlockText, Text: lead + text})

	msgs := []llm.Message{{Role: llm.RoleUser, Blocks: blocks}}
	if in.Today.Format(time.DateOnly) != in.LastToday.Format(time.DateOnly) {
		msgs = append(msgs, systemText("Today is "+in.Today.Format(time.DateOnly)+"."))
	}
	return msgs, nil
}

func userText(s string) llm.Message {
	return llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockText, Text: s}}}
}

func systemText(s string) llm.Message {
	return llm.Message{Role: llm.RoleSystem, Blocks: []llm.Block{{Type: llm.BlockText, Text: s}}}
}

// editsText tells Claude what the marketer changed by hand, so it refines
// what is on the screen and not what it wrote.
func editsText(edits []Edit) string {
	var b strings.Builder
	b.WriteString("The marketer edited the draft since your last proposal:")
	for _, e := range edits {
		fmt.Fprintf(&b, "\n- %s: %s → %s", e.Field, strconv.Quote(e.Before), strconv.Quote(e.After))
	}
	return b.String()
}

// briefContext is the facts a brief starts with. The catalog's values are
// listed as the CRM gave them.
func (e *Engine) briefContext(in RunInput) string {
	cat := e.opts.Catalog
	lines := []string{"Today is " + in.Today.Format(time.DateOnly) + "."}
	if in.CustomerCount > 0 {
		lines = append(lines, "The CRM holds "+groupThousands(in.CustomerCount)+" customers.")
	}
	for _, a := range cat.Attributes {
		if a.Name == "city" && len(a.Values) > 0 {
			lines = append(lines, "Cities with customers: "+strings.Join(a.Values, ", ")+".")
		}
	}
	if len(cat.Events) > 0 {
		names := make([]string, len(cat.Events))
		for i, ev := range cat.Events {
			names[i] = ev.Name
		}
		lines = append(lines, "Events recorded: "+strings.Join(names, ", ")+".")
	}
	if cat.MaxCustomerIDs >= 1 {
		lines = append(lines, fmt.Sprintf("A rule may name at most %d customers by id (customer condition).", cat.MaxCustomerIDs))
	}
	return strings.Join(lines, "\n")
}

// groupThousands writes 5000 as "5,000". n is positive.
func groupThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// owedMatches checks that the results owed are exactly one per tool_use of
// the history's last assistant message, in order. A mismatch is the caller's
// bug, and caught here it fails with a code instead of as a 400 from the
// provider.
func owedMatches(history []llm.Message, owed []Owed) error {
	last := history[len(history)-1]
	if last.Role != llm.RoleAssistant {
		return fmt.Errorf("the history ends with a %s message, not an assistant turn", last.Role)
	}
	var blocks []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal(last.Raw, &blocks); err != nil {
		return fmt.Errorf("the last assistant message is unreadable: %w", err)
	}
	var want []string
	for _, b := range blocks {
		if b.Type == string(llm.BlockToolUse) {
			want = append(want, b.ID)
		}
	}
	got := make([]string, len(owed))
	for i, o := range owed {
		got[i] = o.ToolUseID
	}
	if !slices.Equal(want, got) {
		return fmt.Errorf("owed results %v do not match the tool_use blocks %v", got, want)
	}
	return nil
}
