package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

func TestBearerAuth(t *testing.T) {
	tests := []struct {
		name       string
		tokens     []config.Secret
		authHeader string
		wantStatus int
	}{
		{"valid token", []config.Secret{"s3cret"}, "Bearer s3cret", http.StatusOK},
		{"scheme is case-insensitive", []config.Secret{"s3cret"}, "bearer s3cret", http.StatusOK},
		{"second configured token is accepted (rotation)", []config.Secret{"old", "new"}, "Bearer new", http.StatusOK},
		{"first configured token is accepted (rotation)", []config.Secret{"old", "new"}, "Bearer old", http.StatusOK},
		{"missing header", []config.Secret{"s3cret"}, "", http.StatusUnauthorized},
		{"wrong token", []config.Secret{"s3cret"}, "Bearer nope", http.StatusUnauthorized},
		{"prefix of the token", []config.Secret{"s3cret"}, "Bearer s3cre", http.StatusUnauthorized},
		{"token with extra suffix", []config.Secret{"s3cret"}, "Bearer s3cretX", http.StatusUnauthorized},
		{"wrong scheme", []config.Secret{"s3cret"}, "Basic s3cret", http.StatusUnauthorized},
		{"scheme only", []config.Secret{"s3cret"}, "Bearer", http.StatusUnauthorized},
		{"empty token after scheme", []config.Secret{"s3cret"}, "Bearer ", http.StatusUnauthorized},
		{"raw token without scheme", []config.Secret{"s3cret"}, "s3cret", http.StatusUnauthorized},
		{"no tokens configured rejects everything", nil, "Bearer anything", http.StatusUnauthorized},
		{"only empty tokens configured rejects everything", []config.Secret{"", ""}, "Bearer ", http.StatusUnauthorized},
		{"empty token ignored but real one works", []config.Secret{"", "real"}, "Bearer real", http.StatusOK},
		{"no tokens and no header", nil, "", http.StatusUnauthorized},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := httpx.Chain(http.HandlerFunc(ok), httpx.RequestID(), httpx.BearerAuth(tc.tokens...))
			r := newRequest(t, http.MethodGet, "/", nil)
			if tc.authHeader != "" {
				r.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusUnauthorized {
				if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
					t.Errorf("WWW-Authenticate = %q, want Bearer", got)
				}
				if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
					t.Errorf("Content-Type = %q", ct)
				}
				if rec.Body.String() == "ok" {
					t.Error("handler ran despite the 401")
				}
			}
		})
	}
}

func TestBearerAuthDoesNotRunTheHandlerWhenRejected(t *testing.T) {
	called := false
	h := httpx.BearerAuth("tok")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/", nil))
	if called {
		t.Error("handler was called without credentials")
	}
}
