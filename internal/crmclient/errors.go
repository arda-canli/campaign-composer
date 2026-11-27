package crmclient

import (
	"fmt"
	"strings"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The client classifies every failure into one of four types, and never
// retries by itself: callers own the retry policy. The messages carry paths,
// codes and statuses but never the text of a field error, which can echo
// what a marketer typed (an email address, say): they end up in logs. The full
// messages stay on the typed fields.

// InvalidRuleError means the CRM refused the audience rule (422 with code
// invalid_rule). Errors are the validator's, with paths into the rule and
// messages written so that Claude can repair the rule from them.
type InvalidRuleError struct {
	Errors []segment.FieldError
}

// Error implements error.
func (e *InvalidRuleError) Error() string {
	parts := make([]string, 0, len(e.Errors))
	for _, fe := range e.Errors {
		parts = append(parts, fe.Path+" "+fe.Code)
	}
	return "crm rejected the audience rule: " + strings.Join(parts, "; ")
}

// NotFoundError means the customer does not exist (404 with code not_found).
type NotFoundError struct {
	Detail string
}

// Error implements error.
func (e *NotFoundError) Error() string { return "crm: not found: " + e.Detail }

// RequestError means the CRM refused the request with a 4xx that is neither
// an invalid rule nor a missing customer: a bad token, a malformed body, a
// limit out of range, a wrong URL. Sending the same request again cannot succeed.
type RequestError struct {
	Status int
	// Code is the contract's error code (contract.Code*), or "" when the
	// response was not a problem document.
	Code   string
	Detail string
	// Fields are the per-field problems of a 422 invalid_request.
	Fields []httpx.FieldError
}

// Error implements error.
func (e *RequestError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "crm rejected the request: HTTP %d", e.Status)
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	b.WriteString(": " + e.Detail)
	for _, f := range e.Fields {
		b.WriteString("; " + f.Field + " " + f.Code)
	}
	return b.String()
}

// UnavailableError means the outcome is unknown or the CRM cannot answer now:
// a 5xx, 408 or 429, a timeout, a connection error, or a response that could
// not be read. Every call is a read or an idempotent update, so the caller may
// retry it as it sees fit.
type UnavailableError struct {
	// Status is the HTTP status when a response arrived, otherwise 0.
	Status int
	// Err is the underlying cause, if any (a net error, context.DeadlineExceeded,
	// a decode error). It is reachable with errors.Is and errors.As.
	Err error
}

// Error implements error.
func (e *UnavailableError) Error() string {
	switch {
	case e.Status != 0 && e.Err != nil:
		return fmt.Sprintf("crm unavailable: HTTP %d: %v", e.Status, e.Err)
	case e.Status != 0:
		return fmt.Sprintf("crm unavailable: HTTP %d", e.Status)
	default:
		return fmt.Sprintf("crm unavailable: %v", e.Err)
	}
}

// Unwrap returns the underlying cause.
func (e *UnavailableError) Unwrap() error { return e.Err }
