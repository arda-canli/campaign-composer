package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/auth"
)

// concrete fills the wildcards of a pattern with ids and splits it into method
// and path.
func concrete(pattern string) (method, path string) {
	method, path, _ = strings.Cut(pattern, " ")
	path = strings.NewReplacer("{id}", uuid.NewString(), "{mid}", uuid.NewString()).Replace(path)
	return method, path
}

// Row 10: nothing is reachable without the session.
func TestAuth_EveryRouteAnswers401WithoutASession(t *testing.T) {
	f := newFixture(t)
	patterns := f.api.Patterns()
	if len(patterns) < 9 {
		t.Fatalf("only %d patterns: %v", len(patterns), patterns)
	}
	f.spy.reset()

	for _, pattern := range patterns {
		t.Run(pattern, func(t *testing.T) {
			method, path := concrete(pattern)
			var body any
			if method != http.MethodGet {
				body = map[string]any{"brief": "b", "version": 1}
			}

			rec := f.anonymous(method, path, body)

			wantProblem(t, rec, http.StatusUnauthorized, auth.CodeUnauthenticated)
		})
	}
	if n := f.spy.total(); n != 0 {
		t.Errorf("the store was used %d times by unauthenticated requests", n)
	}
	if calls := f.approver.asked(); len(calls) != 0 {
		t.Errorf("the approver was called by an unauthenticated request: %+v", calls)
	}
}

func TestAuth_AnExpiredOrForgedCookieIsRefusedToo(t *testing.T) {
	f := newFixture(t)

	forged := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "eyJ2IjoxfQ.AAAA"}) }

	wantProblem(t, f.anonymous(http.MethodGet, "/v1/campaigns", nil, forged), http.StatusUnauthorized, auth.CodeUnauthenticated)
}

func TestAuth_ACrossSitePostIsRefusedBeforeAnythingHappens(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.spy.reset()
	crossSite := func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }

	for _, tt := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/v1/campaigns", map[string]string{"brief": "b"}},
		{http.MethodPatch, "/v1/campaigns/" + c.ID.String(), map[string]any{"version": 1, "name": "x"}},
		{http.MethodPost, "/v1/campaigns/" + c.ID.String() + "/check", map[string]any{}},
		{http.MethodPost, "/v1/campaigns/" + c.ID.String() + "/approve", map[string]any{"version": 1}},
		{http.MethodPost, "/v1/campaigns/" + c.ID.String() + "/unschedule", map[string]any{"version": 1}},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			wantProblem(t, f.do(tt.method, tt.path, tt.body, crossSite), http.StatusForbidden, auth.CodeCrossSite)
		})
	}

	if n := f.spy.total(); n != 0 {
		t.Errorf("the store was used %d times by cross-site requests", n)
	}
	if calls := f.approver.asked(); len(calls) != 0 {
		t.Errorf("the approver was called by a cross-site request: %+v", calls)
	}
	if got := f.campaign(c.ID); got.Version != 1 || got.Name != c.Name {
		t.Errorf("a cross-site edit changed the campaign: %+v", got)
	}
}

func TestAuth_ASignedInUserCanReadAndWrite(t *testing.T) {
	f := newFixture(t)

	for _, tt := range []struct {
		method, path string
		body         any
		want         int
	}{
		{http.MethodGet, "/v1/system", nil, http.StatusOK},
		{http.MethodGet, "/v1/campaigns", nil, http.StatusOK},
		{http.MethodPost, "/v1/campaigns", map[string]string{"brief": "b"}, http.StatusCreated},
	} {
		if rec := f.do(tt.method, tt.path, tt.body); rec.Code != tt.want {
			t.Errorf("%s %s: status = %d, want %d", tt.method, tt.path, rec.Code, tt.want)
		}
	}
}

func TestResponsesAreNeverCached(t *testing.T) {
	f := newFixture(t)

	for _, rec := range []interface{ Header() http.Header }{
		f.do(http.MethodGet, "/v1/campaigns", nil),
		f.do(http.MethodGet, "/v1/system", nil),
		f.do(http.MethodGet, "/v1/campaigns/"+uuid.NewString(), nil),
	} {
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
	}
}
