package anthropic_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
)

// assistantRaw is what a turn of this client returns, as the stored
// conversation holds it: a thinking block that is empty but signed, text with
// the characters the SDK would escape on the way out (< & and U+2028), as
// encoding/json writes them, and a tool call. Keys are not alphabetical and
// the text is not ASCII, so a re-marshal through a map or a typed struct would
// show.
const assistantRaw = `[{"type":"thinking","thinking":"","signature":"EqQBCkYIAxgCIkB+/Zz9=="},` +
	`{"type":"text","text":"İstanbul \u003c 30 \u0026 şimdi\u2028bitti"},` +
	`{"type":"tool_use","id":"toolu_01A","name":"count_audience","input":{"rule":"{\"conditions\":[]}","note":"\u003cb\u003e"}},` +
	`{"type":"tool_use","id":"toolu_01B","name":"ask_marketer","input":{"question":"Hangi yaka?"}}]`

func toolResultBlock(id, content string, isError bool) llm.Block {
	return llm.Block{Type: llm.BlockToolResult, ToolUseID: id, Content: content, IsError: isError}
}

func systemText(s string) llm.Message {
	return llm.Message{Role: llm.RoleSystem, Blocks: []llm.Block{{Type: llm.BlockText, Text: s}}}
}

// conversation is a brief with its context, an assistant turn of two tool
// calls, the results and the marketer's answer, and a date line after them.
func conversation() []llm.Message {
	return []llm.Message{
		userText("Send a reminder to Istanbul customers."),
		systemText("Today is 2026-11-27. 5000 customers."),
		{Role: llm.RoleAssistant, Raw: json.RawMessage(assistantRaw)},
		{Role: llm.RoleUser, Blocks: []llm.Block{
			toolResultBlock("toolu_01A", `{"total":1284}`, false),
			toolResultBlock("toolu_01B", `{"status":"answered"}`, false),
			{Type: llm.BlockText, Text: "Sadece Avrupa yakası."},
		}},
		systemText("Today is 2026-11-28."),
	}
}

