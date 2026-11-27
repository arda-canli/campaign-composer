package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/crm/apitest"
	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
)

func TestAuth_EveryRouteNeedsTheToken(t *testing.T) {
	srv := standard(t)

	creds := []struct {
		name   string
		mutate func(*http.Request)
	}{
		{"no header", withoutToken},
		{"wrong token", withToken("not-the-token")},
		{"another scheme", func(r *http.Request) { r.Header.Set("Authorization", "Basic "+srv.Token) }},
	}
	for _, rt := range routes() {
		for _, c := range creds {
			t.Run(rt.Name+"/"+c.name, func(t *testing.T) {
				r := send(t, srv, rt.Method, rt.Path, rt.Body, c.mutate)

				problem(t, r, http.StatusUnauthorized, contract.CodeUnauthorized)
				if got := r.Header.Get("WWW-Authenticate"); got != "Bearer" {
					t.Errorf("WWW-Authenticate = %q, want Bearer", got)
				}
			})
		}
	}
}

func TestAuth_TheRotationTokenWorksToo(t *testing.T) {
	srv := apitest.Start(t, apitest.Options{Token: "current-token-0123456789", TokenNext: "next-token-0123456789", Customers: crmtest.Standard()})

	for _, token := range []string{"current-token-0123456789", "next-token-0123456789"} {
		expect(t, send(t, srv, http.MethodGet, "/v1/audience/schema", "", withToken(token)), http.StatusOK)
	}
	expect(t, send(t, srv, http.MethodGet, "/v1/audience/schema", "", withToken("old-token")), http.StatusUnauthorized)
}

func TestAuth_OperationalEndpointsStayOpen(t *testing.T) {
	srv := standard(t)

	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		expect(t, send(t, srv, http.MethodGet, path, "", withoutToken), http.StatusOK)
	}
}

// Answers carry customer data, so no proxy or browser cache may keep them.
func TestResponses_AreNotCacheable(t *testing.T) {
	srv := standard(t)

	for _, rt := range routes() {
		t.Run(rt.Name, func(t *testing.T) {
			r := send(t, srv, rt.Method, rt.Path, rt.Body)
			if got := r.Header.Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store (status %d)", got, r.Status)
			}
		})
	}
	if got := send(t, srv, http.MethodGet, "/v1/audience/schema", "", withoutToken).Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("a rejected request: Cache-Control = %q, want no-store", got)
	}
}

func TestBodies_AreStrict(t *testing.T) {
	srv := standard(t)
	const path = "/v1/audience/count"

	tests := []struct {
		name   string
		body   string
		mutate func(*http.Request)
		status int
	}{
		{"empty body", "", func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }, http.StatusBadRequest},
		{"malformed JSON", `{"rule":`, nil, http.StatusBadRequest},
		{"unknown top-level field", `{"rule":{"conditions":[]},"extra":1}`, nil, http.StatusBadRequest},
		{"unknown field inside a condition", `{"rule":{"conditions":[{"type":"event","bogus":1}]}}`, nil, http.StatusBadRequest},
		{"wrong type", `{"rule":"city is Istanbul"}`, nil, http.StatusBadRequest},
		{"two values", `{"rule":{"conditions":[]}} {}`, nil, http.StatusBadRequest},
		{"wrong content type", `{"rule":{"conditions":[]}}`, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, http.StatusUnsupportedMediaType},
		{"body over 256 KiB", `{"rule":{"conditions":[]},"pad":"` + strings.Repeat("x", 257<<10) + `"}`, nil, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mutate []func(*http.Request)
			if tc.mutate != nil {
				mutate = append(mutate, tc.mutate)
			}

			r := send(t, srv, http.MethodPost, path, tc.body, mutate...)

			problem(t, r, tc.status, contract.CodeInvalidRequest)
		})
	}
}
