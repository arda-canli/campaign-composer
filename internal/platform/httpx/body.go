package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// BodyLimit caps request bodies at n bytes. Reading past the limit fails with
// *http.MaxBytesError, which DecodeJSON reports as 413.
func BodyLimit(n int64) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, n)
			next.ServeHTTP(w, r)
		})
	}
}

// DecodeError is returned by DecodeJSON. Status is the HTTP status to answer
// with (400, 413 or 415) and Detail is safe to show to the client.
type DecodeError struct {
	Status int
	Detail string
}

// Error implements error.
func (e *DecodeError) Error() string { return e.Detail }

// DecodeJSON reads exactly one JSON value from the request body into dst. It
// is strict on purpose: the Content-Type must be application/json, unknown
// fields are rejected (a typo must not silently become a default), and
// anything after the value is an error. Failures are *DecodeError.
func DecodeJSON(r *http.Request, dst any) error {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != jsonContentType {
		return &DecodeError{Status: http.StatusUnsupportedMediaType, Detail: "Content-Type must be application/json"}
	}

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return classifyDecodeError(err)
	}
	// A second value (or garbage) after the first means the client sent
	// something other than what we parsed.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return classifyDecodeError(err)
		}
		return &DecodeError{Status: http.StatusBadRequest, Detail: "request body must contain a single JSON value"}
	}
	return nil
}

// WriteDecodeError answers a failed DecodeJSON (or any body read) with a
// problem document. A *DecodeError keeps its status and detail; any other
// error becomes a 400 with a fixed detail, because its text (a network error,
// say) is not meant for clients. The code is always "invalid_request".
func WriteDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	p := Problem{Status: http.StatusBadRequest, Detail: "request body could not be read", Code: "invalid_request"}
	var de *DecodeError
	if errors.As(err, &de) {
		p.Status, p.Detail = de.Status, de.Detail
	}
	WriteProblem(w, r, p)
}

func classifyDecodeError(err error) *DecodeError {
	var (
		tooLarge *http.MaxBytesError
		syntax   *json.SyntaxError
		typeErr  *json.UnmarshalTypeError
	)
	const unknownFieldPrefix = "json: unknown field "

	switch {
	case errors.As(err, &tooLarge):
		return &DecodeError{Status: http.StatusRequestEntityTooLarge,
			Detail: fmt.Sprintf("request body must not exceed %d bytes", tooLarge.Limit)}
	case errors.Is(err, io.EOF):
		return &DecodeError{Status: http.StatusBadRequest, Detail: "request body must not be empty"}
	case errors.Is(err, io.ErrUnexpectedEOF):
		return &DecodeError{Status: http.StatusBadRequest, Detail: "request body contains truncated JSON"}
	case errors.As(err, &syntax):
		return &DecodeError{Status: http.StatusBadRequest,
			Detail: fmt.Sprintf("request body contains malformed JSON (at offset %d)", syntax.Offset)}
	case errors.As(err, &typeErr):
		if typeErr.Field != "" {
			return &DecodeError{Status: http.StatusBadRequest,
				Detail: fmt.Sprintf("field %q has the wrong type: got JSON %s, want %s", typeErr.Field, typeErr.Value, typeErr.Type)}
		}
		return &DecodeError{Status: http.StatusBadRequest,
			Detail: fmt.Sprintf("request body has the wrong type: got JSON %s, want %s", typeErr.Value, typeErr.Type)}
	case strings.HasPrefix(err.Error(), unknownFieldPrefix):
		// encoding/json has no typed error for this; the quoted name follows
		// the prefix.
		return &DecodeError{Status: http.StatusBadRequest,
			Detail: "request body contains an unknown field: " + strings.TrimPrefix(err.Error(), unknownFieldPrefix)}
	default:
		return &DecodeError{Status: http.StatusBadRequest, Detail: "request body is not valid JSON"}
	}
}
