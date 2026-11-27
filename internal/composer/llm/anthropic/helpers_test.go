package anthropic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

// fakeKey is recognisable on purpose: a test that finds it anywhere it should
// not be has found a leak.
const fakeKey = "sk-ant-api03-FAKEKEY-must-never-leak-0123456789abcdef"

// waitBudget bounds every wait on the fake server. A healthy call takes
// milliseconds; the bound only stops a broken one from hanging the suite.
const waitBudget = 20 * time.Second

// logSink is a log destination that is safe to read while the client writes.
type logSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logSink) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logSink) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// newClient is a client pointed at the fake server.
func newClient(t *testing.T, srv *anthropictest.Server, mods ...func(*anthropic.Options)) *anthropic.Client {
	t.Helper()
	o := anthropic.Options{APIKey: config.Secret(fakeKey), Model: "claude-test-1", BaseURL: srv.URL}
	for _, m := range mods {
		m(&o)
	}
	c, err := anthropic.New(o)
	if err != nil {
		t.Fatalf("anthropic.New: %v", err)
	}
	return c
}

// fixture reads a hand-written stream from testdata.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // a fixed path under testdata
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func deadline(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
	t.Cleanup(cancel)
	return ctx
}

// kv is one property of an ordered object: a plain map would encode its keys
// alphabetically, and the composer's schemas rely on the order surviving to
// the provider.
type kv struct {
	Name   string
	Schema any
}

// ordered is an object schema's "properties" that keeps its order.
type ordered []kv

func (o ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, p := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		name, _ := json.Marshal(p.Name)
		schema, err := json.Marshal(p.Schema)
		if err != nil {
			return nil, err
		}
		b.Write(name)
		b.WriteByte(':')
		b.Write(schema)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// testTools are three tools shaped like the composer's: strict, one that
// streams its input eagerly, and a schema whose properties are not in
// alphabetical order.
func testTools() []llm.Tool {
	return []llm.Tool{
		{
			Name: "count_audience", Description: "Count who a rule reaches.", Strict: true,
			Schema: map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"rule"},
				"properties": ordered{{"rule", map[string]any{"type": "string"}}},
			},
		},
		{
			Name: "ask_marketer", Description: "Ask one question & end the turn <now>.", Strict: true,
			Schema: map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"question"},
				"properties": ordered{{"question", map[string]any{"type": "string"}}},
			},
		},
		{
			Name: "propose_campaign", Description: "Submit the proposal.", Strict: true, EagerInputStreaming: true,
			Schema: map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"name", "rule", "channels"},
				"properties": ordered{
					{"name", map[string]any{"type": "string"}},
					{"rule", map[string]any{"type": "string"}},
					{"channels", map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"sms", "email"}}}},
					{"audience_summary", map[string]any{"type": "string"}},
				},
			},
		},
	}
}

func userText(s string) llm.Message {
	return llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockText, Text: s}}}
}

// baseRequest is a first turn of a conversation.
func baseRequest() llm.TurnRequest {
	return llm.TurnRequest{
		System:    "You compose campaigns.",
		Tools:     testTools(),
		Messages:  []llm.Message{userText("Send a reminder to Istanbul customers.")},
		MaxTokens: 16000,
		Effort:    "medium",
	}
}

// okStream is the shortest valid reply.
func okStream() anthropictest.Reply { return anthropictest.SSE(okStreamEvents()) }

func okStreamEvents() []byte {
	return anthropictest.NewStream(anthropictest.Usage{Input: 10}, "").Text("ok").End("end_turn", 2)
}

// decode parses a JSON body into a generic value.
func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	return m
}

// sub digs a path of object keys and array indexes out of a decoded body and
// returns nil when any step is missing.
func sub(v any, path ...any) any {
	for _, step := range path {
		switch k := step.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = m[k]
		case int:
			a, ok := v.([]any)
			if !ok || k >= len(a) {
				return nil
			}
			v = a[k]
		}
	}
	return v
}

func has(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

// compact re-encodes JSON the way the SDK does on the way out: compact, with
// HTML escaping on.
func compact(t *testing.T, raw []byte) []byte {
	t.Helper()
	out, err := json.Marshal(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	return out
}
