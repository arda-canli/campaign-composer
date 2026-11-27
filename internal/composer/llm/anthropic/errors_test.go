package anthropic_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
)

// fail runs one turn against the replies and returns the classified error and
// how many requests the server saw.
func fail(t *testing.T, replies ...anthropictest.Reply) (*llm.APIError, int) {
	t.Helper()
	srv := anthropictest.Start(t)
	srv.Enqueue(replies...)
	c := newClient(t, srv)

	_, err := c.Turn(deadline(t), baseRequest(), nil)

	var api *llm.APIError
	if !errors.As(err, &api) {
		t.Fatalf("err = %v (%T), want an *llm.APIError", err, err)
	}
	return api, len(srv.Requests())
}

func times(n int, r anthropictest.Reply) []anthropictest.Reply {
	out := make([]anthropictest.Reply, n)
	for i := range out {
		out[i] = r
	}
	return out
}

// Row 5: every row of the status table. The SDK retries 408, 409, 429 and 5xx
// twice (three attempts, with Retry-After-Ms: 0 so a test never waits), and
// the classification is the outcome after those.
func TestErrors_EveryStatusIsClassified(t *testing.T) {
	tests := []struct {
		name     string
		replies  []anthropictest.Reply
		want     llm.ErrorKind
		status   int
		requests int
		mention  string
	}{
		{"401", times(1, anthropictest.JSONError(401, "authentication_error", "invalid x-api-key")), llm.ErrAuth, 401, 1, "API key"},
		{"403", times(1, anthropictest.JSONError(403, "permission_error", "not allowed")), llm.ErrAuth, 403, 1, "API key"},
		{"402 is a billing problem, said as such", times(1, anthropictest.JSONError(402, "billing_error", "Your credit balance is too low")), llm.ErrAuth, 402, 1, "billing"},
		{"400", times(1, anthropictest.JSONError(400, "invalid_request_error", "max_tokens: too large")), llm.ErrInvalidRequest, 400, 1, "max_tokens: too large"},
		{"404", times(1, anthropictest.JSONError(404, "not_found_error", "model: claude-nope")), llm.ErrInvalidRequest, 404, 1, "model: claude-nope"},
		{"413", times(1, anthropictest.JSONError(413, "request_too_large", "Request exceeds the maximum size")), llm.ErrInvalidRequest, 413, 1, "maximum size"},
		{"422", times(1, anthropictest.JSONError(422, "invalid_request_error", "unprocessable")), llm.ErrInvalidRequest, 422, 1, "unprocessable"},
		{"429 after the retries", times(3, anthropictest.JSONError(429, "rate_limit_error", "slow down")), llm.ErrRateLimited, 429, 3, "slow down"},
		{"529", times(3, anthropictest.JSONError(529, "overloaded_error", "Overloaded")), llm.ErrOverloaded, 529, 3, "Overloaded"},
		{"500", times(3, anthropictest.JSONError(500, "api_error", "Internal server error")), llm.ErrUnavailable, 500, 3, "Internal server error"},
		{"503", times(3, anthropictest.JSONError(503, "api_error", "unavailable")), llm.ErrUnavailable, 503, 3, "unavailable"},
		{"408 after the retries", times(3, anthropictest.JSONError(408, "timeout_error", "request timeout")), llm.ErrUnavailable, 408, 3, "request timeout"},
		{"409 after the retries", times(3, anthropictest.JSONError(409, "conflict_error", "conflict")), llm.ErrUnavailable, 409, 3, "conflict"},
		{"a proxy's 502 that is not JSON", times(3, anthropictest.Reply{Status: 502, Header: http.Header{"Retry-After-Ms": {"0"}}, Body: []byte("<html>bad gateway</html>")}), llm.ErrUnavailable, 502, 3, "Bad Gateway"},
		{"a status nobody knows", times(1, anthropictest.JSONError(418, "teapot_error", "short and stout")), llm.ErrOther, 418, 1, "short and stout"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			api, requests := fail(t, tc.replies...)

			if api.Kind != tc.want || api.Status != tc.status {
				t.Errorf("kind %v, status %d; want %v, %d", api.Kind, api.Status, tc.want, tc.status)
			}
			if requests != tc.requests {
				t.Errorf("%d requests, want %d", requests, tc.requests)
			}
			if !strings.Contains(api.Message, tc.mention) {
				t.Errorf("message %q does not mention %q", api.Message, tc.mention)
			}
			if !strings.Contains(api.Message, "req_test_") {
				t.Errorf("message %q carries no request id, so the failure cannot be traced at Anthropic", api.Message)
			}
		})
	}
}

