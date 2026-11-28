// Package crmclient is the app's typed client for the CRM service
// (internal/crm/contract): the composer's tools, the approval export and the
// worker's consent re-check all reach customer data through it. Every outcome
// maps to a result or to one of four error types, so callers decide what to
// retry without parsing HTTP; the client itself never retries.
package crmclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The wire types are the contract's own, so the app imports only this package.
type (
	// Schema is what Claude may segment on; see contract.Schema.
	Schema = contract.Schema
	// Count is an audience's rule as normalised, its description and its size;
	// see contract.Count.
	Count = contract.Count
	// ChannelInts holds one number per channel.
	ChannelInts = contract.ChannelInts
	// LanguageCount is one language's share of an audience; see
	// contract.LanguageCount. A Count whose Languages is nil is unknown.
	LanguageCount = contract.LanguageCount
	// Customer is a customer with email and phone masked.
	Customer = contract.Customer
	// Recipient is one send target with its unmasked address.
	Recipient = contract.Recipient
	// ConsentState is a customer's consent on both channels.
	ConsentState = contract.ConsentState
)

const (
	defaultTimeout = 5 * time.Second
	// maxResponseBytes bounds what is read from any response. The largest
	// real answer is an export page of 1,000 recipients, about half a
	// megabyte; the cap only protects against a broken peer.
	maxResponseBytes = 2 << 20
	// maxDetailBytes bounds the problem detail kept in a RequestError.
	maxDetailBytes = 512
	// requestIDHeader is httpx's correlation header; httpx does not export it.
	requestIDHeader = "X-Request-ID"
)

// Options configures New.
type Options struct {
	// BaseURL is the CRM root, e.g. http://crm:8070.
	BaseURL string
	// Token is the CRM's bearer token.
	Token config.Secret
	// Timeout bounds each request, including reading the response. Zero
	// means 5 seconds.
	Timeout time.Duration
	// HTTPClient is optional. The default keeps up to 32 idle connections
	// per host and never follows redirects.
	HTTPClient *http.Client
}

// Client calls the CRM. It is safe for concurrent use.
type Client struct {
	base    string
	token   config.Secret
	timeout time.Duration
	hc      *http.Client
}

// New validates o and returns a Client.
func New(o Options) (*Client, error) {
	u, err := url.Parse(o.BaseURL)
	if err != nil {
		// url.Error repeats the input; the base URL is not secret, but there
		// is no reason to echo a malformed value into logs either.
		return nil, errors.New("crmclient: BaseURL is not a valid URL")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("crmclient: BaseURL must be an http(s) URL with a host")
	}
	if o.Token == "" {
		return nil, errors.New("crmclient: Token is required")
	}
	if o.Timeout < 0 {
		return nil, errors.New("crmclient: Timeout must not be negative")
	}
	c := &Client{base: strings.TrimRight(o.BaseURL, "/"), token: o.Token, timeout: o.Timeout, hc: o.HTTPClient}
	if c.timeout == 0 {
		c.timeout = defaultTimeout
	}
	if c.hc == nil {
		c.hc = defaultHTTPClient()
	}
	return c, nil
}

// defaultHTTPClient is tuned for many small requests to one host. The standard
// transport keeps only 2 idle connections per host, so a burst of consent
// checks would keep opening and closing connections. 32 is plenty: the worker
// batches checks (at most about 50 calls a second) and each takes milliseconds.
func defaultHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			// The CRM is on the internal network: never route calls through
			// a proxy picked up from the environment.
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   32,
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

// Schema fetches what Claude may segment on: the catalog, the strict tool
// schema generated from it, today's date and the number of customers.
func (c *Client) Schema(ctx context.Context) (Schema, error) {
	var out Schema
	err := c.do(ctx, http.MethodGet, "/v1/audience/schema", nil, &out)
	return out, err
}

// Count validates r, normalises it and sizes its audience. Rules the CRM
// refuses come back as *InvalidRuleError.
func (c *Client) Count(ctx context.Context, r segment.Rule) (Count, error) {
	var out Count
	err := c.do(ctx, http.MethodPost, "/v1/audience/count", contract.RuleRequest{Rule: r}, &out)
	return out, err
}

// Sample returns up to limit (1 to 10) customers of the audience, masked. The
// same seed gives the same customers.
func (c *Client) Sample(ctx context.Context, r segment.Rule, limit int, seed string) ([]Customer, error) {
	var out contract.Customers
	err := c.do(ctx, http.MethodPost, "/v1/audience/sample", contract.SampleRequest{Rule: r, Limit: limit, Seed: seed}, &out)
	return out.Customers, err
}

