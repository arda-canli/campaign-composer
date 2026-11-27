// Package providerclient is the worker's typed client for the sms-service and
// email-service (internal/messaging/contract). It maps every outcome of a
// call to a result or to one of three error types, so the worker can decide
// what to retry without parsing HTTP; the client itself never retries.
package providerclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

const (
	defaultTimeout = 10 * time.Second
	// maxResponseBytes bounds what is read from any response. Real answers
	// are a few hundred bytes; the cap only protects against a broken peer.
	maxResponseBytes = 1 << 20
	// maxDetailBytes bounds the problem detail kept in a RejectedError.
	maxDetailBytes = 512
	// requestIDHeader is httpx's correlation header; httpx does not export it.
	requestIDHeader = "X-Request-ID"
)

// Options configures New.
type Options struct {
	// BaseURL is the service root, e.g. http://sms-service:8090.
	BaseURL string
	// Token is the service's bearer token.
	Token config.Secret
	// Timeout bounds each request, including reading the response. Zero
	// means 10 seconds.
	Timeout time.Duration
	// HTTPClient is optional. The default keeps up to 128 idle connections
	// per host, which is what 100 requests a second over keep-alive needs.
	HTTPClient *http.Client
}

// Client calls one messaging service. It is safe for concurrent use.
type Client struct {
	base    string
	token   config.Secret
	timeout time.Duration
	hc      *http.Client
	now     func() time.Time
}

// New validates o and returns a Client.
func New(o Options) (*Client, error) {
	u, err := url.Parse(o.BaseURL)
	if err != nil {
		// url.Error repeats the input; the base URL is not secret, but there
		// is no reason to echo a malformed value into logs either.
		return nil, errors.New("providerclient: BaseURL is not a valid URL")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("providerclient: BaseURL must be an http(s) URL with a host")
	}
	if o.Token == "" {
		return nil, errors.New("providerclient: Token is required")
	}
	if o.Timeout < 0 {
		return nil, errors.New("providerclient: Timeout must not be negative")
	}
	c := &Client{
		base:    strings.TrimRight(o.BaseURL, "/"),
		token:   o.Token,
		timeout: o.Timeout,
		hc:      o.HTTPClient,
		now:     time.Now,
	}
	if c.timeout == 0 {
		c.timeout = defaultTimeout
	}
	if c.hc == nil {
		c.hc = defaultHTTPClient()
	}
	return c, nil
}

// dialTimeout bounds how long the client waits to connect. It is short on
// purpose (D-022): a service that is down does not refuse a connection on the
// shared network, it lets it hang, and every request waiting in connect arrives
// together when the service returns. A healthy service on the internal network
// accepts in about a millisecond.
const dialTimeout = 300 * time.Millisecond

func newDialer() *net.Dialer {
	return &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
}

// defaultHTTPClient is tuned for many small requests to one host. The standard
// transport keeps only 2 idle connections per host, so at 100 requests a
// second it would keep opening and closing connections.
func defaultHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			// The services are on the internal network: never route calls
			// through a proxy picked up from the environment.
			Proxy:                 nil,
			DialContext:           newDialer().DialContext,
			MaxIdleConns:          128,
			MaxIdleConnsPerHost:   128,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ExpectContinueTimeout: time.Second,
			ForceAttemptHTTP2:     true,
		},
		// A redirect from an internal service is a misconfiguration, and
		// following it would resend the bearer token somewhere unplanned.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Result is the outcome of an accepted Send.
type Result struct {
	// ID is the service's message id ("sms_<uuid>" or "email_<uuid>").
	ID     string
	Status string
	// Replayed is true when the service had already accepted this
	// Idempotency-Key and answered from its stored response.
	Replayed bool
	// HTTPStatus is the status of the answer (202 by the contract), for the
	// record of the attempt.
	HTTPStatus int
	AcceptedAt time.Time
}

// Send posts one message under idempotencyKey. Calling it again with the same
// key and request is safe and returns the original result with Replayed set.
// Errors are *RateLimitedError, *RejectedError, *NotSentError (the service
// could not be reached; nothing was sent) or *UnavailableError (the outcome is
// unknown).
func (c *Client) Send(ctx context.Context, idempotencyKey string, req contract.SendRequest) (Result, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Result{}, fmt.Errorf("providerclient: encode request: %w", err)
	}
	resp, err := c.do(ctx, http.MethodPost, "/v1/messages", body, idempotencyKey)
	if err != nil {
		return Result{}, err
	}
	var sr contract.SendResponse
	if err := json.Unmarshal(resp.body, &sr); err != nil || sr.ID == "" {
		if err == nil {
			err = errors.New("response has no id")
		}
		// The message may well have been accepted; "unavailable" tells the
		// worker to retry with the same key, which is safe either way.
		return Result{}, &UnavailableError{Status: resp.status, Err: fmt.Errorf("unreadable response: %w", err)}
	}
	return Result{
		ID:         sr.ID,
		Status:     sr.Status,
		Replayed:   resp.header.Get(contract.HeaderReplayed) == "true",
		HTTPStatus: resp.status,
		AcceptedAt: sr.AcceptedAt,
	}, nil
}