func TestErrors_ARetryableFailureThatRecoversIsNotAnError(t *testing.T) {
	srv := anthropictest.Start(t)
	srv.Enqueue(anthropictest.JSONError(429, "rate_limit_error", "slow down"), okStream())
	c := newClient(t, srv)

	turn, err := c.Turn(deadline(t), baseRequest(), nil)

	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if got := len(srv.Requests()); got != 2 {
		t.Errorf("%d requests, want 2 (a 429, then the retry)", got)
	}
	if len(turn.Blocks) != 1 || turn.Blocks[0].Text != "ok" {
		t.Errorf("Blocks = %+v, want the second reply's text", turn.Blocks)
	}
}

func TestErrors_MaxRetriesIsConfigurable(t *testing.T) {
	srv := anthropictest.Start(t)
	srv.Enqueue(times(5, anthropictest.JSONError(529, "overloaded_error", "Overloaded"))...)
	c := newClient(t, srv, func(o *anthropic.Options) { o.MaxRetries = 4 })

	_, err := c.Turn(deadline(t), baseRequest(), nil)

	var api *llm.APIError
	if !errors.As(err, &api) || api.Kind != llm.ErrOverloaded {
		t.Fatalf("err = %v, want overloaded", err)
	}
	if got := len(srv.Requests()); got != 5 {
		t.Errorf("%d requests, want 5 (one attempt and four retries)", got)
	}
}

// The kind is in the error's type before it is in the status: an error that
// interrupts an open stream carries the status of the stream, 200, and a
// gateway may answer 500 for an overload.
func TestErrors_TheErrorTypeDecidesBeforeTheStatus(t *testing.T) {
	tests := []struct {
		name    string
		replies []anthropictest.Reply
		want    llm.ErrorKind
	}{
		{"overloaded under a 500", times(3, anthropictest.JSONError(500, "overloaded_error", "Overloaded")), llm.ErrOverloaded},
		{"rate limited under a 500", times(3, anthropictest.JSONError(500, "rate_limit_error", "slow")), llm.ErrRateLimited},
		{"an invalid request under a 529", times(3, anthropictest.JSONError(529, "invalid_request_error", "bad")), llm.ErrInvalidRequest},
		{"authentication under a 400", times(1, anthropictest.JSONError(400, "authentication_error", "bad key")), llm.ErrAuth},
		{"a timeout_error under a 400", times(1, anthropictest.JSONError(400, "timeout_error", "too slow")), llm.ErrUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if api, _ := fail(t, tc.replies...); api.Kind != tc.want {
				t.Errorf("kind = %v, want %v", api.Kind, tc.want)
			}
		})
	}
}

// Row 5: an error event in the middle of a stream (the API's overloaded_error,
// for one) fails the turn after the deltas that came before it were
// delivered. Its status is that of the stream, 200, so only the type can say
// what it is.
func TestErrors_AnErrorEventInTheMiddleOfAStream(t *testing.T) {
	srv := anthropictest.Start(t)
	srv.Enqueue(sse(t, "midstream_error.sse", 13))
	c := newClient(t, srv)
	var texts []string

	_, err := c.Turn(deadline(t), baseRequest(), func(d llm.Delta) { texts = append(texts, d.Text) })

	var api *llm.APIError
	if !errors.As(err, &api) || api.Kind != llm.ErrOverloaded {
		t.Fatalf("err = %v, want an overloaded APIError", err)
	}
	if api.Status != 0 {
		t.Errorf("Status = %d, want 0: the stream's own 200 says nothing about the error", api.Status)
	}
	if strings.Join(texts, "") != "Bir saniye" {
		t.Errorf("deltas before the error = %q, want them delivered", texts)
	}
	if !strings.Contains(api.Message, "Overloaded") || !strings.Contains(api.Message, "req_test_") {
		t.Errorf("message %q lacks the API's message or the request id", api.Message)
	}
	if got := len(srv.Requests()); got != 1 {
		t.Errorf("%d requests: an error inside a stream is not retried, the engine decides", got)
	}
}

