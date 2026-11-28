package auth_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/auth"
)

func withPrefill(o *auth.Options) { o.PrefillSignIn = true }

func TestPrefill_EnabledAnswersTheDemoCredentialsWithoutASession(t *testing.T) {
	f := newFixture(t, withPrefill)

	rec := f.do(http.MethodGet, "/v1/session/demo")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 2 || body["username"] != username || body["password"] != password {
		t.Errorf("body = %v, want exactly the username and password", body)
	}
}

func TestPrefill_DisabledIsAnUnknownRoute(t *testing.T) {
	f := newFixture(t)

	rec := f.do(http.MethodGet, "/v1/session/demo")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), password) {
		t.Error("the body carries the password")
	}
}

func TestPrefill_TheSignInStillWorksAndThePasswordIsNeverLogged(t *testing.T) {
	f := newFixture(t, withPrefill)

	f.do(http.MethodGet, "/v1/session/demo")
	f.do(http.MethodGet, "/v1/session/demo", withHeader("Sec-Fetch-Site", "cross-site"))
	if rec := f.login(username, password); rec.Code != http.StatusOK {
		t.Fatalf("sign-in = %d, want 200", rec.Code)
	}

	if logs := f.logs.String(); strings.Contains(logs, password) {
		t.Errorf("the logs contain the password:\n%s", logs)
	}
}
