// Package anthropic is the production [llm.LLM]: one streaming Messages API
// call per turn, on the official Go SDK (rules §7).
//
// It makes the guarantees the composer's loop relies on:
//   - The request keeps the conversation append-only and frozen: the same
//     system prompt and tools every turn, role "system" messages for added
//     context, and every earlier assistant turn replayed byte for byte, so
//     that Opus 5.5's thinking signatures keep verifying.
//   - The client owns the bytes of every tool input. They are the
//     concatenation of the streamed fragments, never the SDK's tolerant
//     accumulation, which turns a cut-off input into "{}" and would make it
//     look replayable.
//   - A turn whose tool input is not valid JSON (eager input streaming, a
//     max_tokens or refusal cut) is returned with those bytes in Blocks, and
//     its Raw carries them as a JSON string. Raw then still parses, but it is
//     NOT replayable: the engine never appends such a turn (design §4).
//   - Failures arrive as an [llm.APIError] classified first by the error type
//     the API names and then by status, because an error that interrupts an
//     open stream carries the status of the stream, 200.
//   - The key reaches the SDK as an explicit option, and never an error or a
//     log line.
package anthropic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

const (
	defaultTimeout    = 120 * time.Second
	defaultMaxRetries = 2

	mismatchDrop  = "drop_block"
	mismatchError = "error"
)

// Options configures [New].
type Options struct {
	// APIKey and Model are required.
	APIKey config.Secret
	Model  string
	// Timeout bounds one attempt, the whole stream included. The engine's own
	// deadline still wins when it is shorter. Default 120 s.
	Timeout time.Duration
	// MismatchBehavior is what the API does with a thinking block that no
	// longer matches the history: "drop_block" (the default) degrades, and
	// "error" fails the request, which is what a test of the history wants.
	MismatchBehavior string
	// MaxRetries is how often the SDK retries a retryable failure after the
	// first attempt. Zero means the SDK's default, 2.
	MaxRetries int
	// BaseURL and HTTPClient exist for tests. The default client is a plain
	// one that honours the proxy variables of the environment: this is the
	// one outbound call to the internet in the system.
	BaseURL    string
	HTTPClient *http.Client
	// Log receives one line per request and per failure, with the request id
	// and never a prompt, a completion or the key. Nil discards.
	Log *slog.Logger
}

// Client is the Anthropic implementation of [llm.LLM]. It is safe for
// concurrent use: a run is one call to Turn, and runs do not share state.
type Client struct {
	opts Options
	sdk  sdk.Client
	log  *slog.Logger
	warn warnOnce
}

// String keeps the key out of a printed client: fmt reaches unexported fields
// by reflection and would print a Secret raw.
func (c *Client) String() string { return "anthropic.Client{model: " + c.opts.Model + "}" }

// GoString is String for the %#v verb.
func (c *Client) GoString() string { return c.String() }

// New validates o and returns a Client. It makes no request.
func New(o Options) (*Client, error) {
	switch {
	case o.APIKey == "":
		return nil, errors.New("anthropic: an API key is required")
	case o.Model == "":
		return nil, errors.New("anthropic: a model is required")
	case o.Timeout < 0:
		return nil, errors.New("anthropic: Timeout must not be negative")
	case o.MaxRetries < 0:
		return nil, errors.New("anthropic: MaxRetries must not be negative")
	}
	switch o.MismatchBehavior {
	case "":
		o.MismatchBehavior = mismatchDrop
	case mismatchDrop, mismatchError:
	default:
		return nil, fmt.Errorf("anthropic: MismatchBehavior must be %q or %q, got %q", mismatchDrop, mismatchError, o.MismatchBehavior)
	}
	if o.Timeout == 0 {
		o.Timeout = defaultTimeout
	}
	if o.MaxRetries == 0 {
		o.MaxRetries = defaultMaxRetries
	}
	if o.HTTPClient == nil {
		o.HTTPClient = newHTTPClient(o.Timeout)
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	opts := []option.RequestOption{
		// NewClient would otherwise read ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN
		// (a key and a token together are a 401), ANTHROPIC_BASE_URL (a stray
		// one silently redirects the one outbound call), profiles and
		// federation. The key is configuration, given once, here.
		option.WithoutEnvironmentDefaults(),
		// No spans, and no trace-context headers sent to a third party.
		option.WithoutOpenTelemetry(),
		option.WithAPIKey(o.APIKey.Value()),
		option.WithHTTPClient(o.HTTPClient),
		option.WithMaxRetries(o.MaxRetries),
		option.WithRequestTimeout(o.Timeout),
	}
	if o.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(o.BaseURL))
	}
	return &Client{opts: o, sdk: sdk.NewClient(opts...), log: log}, nil
}

// newHTTPClient is a plain client on a copy of the default transport, which
// reads the proxy from the environment. It has no overall timeout of its own:
// that would cut a stream that is still flowing. The response-header timeout
// stops a server that accepts the connection and never answers.
func newHTTPClient(headerTimeout time.Duration) *http.Client {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	t := base.Clone()
	t.ResponseHeaderTimeout = headerTimeout
	return &http.Client{Transport: t}
}

// Turn implements [llm.LLM]. It runs one streaming request and returns the
// finished turn; onDelta is called on this goroutine as text and tool input
// arrive.
//
// Deltas already delivered stay delivered when the turn then fails: the
// engine, not this client, decides what a half-streamed turn means.
//
// A tool_use whose input is not valid JSON (a max_tokens or refusal cut, or
// eager streaming that went wrong) is returned as it is: Blocks carries the
// bytes, and the turn's Raw carries them as a JSON string, so Raw is NOT
// replayable. The engine never appends such a turn.
func (c *Client) Turn(ctx context.Context, req llm.TurnRequest, onDelta func(llm.Delta)) (llm.Turn, error) {
	p, err := c.params(req)
	if err != nil {
		return llm.Turn{}, err
	}

	start := time.Now()
	var resp *http.Response
	stream := c.sdk.Beta.Messages.NewStreaming(ctx, p, option.WithResponseInto(&resp))
	defer func() { _ = stream.Close() }()
	requestID := func() string {
		if resp == nil {
			return ""
		}
		return resp.Header.Get("request-id")
	}

	b := newBuilder(onDelta, &c.warn, c.log)
	for stream.Next() {
		if err := b.handle(ctx, stream.Current()); err != nil {
			return llm.Turn{}, c.failure(ctx, &protocolError{err.Error()}, requestID())
		}
	}
	if err := stream.Err(); err != nil {
		return llm.Turn{}, c.failure(ctx, err, requestID())
	}
	if !b.stopped || b.stopReason == "" {
		return llm.Turn{}, c.failure(ctx, errIncomplete, requestID())
	}
	turn, err := b.turn()
	if err != nil {
		return llm.Turn{}, c.failure(ctx, &protocolError{err.Error()}, requestID())
	}
	c.log.InfoContext(ctx, "anthropic response",
		"request_id", requestID(), "stop_reason", string(turn.StopReason), "ms", time.Since(start).Milliseconds())
	return turn, nil
}

// Efforts lists the effort levels the API accepts.
func Efforts() []string { return []string{"low", "medium", "high", "xhigh", "max"} }
