package anthropic_test

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
)

// Row 7: whatever happens to a request, no log line and no error string holds
// the key, even when the API echoes it back, nor the prompt or the completion.
func TestSecrets_NeitherTheKeyNorTheTextReachALogOrAnError(t *testing.T) {
	const brief = "BRIEF-TEXT-sepetine-urun-ekleyip-almayan-musteriler"
	// An API message is passed on in the error, as the engine may want it in
	// a bug report, but never the key a proxy in front of the API echoed.
	echo := func(status int, typ string) anthropictest.Reply {
		return anthropictest.JSONError(status, typ, "request failed for key "+fakeKey)
	}
	scenarios := []struct {
		name    string
		replies []anthropictest.Reply
	}{
		{"a text turn", []anthropictest.Reply{sse(t, "text_thinking.sse", 0)}},
		{"a tool turn", []anthropictest.Reply{sse(t, "tool_use_parallel.sse", 0)}},
		{"a refusal", []anthropictest.Reply{sse(t, "refusal.sse", 0)}},
		{"an unknown block", []anthropictest.Reply{sse(t, "unknown_block.sse", 0)}},
		{"a rejected key", []anthropictest.Reply{echo(401, "authentication_error")}},
		{"a bad request", []anthropictest.Reply{echo(400, "invalid_request_error")}},
		{"a rate limit that outlasts the retries", times(3, echo(429, "rate_limit_error"))},
		{"an overload", times(3, echo(529, "overloaded_error"))},
		{"an error in the middle of a stream", []anthropictest.Reply{sse(t, "midstream_error.sse", 0)}},
		{"a dropped connection", []anthropictest.Reply{anthropictest.SSE(fixture(t, "text_thinking.sse")[:300]).Cut()}},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			srv := anthropictest.Start(t)
			srv.Enqueue(sc.replies...)
			logs := &logSink{}
			c := newClient(t, srv, func(o *anthropic.Options) {
				o.Log = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			})
			req := baseRequest()
			req.Messages = []llm.Message{userText(brief)}

			turn, err := c.Turn(deadline(t), req, nil)

			everything := logs.String()
			if err != nil {
				everything += "\n" + err.Error()
			}
			everything += "\n" + fmt.Sprintf("%+v", err)
			for _, secret := range []string{fakeKey, "sk-ant-", brief, req.System, "Merhaba", "İstanbul", "Sepet hat"} {
				if strings.Contains(everything, secret) {
					t.Errorf("%q reached a log line or an error:\n%s", secret, everything)
				}
			}
			if err == nil && turn.StopReason == "" {
				t.Error("a turn without a stop reason was returned as a success")
			}
		})
	}
}

func TestSecrets_TheKeyIsNotInTheClientsPrintedForm(t *testing.T) {
	c, err := anthropic.New(anthropic.Options{APIKey: fakeKey, Model: "claude-test-1"})
	if err != nil {
		t.Fatal(err)
	}

	for _, form := range []string{fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c)} {
		if strings.Contains(form, fakeKey) {
			t.Errorf("the key is in the printed client: %.200s", form)
		}
	}
}