// Row 5: a connection that drops in the middle of a stream, and a stream that
// ends without message_stop.
func TestErrors_AStreamThatDoesNotFinishIsUnavailable(t *testing.T) {
	whole := fixture(t, "text_thinking.sse")
	// Cut after the first text delta: inside the stream, between events.
	prefix := whole[:strings.Index(string(whole), "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"İstanbul")]

	tests := []struct {
		name  string
		reply anthropictest.Reply
	}{
		{"the connection is dropped", anthropictest.SSE(prefix).Chunked(5).Cut()},
		{"the server closes cleanly without message_stop", anthropictest.SSE(prefix)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := anthropictest.Start(t)
			srv.Enqueue(tc.reply)
			c := newClient(t, srv)
			var texts []string

			_, err := c.Turn(deadline(t), baseRequest(), func(d llm.Delta) { texts = append(texts, d.Text) })

			var api *llm.APIError
			if !errors.As(err, &api) || api.Kind != llm.ErrUnavailable {
				t.Fatalf("err = %v, want an unavailable APIError", err)
			}
			if strings.Join(texts, "") != "Merhaba " {
				t.Errorf("deltas = %q, want the one that arrived before the stream broke", texts)
			}
			if !strings.Contains(api.Message, "req_test_") {
				t.Errorf("message %q carries no request id", api.Message)
			}
		})
	}
}

// Row 5: cancelling returns promptly with the context's own error, with the
// stream closed; the server never ends its response.
func TestErrors_CancellationReturnsTheContextsErrorPromptly(t *testing.T) {
	partial := fixture(t, "text_thinking.sse")
	partial = partial[:strings.Index(string(partial), "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"İstanbul")]
	srv := anthropictest.Start(t)
	srv.Enqueue(anthropictest.SSE(partial).Hang())
	c := newClient(t, srv)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()

	// The first delta cancels, on the goroutine of Turn: nothing to race, and
	// the server never ends the response, so only the cancellation can.
	_, err := c.Turn(ctx, baseRequest(), func(llm.Delta) { cancel() })

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to wrap context.Canceled", err)
	}
	var api *llm.APIError
	if errors.As(err, &api) {
		t.Errorf("a cancellation was reported as a provider failure: %v", api)
	}
}

func TestErrors_AContextThatIsAlreadyDoneIsReturnedAsIs(t *testing.T) {
	tests := []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		want error
	}{
		{"cancelled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, context.Canceled},
		{"past its deadline", func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Unix(1, 0))
		}, context.DeadlineExceeded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := anthropictest.Start(t)
			srv.Enqueue(okStream())
			c := newClient(t, srv)
			ctx, cancel := tc.ctx()
			defer cancel()

			_, err := c.Turn(ctx, baseRequest(), nil)

			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want it to wrap %v", err, tc.want)
			}
			var api *llm.APIError
			if errors.As(err, &api) {
				t.Errorf("the caller's own context ending was classified as a provider failure: %v", api)
			}
		})
	}
}

