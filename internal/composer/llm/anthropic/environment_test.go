package anthropic_test

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
)

// capture is a transport that records the requests and answers each with a
// valid stream, so a test can see where a client would have sent them without
// any network at all.
type capture struct {
	mu   sync.Mutex
	reqs []*http.Request
}

func (c *capture) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, r)
	c.mu.Unlock()
	body := okStreamBytes()
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK", Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:  http.Header{"Content-Type": {"text/event-stream"}, "Request-Id": {"req_captured"}},
		Body:    io.NopCloser(strings.NewReader(string(body))),
		Request: r,
	}, nil
}

// Row 10: nothing in the environment reaches the one outbound call. The SDK's
// own constructor would read ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN (a key
// and a token together are a 401), ANTHROPIC_BASE_URL (a stray one would
// silently redirect every request), a profile and custom headers; the key is
// configuration, given once.
func TestEnvironment_JunkVariablesChangeNothingAboutTheRequest(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-from-the-environment")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "token-from-the-environment")
	t.Setenv("ANTHROPIC_BASE_URL", "http://environment-redirect.invalid")
	t.Setenv("ANTHROPIC_PROFILE", "no-such-profile")
	t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-From-Environment: 1")
	t.Setenv("ANTHROPIC_OPEN_TELEMETRY_PROPAGATION", "true")
	rt := &capture{}
	c, err := anthropic.New(anthropic.Options{
		APIKey: fakeKey, Model: "claude-test-1",
		// No BaseURL: the production default must be what is used, and the
		// transport keeps the request from leaving the process.
		HTTPClient: &http.Client{Transport: rt},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.Turn(deadline(t), baseRequest(), nil); err != nil {
		t.Fatalf("Turn: %v", err)
	}

	if len(rt.reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(rt.reqs))
	}
	r := rt.reqs[0]
	if r.URL.Host != "api.anthropic.com" || r.URL.Scheme != "https" {
		t.Errorf("the request went to %s://%s; ANTHROPIC_BASE_URL must not redirect it", r.URL.Scheme, r.URL.Host)
	}
	if got := r.Header.Get("X-Api-Key"); got != fakeKey {
		t.Errorf("x-api-key = %q, want the configured key and not the environment's", got)
	}
	for _, h := range []string{"Authorization", "X-From-Environment", "Traceparent"} {
		if got := r.Header.Get(h); got != "" {
			t.Errorf("header %s = %q: the environment leaked into the request", h, got)
		}
	}
}

func okStreamBytes() []byte {
	return okStreamEvents()
}
