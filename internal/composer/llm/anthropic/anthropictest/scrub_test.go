package anthropictest_test

import (
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
)

const stream = `event: message_start
data: {"type":"message_start","message":{"id":"msg_01XyZabc123456789","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"usage":{"input_tokens":5,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_01ABCdef","name":"count_audience","input":{}}}

event: message_stop
data: {"type":"message_stop"}

`

func TestScrub_RemovesWhatIdentifiesTheRequestAndKeepsTheRest(t *testing.T) {
	dirty := strings.Replace(stream, `"model"`, `"request_id":"req_011CSHoEeqs5C35K2UUqR7Fy","organization_id":"org_0123456789abcdef","workspace_id":"wrkspc_011CZkZaBF1tNoB5wlCeusgy","model"`, 1)

	got, err := anthropictest.ScrubCassette([]byte(dirty), "sk-ant-api03-secret")

	if err != nil {
		t.Fatalf("ScrubCassette: %v", err)
	}
	for _, leaked := range []string{"msg_01XyZ", "req_011CSH", "org_0123", "wrkspc_011C"} {
		if strings.Contains(string(got), leaked) {
			t.Errorf("%q survived the scrub:\n%s", leaked, got)
		}
	}
	for _, kept := range []string{`"id":"msg_cassette"`, `"toolu_01ABCdef"`, `"name":"count_audience"`, "event: message_stop"} {
		if !strings.Contains(string(got), kept) {
			t.Errorf("%q was removed:\n%s", kept, got)
		}
	}
	if !strings.Contains(string(got), "request_id") {
		t.Error("the field names must stay, only their values go, so that the stream still decodes")
	}
}

// A key in a stream is not scrubbed away: it is a reason not to write the
// file at all.
func TestScrub_RefusesAStreamThatHoldsAKey(t *testing.T) {
	tests := map[string]string{
		"the configured key":   strings.Replace(stream, "claude-opus-5-5", "echo sk-ant-api03-secret", 1),
		"any Anthropic key":    strings.Replace(stream, "claude-opus-5-5", "sk-ant-api03-anotherkey", 1),
		"a bearer credential":  strings.Replace(stream, "claude-opus-5-5", "Bearer abcdef", 1),
		"an authorization key": strings.Replace(stream, "claude-opus-5-5", "x-api-key: abc", 1),
	}
	for name, dirty := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := anthropictest.ScrubCassette([]byte(dirty), "sk-ant-api03-secret")

			if err == nil {
				t.Errorf("a stream with %s was accepted:\n%s", name, got)
			}
			if err != nil && strings.Contains(err.Error(), "sk-ant-api03-secret") {
				t.Errorf("the error repeats the secret: %v", err)
			}
		})
	}
}

func TestScrub_RefusesAnIncompleteStream(t *testing.T) {
	cut, _, _ := strings.Cut(stream, "event: message_stop")

	if _, err := anthropictest.ScrubCassette([]byte(cut), ""); err == nil {
		t.Error("a stream without message_stop was accepted; a cassette must be a whole response")
	}
}