// Row 5 and the advisor's amendment 6: the SDK's own timeout shows up as
// context.DeadlineExceeded too. Only the caller's context says whether this
// was a cancellation; when it is not, the provider took too long.
func TestErrors_TheClientsOwnTimeoutIsUnavailableNotACancellation(t *testing.T) {
	srv := anthropictest.Start(t)
	partial := fixture(t, "text_thinking.sse")
	partial = partial[:strings.Index(string(partial), "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"İstanbul")]
	srv.Enqueue(anthropictest.SSE(partial).Hang())
	c := newClient(t, srv, func(o *anthropic.Options) { o.Timeout = 100 * time.Millisecond })

	_, err := c.Turn(deadline(t), baseRequest(), nil)

	var api *llm.APIError
	if !errors.As(err, &api) || api.Kind != llm.ErrUnavailable {
		t.Fatalf("err = %v, want an unavailable APIError", err)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Errorf("err = %v: a timeout of the client must not look like the caller's context ending", err)
	}
	if !strings.Contains(api.Message, "timed out") {
		t.Errorf("message %q does not say the request timed out", api.Message)
	}
}

// The key never reaches an error, even when the API (or a proxy in front of
// it) echoes it back, and never a log line.
func TestErrors_TheKeyNeverAppearsInAnErrorOrALog(t *testing.T) {
	echoes := []anthropictest.Reply{
		anthropictest.JSONError(401, "authentication_error", "invalid x-api-key: "+fakeKey),
	}
	srv := anthropictest.Start(t)
	srv.Enqueue(echoes...)
	logs := &logSink{}
	c := newClient(t, srv, func(o *anthropic.Options) {
		o.Log = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})

	_, err := c.Turn(deadline(t), baseRequest(), nil)

	if err == nil || strings.Contains(err.Error(), fakeKey) {
		t.Errorf("err = %v; it must exist and not hold the key", err)
	}
	if strings.Contains(logs.String(), fakeKey) {
		t.Errorf("the key is in the logs:\n%s", logs)
	}
	if !strings.Contains(logs.String(), "req_test_") {
		t.Errorf("the failure's log line carries no request id:\n%s", logs)
	}
}

// The API's message is passed on so that a failure can be understood, but cut
// and kept on one line: a proxy's error page is not something to put in an
// error.
func TestErrors_ALongOrMultiLineAPIMessageIsCutToOneLine(t *testing.T) {
	long := "line one\n" + strings.Repeat("ş", 1000)

	api, _ := fail(t, anthropictest.JSONError(400, "invalid_request_error", long))

	if strings.Contains(api.Message, "\n") {
		t.Errorf("the message has a line break: %q", api.Message)
	}
	if n := len([]rune(api.Message)); n > 400 {
		t.Errorf("the message is %d characters, want it cut near 300 plus the request id", n)
	}
	if !strings.Contains(api.Message, "line one ş") || !strings.Contains(api.Message, "...") {
		t.Errorf("message %q: want the start kept and the cut marked", api.Message)
	}
}

// With no type the API recognises, the status alone decides: the same table,
// from the other side.
func TestErrors_TheStatusAloneDecidesWhenTheTypeIsMissingOrNew(t *testing.T) {
	tests := []struct {
		status   int
		want     llm.ErrorKind
		requests int
	}{
		{401, llm.ErrAuth, 1}, {402, llm.ErrAuth, 1}, {403, llm.ErrAuth, 1},
		{400, llm.ErrInvalidRequest, 1}, {404, llm.ErrInvalidRequest, 1}, {413, llm.ErrInvalidRequest, 1}, {422, llm.ErrInvalidRequest, 1},
		{408, llm.ErrUnavailable, 3}, {409, llm.ErrUnavailable, 3}, {500, llm.ErrUnavailable, 3}, {504, llm.ErrUnavailable, 3},
		{429, llm.ErrRateLimited, 3}, {529, llm.ErrOverloaded, 3}, {418, llm.ErrOther, 1},
	}
	for _, tc := range tests {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			api, requests := fail(t, times(tc.requests, anthropictest.JSONError(tc.status, "a_type_from_the_future", "text"))...)

			if api.Kind != tc.want || requests != tc.requests {
				t.Errorf("status %d: kind %v after %d requests, want %v after %d", tc.status, api.Kind, requests, tc.want, tc.requests)
			}
			if tc.status == 402 && !strings.Contains(api.Message, "billing") {
				t.Errorf("a 402 must say it is a billing problem: %q", api.Message)
			}
		})
	}
}

// A stream whose events make no sense is a failure of its own kind, not a
// panic and not a half-built turn.
func TestErrors_AMalformedStreamIsAnErrorOfItsOwn(t *testing.T) {
	const start = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n"
	tests := map[string]string{
		"a delta for a block that never started": start +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":3,\"delta\":{\"type\":\"text_delta\",\"text\":\"x\"}}\n\n",
		"a block that starts twice": start +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			api, requests := fail(t, anthropictest.SSE([]byte(body)))

			if api.Kind != llm.ErrOther || !strings.Contains(api.Message, "malformed stream") || requests != 1 {
				t.Errorf("kind %v, message %q, %d requests; want an other-kind error naming the stream, not retried", api.Kind, api.Message, requests)
			}
		})
	}
}

// A server that cannot be reached is the provider being unavailable. The SDK
// retries it with its own backoff, which is real time (about a second and a
// half in all), so this is the one error test that waits.
func TestErrors_AnUnreachableServerIsUnavailable(t *testing.T) {
	srv := anthropictest.Start(t)
	c := newClient(t, srv, func(o *anthropic.Options) { o.BaseURL = "http://127.0.0.1:1" })

	_, err := c.Turn(deadline(t), baseRequest(), nil)

	var api *llm.APIError
	if !errors.As(err, &api) || api.Kind != llm.ErrUnavailable || api.Status != 0 {
		t.Fatalf("err = %v, want an unavailable APIError with no status", err)
	}
	if !strings.Contains(api.Message, "connection failed") {
		t.Errorf("message %q does not say the connection failed", api.Message)
	}
}
