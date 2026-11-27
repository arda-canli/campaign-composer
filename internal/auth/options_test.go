package auth_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

func TestNew_RejectsBadOptions(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*auth.Options)
		problem string
	}{
		{"empty username", func(o *auth.Options) { o.Username = "" }, "Username"},
		{"empty password", func(o *auth.Options) { o.Password = "" }, "Password"},
		{"no secret", func(o *auth.Options) { o.Secret = "" }, "Secret must be at least 32 bytes"},
		{"31-byte secret", func(o *auth.Options) { o.Secret = config.Secret(strings.Repeat("k", 31)) }, "Secret must be at least 32 bytes"},
		{"short rotation secret", func(o *auth.Options) { o.SecretNext = "too-short" }, "SecretNext must be empty or at least 32 bytes"},
		{"negative TTL", func(o *auth.Options) { o.TTL = -time.Hour }, "TTL"},
		{"TTL under a second", func(o *auth.Options) { o.TTL = 500 * time.Millisecond }, "TTL"},
		{"negative FailLimit", func(o *auth.Options) { o.FailLimit = -1 }, "FailLimit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := baseOptions()
			c.mutate(&o)

			a, err := auth.New(o)

			if err == nil {
				t.Fatalf("New succeeded (%v), want an error mentioning %q", a, c.problem)
			}
			if !strings.Contains(err.Error(), c.problem) {
				t.Errorf("error = %q, want it to mention %q", err, c.problem)
			}
		})
	}
}

func TestNew_ListsEveryProblemAtOnce(t *testing.T) {
	_, err := auth.New(auth.Options{Secret: "short", SecretNext: "short", TTL: -1, FailLimit: -1})

	if err == nil {
		t.Fatal("New succeeded, want an error")
	}
	for _, want := range []string{"Username", "Password", "Secret must", "SecretNext must", "TTL", "FailLimit"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}
}

func TestNew_NeverPutsASecretInAnError(t *testing.T) {
	_, err := auth.New(auth.Options{Username: username, Password: "s3cr3t-password", Secret: "s3cr3t-key", SecretNext: "s3cr3t-next"})

	if err == nil {
		t.Fatal("New succeeded, want an error")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("error leaks a secret: %q", err)
	}
}

func TestNew_Defaults(t *testing.T) {
	// Only what has no default: clock, logger and registerer are optional too.
	a, err := auth.New(auth.Options{Username: username, Password: password, Secret: config.Secret(strings.Repeat("k", 32))})
	if err != nil {
		t.Fatalf("New with the minimum options: %v", err)
	}
	mux := http.NewServeMux()
	a.Routes(mux)

	rec := postLogin(t, mux)

	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200: %s", rec.Code, rec.Body)
	}
	body := decodeSession(t, rec.Body.Bytes())
	if body.DisplayName != username {
		t.Errorf("display_name = %q, want the username as the fallback", body.DisplayName)
	}
	if c := sessionCookie(t, rec); c.MaxAge != 12*3600 {
		t.Errorf("default Max-Age = %d, want %d", c.MaxAge, 12*3600)
	}
	if time.Until(body.ExpiresAt) < 11*time.Hour {
		t.Errorf("expires_at = %v, want about 12h from now (the real clock)", body.ExpiresAt)
	}
}

func TestNew_ASecondRegistrationOnOneRegistryIsAnError(t *testing.T) {
	reg := prometheus.NewRegistry()
	o := baseOptions()
	o.Registerer = reg
	if _, err := auth.New(o); err != nil {
		t.Fatal(err)
	}

	if _, err := auth.New(o); err == nil {
		t.Error("registering the metrics twice on one registry succeeded, want an error")
	}
}