// Row 2: user text, tool results in the order given with is_error only when
// true, and role "system" entries where the conversation has them.
func TestMessages_UserSystemAndToolResultsAreSentAsGiven(t *testing.T) {
	req := baseRequest()
	req.Messages = conversation()

	r := send(t, req)
	msgs, _ := decode(t, r.Body)["messages"].([]any)

	wantRoles := []string{"user", "system", "assistant", "user", "system"}
	var roles []string
	for _, m := range msgs {
		role, _ := sub(m, "role").(string)
		roles = append(roles, role)
	}
	if diff := cmp.Diff(wantRoles, roles); diff != "" {
		t.Fatalf("roles (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]any{map[string]any{"type": "text", "text": "Send a reminder to Istanbul customers."}}, sub(msgs, 0, "content")); diff != "" {
		t.Errorf("the user message (-want +got):\n%s", diff)
	}
	// A system message is typed role "system" with text blocks: the API
	// requires it to follow a user message and to be last or followed by an
	// assistant turn, which CheckInvariants checks for the engine's requests.
	wantContext := map[string]any{"role": "system", "content": []any{map[string]any{"type": "text", "text": "Today is 2026-11-27. 5000 customers."}}}
	if diff := cmp.Diff(wantContext, msgs[1]); diff != "" {
		t.Errorf("the context message (-want +got):\n%s", diff)
	}
	wantDate := map[string]any{"role": "system", "content": []any{map[string]any{"type": "text", "text": "Today is 2026-11-28."}}}
	if diff := cmp.Diff(wantDate, msgs[4]); diff != "" {
		t.Errorf("the date message (-want +got):\n%s", diff)
	}

	wantAnswer := []any{
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_01A", "content": []any{map[string]any{"type": "text", "text": `{"total":1284}`}}},
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_01B", "content": []any{map[string]any{"type": "text", "text": `{"status":"answered"}`}}},
		map[string]any{"type": "text", "text": "Sadece Avrupa yakası."},
	}
	if diff := cmp.Diff(wantAnswer, sub(msgs, 3, "content")); diff != "" {
		t.Errorf("the results and the answer (-want +got); results first, in order, is_error absent when false:\n%s", diff)
	}
}

func TestMessages_AnErrorResultCarriesIsErrorAndOnlyAnErrorDoes(t *testing.T) {
	req := baseRequest()
	req.Messages = []llm.Message{
		userText("brief"),
		{Role: llm.RoleAssistant, Raw: json.RawMessage(assistantRaw)},
		{Role: llm.RoleUser, Blocks: []llm.Block{
			toolResultBlock("toolu_01A", `{"issues":[{"field":"sms_body"}]}`, true),
			toolResultBlock("toolu_01B", `{"status":"answered"}`, false),
		}},
	}

	r := send(t, req)

	results, _ := sub(decode(t, r.Body), "messages", 2, "content").([]any)
	if len(results) != 2 {
		t.Fatalf("%d result blocks, want 2: %v", len(results), results)
	}
	first, _ := results[0].(map[string]any)
	second, _ := results[1].(map[string]any)
	if first["is_error"] != true {
		t.Errorf("the failed result has is_error = %v, want true", first["is_error"])
	}
	if has(second, "is_error") {
		t.Errorf("a successful result carries is_error = %v; it is sent only when true", second["is_error"])
	}
}

// Row 2: the assistant turn is in the request body byte for byte. A thinking
// signature binds the prefix, so a replay that reorders keys or writes the
// text differently is a defect even if the API accepted it. The raw override
// of the SDK compacts with HTML escaping, so the stored form is the one
// encoding/json writes by default and the pass changes nothing.
func TestMessages_AnAssistantTurnIsReplayedByteForByte(t *testing.T) {
	req := baseRequest()
	req.Messages = conversation()

	r := send(t, req)

	if !bytes.Contains(r.Body, []byte(assistantRaw)) {
		t.Errorf("the stored assistant content is not in the request body byte for byte\ncontent: %s\nbody:    %s", assistantRaw, r.Body)
	}
	// The same bytes must be the ones the client itself would have returned:
	// a stored turn goes through encoding/json's defaults unchanged.
	if !bytes.Equal(compact(t, []byte(assistantRaw)), []byte(assistantRaw)) {
		t.Fatal("the test's own content is not in encoding/json's default form; fix the fixture")
	}
}

func TestMessages_ReplayWithoutTheCharactersTheSDKEscapes(t *testing.T) {
	raw := `[{"type":"thinking","thinking":"","signature":"sig"},{"type":"text","text":"Merhaba, sepetin seni bekliyor."}]`
	req := baseRequest()
	req.Messages = []llm.Message{userText("brief"), {Role: llm.RoleAssistant, Raw: json.RawMessage(raw)}, userText("again")}

	r := send(t, req)

	if !bytes.Contains(r.Body, []byte(raw)) {
		t.Errorf("content not replayed byte for byte\ncontent: %s\nbody:    %s", raw, r.Body)
	}
}

// What cannot be sent is refused before any request: each is a bug of the
// caller, and the API would answer with a 400 or, worse, accept it.
func TestMessages_ShapesThatCannotBeValidAreRefusedBeforeSending(t *testing.T) {
	tests := []struct {
		name string
		msgs []llm.Message
	}{
		{"no messages", nil},
		{"an empty user message", []llm.Message{{Role: llm.RoleUser}}},
		{"a tool_use block in a user message", []llm.Message{{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockToolUse, ToolUseID: "t", ToolName: "n"}}}}},
		{"an empty system message", []llm.Message{userText("x"), {Role: llm.RoleSystem}}},
		{"a tool_result in a system message", []llm.Message{userText("x"), {Role: llm.RoleSystem, Blocks: []llm.Block{toolResultBlock("t", "{}", false)}}}},
		{"an assistant message without Raw", []llm.Message{userText("x"), {Role: llm.RoleAssistant}}},
		{"an assistant message whose Raw is not an array", []llm.Message{userText("x"), {Role: llm.RoleAssistant, Raw: json.RawMessage(`{"type":"text"}`)}}},
		{"an assistant message whose Raw is not JSON", []llm.Message{userText("x"), {Role: llm.RoleAssistant, Raw: json.RawMessage(`[{"type":"text"`)}}},
		{"an unknown role", []llm.Message{{Role: "tool"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := anthropictest.Start(t)
			c := newClient(t, srv)
			req := baseRequest()
			req.Messages = tc.msgs

			_, err := c.Turn(deadline(t), req, nil)

			var api *llm.APIError
			if !errors.As(err, &api) || api.Kind != llm.ErrInvalidRequest {
				t.Errorf("err = %v, want an invalid-request error", err)
			}
			if n := len(srv.Requests()); n != 0 {
				t.Errorf("%d requests were sent", n)
			}
		})
	}
}

func TestRequest_TheToolsAndSystemDoNotChangeAcrossTurns(t *testing.T) {
	srv := anthropictest.Start(t)
	srv.Enqueue(okStream(), okStream())
	c := newClient(t, srv)
	first := baseRequest()
	second := baseRequest()
	second.Messages = append(second.Messages, llm.Message{Role: llm.RoleAssistant, Raw: json.RawMessage(assistantRaw)},
		llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{toolResultBlock("toolu_01A", "{}", false), toolResultBlock("toolu_01B", "{}", false)}})

	for _, req := range []llm.TurnRequest{first, second} {
		if _, err := c.Turn(deadline(t), req, nil); err != nil {
			t.Fatal(err)
		}
	}

	reqs := srv.Requests()
	a, b := decode(t, reqs[0].Body), decode(t, reqs[1].Body)
	for _, key := range []string{"system", "tools", "thinking", "output_config", "cache_control", "model"} {
		if diff := cmp.Diff(a[key], b[key]); diff != "" {
			t.Errorf("%s changed between turns (-first +second); the cached prefix would be lost:\n%s", key, diff)
		}
	}
	if diff := cmp.Diff(sub(a, "messages", 0), sub(b, "messages", 0)); diff != "" {
		t.Errorf("the first message changed between turns (-first +second); history is append-only:\n%s", diff)
	}
}
