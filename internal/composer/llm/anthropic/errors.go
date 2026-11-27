package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	sdk "github.com/anthropics/anthropic-sdk-go"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// maxMessageRunes bounds how much of the API's own message is kept: enough to
// say what is wrong, not a whole proxy error page.
const maxMessageRunes = 300

// errIncomplete is a stream that ended without message_stop. A clean close in
// the middle of a response looks like a normal end to the decoder, so it has
// to be noticed here.
var errIncomplete = errors.New("the stream ended before message_stop")

// protocolError is a stream whose events do not make sense: nothing to retry
// and nothing the provider said.
type protocolError struct{ msg string }

func (e *protocolError) Error() string { return "malformed stream: " + e.msg }

// failure turns whatever ended a request into what Turn returns.
//
// The caller's own context comes first. An SDK-internal deadline (the
// per-attempt timeout) also surfaces as context.DeadlineExceeded, so seeing
// that error says nothing: only a done caller context means the caller gave
// up, and that is returned as the context's error, not as a provider failure.
func (c *Client) failure(ctx context.Context, err error, requestID string) error {
	if cerr := ctx.Err(); cerr != nil {
		return fmt.Errorf("anthropic: request stopped: %w", cerr)
	}
	api, errType := c.classify(err, requestID)
	c.log.WarnContext(ctx, "anthropic request failed",
		"kind", api.Kind.String(), "status", api.Status, "error_type", errType, "request_id", requestID)
	return api
}

// classify maps an error to an APIError and names the API's error type, when
// it gave one, for the log.
func (c *Client) classify(err error, requestID string) (*llm.APIError, string) {
	var aerr *sdk.Error
	var perr *protocolError
	switch {
	case errors.As(err, &aerr):
		if aerr.RequestID != "" {
			requestID = aerr.RequestID
		}
		return c.fromAPI(aerr, requestID), string(aerr.Type())
	case errors.As(err, &perr):
		return c.apiError(llm.ErrOther, 0, perr.Error(), requestID), ""
	case errors.Is(err, errIncomplete):
		return c.apiError(llm.ErrUnavailable, 0, errIncomplete.Error(), requestID), ""
	case errors.Is(err, context.DeadlineExceeded):
		return c.apiError(llm.ErrUnavailable, 0, fmt.Sprintf("the request timed out after %s", c.opts.Timeout), requestID), ""
	case isNetwork(err):
		return c.apiError(llm.ErrUnavailable, 0, "connection failed: "+err.Error(), requestID), ""
	}
	return c.apiError(llm.ErrOther, 0, err.Error(), requestID), ""
}

func isNetwork(err error) bool {
	var ne net.Error
	var ue *url.Error
	return errors.As(err, &ne) || errors.As(err, &ue) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

// fromAPI classifies an error the API reported. Its type decides first: an
// error that interrupts an open stream carries the status of that stream,
// 200, and a gateway can answer 5xx for what is really an overload. The
// status decides only when the type is missing or new.
func (c *Client) fromAPI(aerr *sdk.Error, requestID string) *llm.APIError {
	kind, ok := kindOfType(string(aerr.Type()))
	if !ok {
		kind = kindOfStatus(aerr.StatusCode)
	}
	billing := aerr.Type() == sdk.ErrorTypeBillingError || aerr.StatusCode == http.StatusPaymentRequired

	msg := apiMessage(aerr)
	switch {
	case billing:
		msg = "billing or credit problem on the Anthropic account, not a problem with the key: " + msg
		kind = llm.ErrAuth
	case kind == llm.ErrAuth:
		msg = "the API rejected the credentials; check the API key (ANTHROPIC_API_KEY): " + msg
	}

	status := aerr.StatusCode
	if status < http.StatusBadRequest {
		// An error event inside a 200 stream: the 200 is the stream's, not the
		// error's.
		status = 0
	}
	return c.apiError(kind, status, msg, requestID)
}

func kindOfType(t string) (llm.ErrorKind, bool) {
	switch t {
	case "overloaded_error":
		return llm.ErrOverloaded, true
	case "rate_limit_error":
		return llm.ErrRateLimited, true
	case "api_error", "timeout_error":
		return llm.ErrUnavailable, true
	case "authentication_error", "permission_error", "billing_error":
		return llm.ErrAuth, true
	case "invalid_request_error", "not_found_error", "request_too_large":
		return llm.ErrInvalidRequest, true
	}
	return 0, false
}

func kindOfStatus(status int) llm.ErrorKind {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusPaymentRequired, status == http.StatusForbidden:
		return llm.ErrAuth
	case status == http.StatusBadRequest, status == http.StatusNotFound,
		status == http.StatusRequestEntityTooLarge, status == http.StatusUnprocessableEntity:
		return llm.ErrInvalidRequest
	case status == http.StatusRequestTimeout, status == http.StatusConflict:
		// The SDK retries both; what is left after the retries is the provider
		// being unavailable, not a verdict on the request.
		return llm.ErrUnavailable
	case status == http.StatusTooManyRequests:
		return llm.ErrRateLimited
	case status == 529:
		return llm.ErrOverloaded
	case status >= http.StatusInternalServerError:
		return llm.ErrUnavailable
	}
	return llm.ErrOther
}

// apiMessage is the message the API gave, or the status text when it gave
// none (a proxy's HTML page, say), kept short and on one line.
func apiMessage(aerr *sdk.Error) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := ""
	if err := json.Unmarshal([]byte(aerr.RawJSON()), &body); err == nil {
		msg = body.Error.Message
	}
	if strings.TrimSpace(msg) == "" {
		msg = http.StatusText(aerr.StatusCode)
	}
	if strings.TrimSpace(msg) == "" {
		msg = "the API reported an error"
	}
	return oneLine(msg, maxMessageRunes)
}

func oneLine(s string, limit int) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "\uFFFD")), " ")
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit]) + "..."
	}
	return s
}

// apiError builds the error with the request id, so that a failure can be
// traced at Anthropic, and with the key taken out of the text: the API masks
// it, a proxy in front of it may not.
func (c *Client) apiError(kind llm.ErrorKind, status int, msg, requestID string) *llm.APIError {
	if requestID != "" {
		msg += " (request id " + requestID + ")"
	}
	if key := c.opts.APIKey.Value(); key != "" {
		msg = strings.ReplaceAll(msg, key, "[redacted]")
	}
	return &llm.APIError{Kind: kind, Status: status, Message: msg}
}