// FindCustomers looks up to limit (1 to 5) customers by name prefix, exact
// email or phone number, masked. The query has 2 to 100 characters.
func (c *Client) FindCustomers(ctx context.Context, query string, limit int) ([]Customer, error) {
	q := url.Values{"query": {query}, "limit": {strconv.Itoa(limit)}}
	var out contract.Customers
	err := c.do(ctx, http.MethodGet, "/v1/customers?"+q.Encode(), nil, &out)
	return out.Customers, err
}

// Export returns one page of up to limit (1 to 1000) recipients of the
// audience who have consented to channel ("sms" or "email"), with unmasked
// addresses. Pass nil as after for the first page and the returned next for
// the following one; next is nil after the last page. A page of exactly limit
// recipients has a next even when nothing follows, and that page is empty.
func (c *Client) Export(ctx context.Context, r segment.Rule, channel string, after *uuid.UUID, limit int) (page []Recipient, next *uuid.UUID, err error) {
	var out contract.ExportPage
	err = c.do(ctx, http.MethodPost, "/v1/audience/export", contract.ExportRequest{Rule: r, Channel: channel, After: after, Limit: limit}, &out)
	if err != nil {
		return nil, nil, err
	}
	return out.Recipients, out.Next, nil
}

// ConsentedIDs returns those of ids (at most 100) who have consent on channel
// right now, in the order asked.
func (c *Client) ConsentedIDs(ctx context.Context, channel string, ids []uuid.UUID) ([]uuid.UUID, error) {
	var out contract.ConsentCheckResponse
	err := c.do(ctx, http.MethodPost, "/v1/consents/check", contract.ConsentCheckRequest{Channel: channel, CustomerIDs: ids}, &out)
	return out.Consented, err
}

// SetConsent grants or withdraws a customer's consent on the channels whose
// flag is non-nil, and returns the state of both. An unknown customer is a
// *NotFoundError.
func (c *Client) SetConsent(ctx context.Context, id uuid.UUID, sms, email *bool) (ConsentState, error) {
	var out ConsentState
	err := c.do(ctx, http.MethodPatch, "/v1/customers/"+id.String()+"/consents", contract.ConsentPatch{SMS: sms, Email: email}, &out)
	return out, err
}

// do performs one request. A nil in sends no body; out receives a success
// response. Every other outcome is one of the four error types.
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("crmclient: encode request: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return fmt.Errorf("crmclient: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token.Value())
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if id := httpx.RequestIDFrom(ctx); id != "" {
		req.Header.Set(requestIDHeader, id)
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return &UnavailableError{Err: withoutURL(err)}
	}
	// Always read to the end and close, whatever the status: an unread body
	// keeps the connection from going back to the pool.
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if readErr == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
	}
	_ = resp.Body.Close()
	if readErr != nil {
		return &UnavailableError{Status: resp.StatusCode, Err: fmt.Errorf("read response: %w", readErr)}
	}

	if err := classify(resp.StatusCode, raw); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &UnavailableError{Status: resp.StatusCode, Err: fmt.Errorf("unreadable response: %w", err)}
	}
	return nil
}

// withoutURL drops the *url.Error wrapper of a failed request. It repeats the
// request URL, and a lookup's URL holds the search term, which may be an email
// address that must not reach logs. The cause underneath stays reachable.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// classify turns a non-success response into the matching error, or nil.
func classify(status int, body []byte) error {
	if status >= 200 && status < 300 {
		return nil
	}
	p := parseProblem(body)
	switch {
	case status == http.StatusUnprocessableEntity && p.Code == contract.CodeInvalidRule:
		errs := make([]segment.FieldError, 0, len(p.Errors))
		for _, fe := range p.Errors {
			errs = append(errs, segment.FieldError{Path: fe.Field, Code: fe.Code, Message: fe.Message})
		}
		return &InvalidRuleError{Errors: errs}
	case status == http.StatusNotFound && p.Code == contract.CodeNotFound:
		return &NotFoundError{Detail: capped(p.Detail)}
	case status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500:
		// The CRM neither rate limits nor times requests out itself; either
		// is a proxy in between, and waiting is the right answer.
		return &UnavailableError{Status: status}
	case status >= 400:
		detail := capped(p.Detail)
		if detail == "" {
			detail = http.StatusText(status)
		}
		return &RequestError{Status: status, Code: p.Code, Detail: detail, Fields: p.Errors}
	default:
		// 1xx and 3xx are not part of the contract.
		return &UnavailableError{Status: status, Err: errors.New("unexpected status")}
	}
}

// parseProblem reads a problem document. Anything that is not one (an HTML
// error page from a proxy, say) yields the zero Problem: arbitrary bodies are
// not echoed into errors that end up in logs.
func parseProblem(body []byte) httpx.Problem {
	var p httpx.Problem
	if err := json.Unmarshal(body, &p); err != nil {
		return httpx.Problem{}
	}
	return p
}

func capped(s string) string {
	if len(s) > maxDetailBytes {
		return s[:maxDetailBytes]
	}
	return s
}
