package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

func TestWriteProblemSetsContentTypeStatusAndDefaults(t *testing.T) {
	h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusBadRequest, Title: "Bad Request"})
	}), httpx.RequestID())

	r := newRequest(t, http.MethodGet, "/", nil)
	r.Header.Set("X-Request-ID", "req-7")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q", ct)
	}
	want := map[string]any{
		"type":     "about:blank",
		"title":    "Bad Request",
		"status":   float64(400),
		"instance": "req-7",
	}
	if diff := cmp.Diff(want, decodeBody(t, rec)); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestWriteProblemKeepsExplicitFieldsAndFieldErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteProblem(rec, newRequest(t, http.MethodPost, "/v1/messages", nil), httpx.Problem{
		Type:     "https://example.com/problems/validation",
		Title:    "Validation failed",
		Status:   http.StatusUnprocessableEntity,
		Detail:   "2 fields are invalid",
		Instance: "/v1/messages/abc",
		Code:     "validation_failed",
		Errors: []httpx.FieldError{
			{Field: "sms.body", Code: "too_long", Message: "must be at most 160 characters"},
			{Field: "email.subject", Code: "required", Message: "is required"},
		},
	})

	want := map[string]any{
		"type":     "https://example.com/problems/validation",
		"title":    "Validation failed",
		"status":   float64(422),
		"detail":   "2 fields are invalid",
		"instance": "/v1/messages/abc",
		"code":     "validation_failed",
		"errors": []any{
			map[string]any{"field": "sms.body", "code": "too_long", "message": "must be at most 160 characters"},
			map[string]any{"field": "email.subject", "code": "required", "message": "is required"},
		},
	}
	if diff := cmp.Diff(want, decodeBody(t, rec)); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestWriteProblemOmitsEmptyOptionalFields(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteProblem(rec, newRequest(t, http.MethodGet, "/", nil), httpx.Problem{Title: "Gone", Status: http.StatusGone})
	body := decodeBody(t, rec)
	for _, k := range []string{"detail", "instance", "code", "errors"} {
		if _, present := body[k]; present {
			t.Errorf("empty %q should be omitted: %v", k, body)
		}
	}
}

func TestWriteProblemFillsTitleAndFallsBackTo500(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteProblem(rec, newRequest(t, http.MethodGet, "/", nil), httpx.Problem{Status: http.StatusNotFound})
	if body := decodeBody(t, rec); body["title"] != "Not Found" {
		t.Errorf("title = %v, want the status text", body["title"])
	}

	rec = httptest.NewRecorder()
	httpx.WriteProblem(rec, newRequest(t, http.MethodGet, "/", nil), httpx.Problem{})
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("zero Problem status = %d, want 500", rec.Code)
	}
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteJSON(rec, http.StatusCreated, map[string]string{"q": "a&b<c>"})

	if rec.Code != http.StatusCreated {
		t.Errorf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	if got, want := rec.Body.String(), "{\"q\":\"a&b<c>\"}\n"; got != want {
		t.Errorf("body = %q, want %q (HTML escaping is noise in an API)", got, want)
	}
}

func TestWriteJSONUnmarshalableValueBecomes500(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteJSON(rec, http.StatusOK, map[string]any{"bad": make(chan int)})
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500 rather than a half-written 200", rec.Code)
	}
}
