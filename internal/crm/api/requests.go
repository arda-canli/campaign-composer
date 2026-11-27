package api

import (
	"fmt"
	"net/http"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// decodeBody reads the request's JSON body into dst, or answers 400, 413 or
// 415 and reports false.
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := httpx.DecodeJSON(r, dst); err != nil {
		httpx.WriteDecodeError(w, r, err)
		return false
	}
	return true
}

// validRule validates rule against the catalog and returns its normalised
// form, or answers 422 and reports false. The normalised rule is the only
// thing the store is ever given.
func validRule(w http.ResponseWriter, r *http.Request, rule segment.Rule, cat segment.Catalog) (segment.Rule, bool) {
	norm, errs := segment.Validate(rule, cat)
	if len(errs) > 0 {
		problemRule(w, r, errs)
		return segment.Rule{}, false
	}
	return norm, true
}

// fieldErrors collects the problems of one request's plain fields, so a
// caller learns about all of them at once.
type fieldErrors []httpx.FieldError

func (f *fieldErrors) add(field, code, format string, args ...any) {
	*f = append(*f, httpx.FieldError{Field: field, Code: code, Message: fmt.Sprintf(format, args...)})
}

// reject answers 422 if there are any problems and reports whether it did.
func (f fieldErrors) reject(w http.ResponseWriter, r *http.Request) bool {
	if len(f) == 0 {
		return false
	}
	httpx.WriteProblem(w, r, httpx.Problem{
		Status: http.StatusUnprocessableEntity,
		Detail: fmt.Sprintf("the request has %d invalid field(s); see errors", len(f)),
		Code:   contract.CodeInvalidRequest,
		Errors: f,
	})
	return true
}

// checkChannel records a problem unless channel is sms or email.
func (f *fieldErrors) checkChannel(channel string) {
	switch channel {
	case contract.ChannelSMS, contract.ChannelEmail:
	case "":
		f.add("channel", contract.FieldRequired, "channel is required; use sms or email")
	default:
		f.add("channel", contract.FieldInvalid, "channel must be sms or email")
	}
}

// checkLimit records a problem unless 1 <= limit <= upper.
func (f *fieldErrors) checkLimit(limit, upper int) {
	if limit < 1 || limit > upper {
		f.add("limit", contract.FieldOutOfRange, "limit must be between 1 and %d, got %d", upper, limit)
	}
}