// Get fetches a message by the id Send returned. The recipient comes back
// masked. Errors are the same three types as Send's.
func (c *Client) Get(ctx context.Context, id string) (contract.Message, error) {
	if id == "" {
		return contract.Message{}, errors.New("providerclient: message id is required")
	}
	resp, err := c.do(ctx, http.MethodGet, "/v1/messages/"+url.PathEscape(id), nil, "")
	if err != nil {
		return contract.Message{}, err
	}
	var m contract.Message
	if err := json.Unmarshal(resp.body, &m); err != nil {
		return contract.Message{}, &UnavailableError{Status: resp.status, Err: fmt.Errorf("unreadable response: %w", err)}
	}
	return m, nil
}

// Stats fetches what the service counted of one campaign. Only a service in
// mock mode has the endpoint; any other answers 404, a *RejectedError. Errors
// are the same three types as Send's.
//
// The campaign id is required: without one the service scans every message it
// has ever stored, which is for an operator at a prompt, not for a client.
func (c *Client) Stats(ctx context.Context, campaignID string) (contract.Stats, error) {
	if campaignID == "" {
		return contract.Stats{}, errors.New("providerclient: campaign id is required")
	}
	q := url.Values{"campaign_id": {campaignID}}
	resp, err := c.do(ctx, http.MethodGet, "/v1/stats?"+q.Encode(), nil, "")
	if err != nil {
		return contract.Stats{}, err
	}
	var st contract.Stats
	if err := json.Unmarshal(resp.body, &st); err != nil {
		return contract.Stats{}, &UnavailableError{Status: resp.status, Err: fmt.Errorf("unreadable response: %w", err)}
	}
	return st, nil
}

type response struct {
	status int
	header http.Header
	body   []byte
}

// do performs one request and returns the response only if it is a success;
// every other outcome is one of the three error types.
func (c *Client) do(ctx context.Context, method, path string, body []byte, idempotencyKey string) (response, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return response{}, fmt.Errorf("providerclient: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token.Value())
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set(contract.HeaderIdempotencyKey, idempotencyKey)
	}
	if id := httpx.RequestIDFrom(ctx); id != "" {
		req.Header.Set(requestIDHeader, id)
	}

	// GotConn fires once a connection is in hand, new or reused. Until then
	// nothing of the request has been written.
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req = req.WithContext(ctx)

	resp, err := c.hc.Do(req)
	if err != nil {
		if notSent(ctx, err, connected.Load()) {
			return response{}, &NotSentError{Err: err}
		}
		return response{}, &UnavailableError{Err: err}
	}
	// Always read to the end and close, whatever the status: an unread body
	// keeps the connection from going back to the pool.
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if readErr == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
	}
	_ = resp.Body.Close()
	if readErr != nil {
		return response{}, &UnavailableError{Status: resp.StatusCode, Err: fmt.Errorf("read response: %w", readErr)}
	}

	out := response{status: resp.StatusCode, header: resp.Header, body: raw}
	return out, c.classify(out)
}

// notSent says whether err is a failure to connect, in which case not one byte
// of the request was written and the outcome is known. It needs the request's
// own context to be alive: a deadline or a cancellation of ours also makes a
// dial fail, and that says nothing about the service (a shutdown must not
// pause a channel). Beyond that it takes either a dial error, or a deadline
// that struck before a connection was in hand. Anything after a connection was
// made, including a reused one that turns out to be dead, stays an unknown
// outcome.
func notSent(ctx context.Context, err error, connected bool) bool {
	if ctx.Err() != nil {
		return false
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	if connected {
		return false
	}
	var netErr net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
}

// classify turns a non-success response into the matching error, or nil.
func (c *Client) classify(r response) error {
	switch {
	case r.status >= 200 && r.status < 300:
		return nil
	case r.status == http.StatusTooManyRequests:
		return &RateLimitedError{RetryAfter: parseRetryAfter(r.header.Get(contract.HeaderRetryAfter), c.now())}
	case r.status == http.StatusRequestTimeout:
		// The server gave up waiting for us; the request itself was fine and
		// is safe to resend with the same key.
		return &UnavailableError{Status: r.status}
	case r.status >= 400 && r.status < 500:
		return rejected(r)
	case r.status >= 500:
		return &UnavailableError{Status: r.status}
	default:
		// 1xx and 3xx are not part of the contract.
		return &UnavailableError{Status: r.status, Err: errors.New("unexpected status")}
	}
}

// rejected builds a RejectedError from a problem document. Anything that is
// not one (an HTML error page from a proxy, say) yields the status text only:
// arbitrary bodies are not echoed into errors that end up in logs.
func rejected(r response) *RejectedError {
	rej := &RejectedError{Status: r.status}
	var p httpx.Problem
	if err := json.Unmarshal(r.body, &p); err == nil {
		rej.Code, rej.Detail = p.Code, p.Detail
	}
	if rej.Detail == "" {
		rej.Detail = http.StatusText(r.status)
	}
	if len(rej.Detail) > maxDetailBytes {
		rej.Detail = rej.Detail[:maxDetailBytes]
	}
	return rej
}
