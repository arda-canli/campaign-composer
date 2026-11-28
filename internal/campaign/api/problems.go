package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// Problem codes of the API's answers (httpx.Problem.Code). The UI switches on
// them, so they are part of the contract.
const (
	CodeInvalidRequest = "invalid_request"
	CodeInvalidDraft   = "invalid_draft"
	CodeNotApprovable  = "not_approvable"
	CodeNotFound       = "not_found"
	CodeConflict       = "conflict"
	CodeComposing      = "composing" // a 409 the marketer waits out; the compose route answers with it too
	CodeScheduled      = "scheduled" // a 409 the marketer ends by unscheduling; the compose route answers with it too
	CodeUnavailable    = "unavailable"
	CodeInternal       = "internal"
	CodeUnauthorized   = "unauthenticated"
)

// Codes of the per-field errors (and draft issues) the API itself raises;
// the content and segment packages bring their own.
const (
	fieldRequired   = "required"
	fieldInvalid    = "invalid"
	fieldOutOfRange = "out_of_range"
	fieldTooLong    = "too_long"
	fieldEmpty      = "empty"
)

// problem answers with an RFC 9457 document.
func problem(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	httpx.WriteProblem(w, r, httpx.Problem{Status: status, Code: code, Detail: detail})
}

func notFound(w http.ResponseWriter, r *http.Request, what string) {
	problem(w, r, http.StatusNotFound, CodeNotFound, "no such "+what)
}

// fieldErrors collects the problems of one request's plain fields, so a caller
// learns about all of them at once.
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
		Code:   CodeInvalidRequest,
		Errors: f,
	})
	return true
}

// decodeBody reads the request's JSON body into dst, or answers 400, 413 or
// 415 and reports false.
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := httpx.DecodeJSON(r, dst); err != nil {
		httpx.WriteDecodeError(w, r, err)
		return false
	}
	return true
}

// extendedProblem is a problem document with members of its own: the 422 of a
// refused draft (issues and warnings) and of a campaign that cannot be
// approved. httpx.WriteProblem only knows the standard members, so the
// document is written here with the same defaults.
type extendedProblem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance,omitempty"`
	Code     string `json:"code"`
}

func writeExtended(w http.ResponseWriter, r *http.Request, doc any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		problem(w, r, http.StatusInternalServerError, CodeInternal, "the answer could not be written")
		return
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_, _ = w.Write(buf.Bytes())
}

func newExtended(r *http.Request, code, detail string) extendedProblem {
	return extendedProblem{
		Type: "about:blank", Title: http.StatusText(http.StatusUnprocessableEntity), Status: http.StatusUnprocessableEntity,
		Detail: detail, Instance: httpx.RequestIDFrom(r.Context()), Code: code,
	}
}

// storeFailure answers an error from the campaign store: what the caller can
// fix (an unknown id, a stale or finished draft) says so, and everything else
// is our side's failure, whose cause is logged but never sent: a database error
// can carry hosts and statements. It reports which result label to count.
func (a *API) storeFailure(w http.ResponseWriter, r *http.Request, op, what string, err error) string {
	switch {
	case errors.Is(err, store.ErrNotFound):
		notFound(w, r, what)
		return resultNotFound
	case errors.Is(err, store.ErrBriefLocked):
		// Before ErrConflict, which it is one of: "reload it" would not help.
		problem(w, r, http.StatusConflict, CodeConflict, "the brief can't change once Claude has drafted from it; start a new campaign")
		return resultConflict
	case errors.Is(err, store.ErrScheduled):
		// Before ErrConflict, which it is one of: reloading would not help,
		// unscheduling does.
		problem(w, r, http.StatusConflict, CodeScheduled, "the campaign is scheduled; unschedule it to change it")
		return resultConflict
	case isComposing(err):
		// Before ErrConflict, which a lease refusal is one of: reloading would
		// not help, waiting will.
		problem(w, r, http.StatusConflict, CodeComposing, "Claude is drafting this campaign right now")
		return resultConflict
	case errors.Is(err, store.ErrConflict):
		problem(w, r, http.StatusConflict, CodeConflict, "the campaign changed or is no longer a draft; reload it and try again")
		return resultConflict
	default:
		a.log.LogAttrs(r.Context(), slog.LevelError, "request failed", slog.String("op", op), slog.Any("error", err))
		problem(w, r, http.StatusInternalServerError, CodeInternal, "something went wrong on our side; try again")
		return resultError
	}
}

// isComposing reports whether err is the refusal of a campaign a compose run
// holds. The other lease refusals (not a draft, the run limit, a lost lease)
// are not a reason to wait.
func isComposing(err error) bool {
	var le *store.LeaseError
	return errors.As(err, &le) && le.Reason == store.LeaseComposing
}
