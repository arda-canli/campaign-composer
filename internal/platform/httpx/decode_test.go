package httpx_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

type payload struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func TestDecodeJSONAcceptsValidBody(t *testing.T) {
	for _, ct := range []string{"application/json", "application/json; charset=utf-8", "Application/JSON"} {
		r := newRequest(t, http.MethodPost, "/", strings.NewReader(`{"name":"elif","count":3}`+"\n  "))
		r.Header.Set("Content-Type", ct)

		var got payload
		if err := httpx.DecodeJSON(r, &got); err != nil {
			t.Fatalf("%s: DecodeJSON = %v", ct, err)
		}
		if diff := cmp.Diff(payload{Name: "elif", Count: 3}, got); diff != "" {
			t.Errorf("%s: (-want +got):\n%s", ct, diff)
		}
	}
}

func TestDecodeJSONErrors(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		wantStatus  int
	}{
		{"missing content type", "", `{"name":"x"}`, http.StatusUnsupportedMediaType},
		{"wrong content type", "text/plain", `{"name":"x"}`, http.StatusUnsupportedMediaType},
		{"form content type", "application/x-www-form-urlencoded", `name=x`, http.StatusUnsupportedMediaType},
		{"problem+json is not accepted as input", "application/problem+json", `{}`, http.StatusUnsupportedMediaType},
		{"garbage content type", ";;;", `{}`, http.StatusUnsupportedMediaType},
		{"unknown field", "application/json", `{"name":"x","nope":1}`, http.StatusBadRequest},
		{"trailing second object", "application/json", `{"name":"x"}{"name":"y"}`, http.StatusBadRequest},
		{"trailing garbage", "application/json", `{"name":"x"} trailing`, http.StatusBadRequest},
		{"truncated json", "application/json", `{"name":`, http.StatusBadRequest},
		{"not json", "application/json", `hello`, http.StatusBadRequest},
		{"empty body", "application/json", ``, http.StatusBadRequest},
		{"wrong field type", "application/json", `{"count":"three"}`, http.StatusBadRequest},
		{"array into struct", "application/json", `[1,2]`, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRequest(t, http.MethodPost, "/", strings.NewReader(tc.body))
			if tc.contentType != "" {
				r.Header.Set("Content-Type", tc.contentType)
			}

			var dst payload
			err := httpx.DecodeJSON(r, &dst)

			var de *httpx.DecodeError
			if !errors.As(err, &de) {
				t.Fatalf("DecodeJSON = %v (%T), want *DecodeError", err, err)
			}
			if de.Status != tc.wantStatus {
				t.Errorf("Status = %d, want %d (detail %q)", de.Status, tc.wantStatus, de.Detail)
			}
			if de.Detail == "" || de.Error() == "" {
				t.Errorf("Detail/Error must explain the problem, got %q / %q", de.Detail, de.Error())
			}
		})
	}
}

func TestDecodeJSONDetailNamesTheUnknownField(t *testing.T) {
	var dst payload
	err := httpx.DecodeJSON(jsonRequest(t, `{"surprise":1}`), &dst)
	var de *httpx.DecodeError
	if !errors.As(err, &de) || !strings.Contains(de.Detail, "surprise") {
		t.Errorf("err = %v, want detail naming the unknown field", err)
	}
}

func TestBodyLimitMakesDecodeJSONReturn413(t *testing.T) {
	var gotErr error
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var dst payload
		gotErr = httpx.DecodeJSON(r, &dst)
	}), httpx.BodyLimit(16))

	r := jsonRequest(t, `{"name":"`+strings.Repeat("x", 100)+`"}`)
	h.ServeHTTP(httptest.NewRecorder(), r)

	var de *httpx.DecodeError
	if !errors.As(gotErr, &de) || de.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("err = %v, want 413 DecodeError", gotErr)
	}
}

func TestBodyLimitAllowsBodiesWithinTheLimit(t *testing.T) {
	var gotErr error
	var got payload
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotErr = httpx.DecodeJSON(r, &got)
	}), httpx.BodyLimit(1024))

	h.ServeHTTP(httptest.NewRecorder(), jsonRequest(t, `{"name":"ok"}`))
	if gotErr != nil || got.Name != "ok" {
		t.Errorf("err = %v, got = %+v", gotErr, got)
	}
}

func TestBodyLimit413WhenTrailingBytesCrossTheLimit(t *testing.T) {
	// The JSON value fits; the padding after it does not. The limit must win
	// over the "trailing data" rule so the client learns the real reason.
	var gotErr error
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var dst payload
		gotErr = httpx.DecodeJSON(r, &dst)
	}), httpx.BodyLimit(20))

	h.ServeHTTP(httptest.NewRecorder(), jsonRequest(t, `{"name":"a"}`+strings.Repeat(" ", 200)))

	var de *httpx.DecodeError
	if !errors.As(gotErr, &de) || de.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("err = %v, want 413 DecodeError", gotErr)
	}
}

func TestWriteDecodeError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantDetail string
	}{
		{
			name:       "decode error keeps its status and detail",
			err:        &httpx.DecodeError{Status: http.StatusRequestEntityTooLarge, Detail: "request body must not exceed 10 bytes"},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantDetail: "request body must not exceed 10 bytes",
		},
		{
			name:       "wrapped decode error is found",
			err:        fmt.Errorf("handler: %w", &httpx.DecodeError{Status: http.StatusUnsupportedMediaType, Detail: "Content-Type must be application/json"}),
			wantStatus: http.StatusUnsupportedMediaType,
			wantDetail: "Content-Type must be application/json",
		},
		{
			name:       "any other error is a 400 that does not echo the error",
			err:        errors.New("read tcp 10.0.0.1:8090: connection reset by peer"),
			wantStatus: http.StatusBadRequest,
			wantDetail: "request body could not be read",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			httpx.WriteDecodeError(rec, newRequest(t, http.MethodPost, "/", nil), tc.err)

			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
				t.Errorf("Content-Type = %q", ct)
			}
			want := map[string]any{
				"type":   "about:blank",
				"title":  http.StatusText(tc.wantStatus),
				"status": float64(tc.wantStatus),
				"detail": tc.wantDetail,
				"code":   "invalid_request",
			}
			if diff := cmp.Diff(want, decodeBody(t, rec)); diff != "" {
				t.Errorf("body (-want +got):\n%s", diff)
			}
		})
	}
}

func TestWriteDecodeErrorEndToEndWithDecodeJSON(t *testing.T) {
	r := jsonRequest(t, `{"name":"elif","nope":1}`)
	var got payload
	err := httpx.DecodeJSON(r, &got)

	rec := httptest.NewRecorder()
	httpx.WriteDecodeError(rec, r, err)

	body := decodeBody(t, rec)
	detail, _ := body["detail"].(string)
	if rec.Code != http.StatusBadRequest || body["code"] != "invalid_request" || !strings.Contains(detail, "nope") {
		t.Errorf("status = %d, body = %v", rec.Code, body)
	}
}
