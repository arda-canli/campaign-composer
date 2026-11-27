package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
)

// Row 8: the api role says once which LLM it runs and why, whatever the mode,
// and never writes the key. Nothing else secret reaches the logs either, at
// debug level. Starting the role with a key builds the Anthropic client and
// makes no request.
func TestRun_TheLLMSelectionIsLoggedOnceAndNoSecretIsEverLogged(t *testing.T) {
	const key = "sk-ant-test-key-0123456789-abcdef"
	secrets := []string{
		key, "demo-password-1", "session-secret-0123456789-0123456789", "sms-callback-secret-0123456789-abcd",
		"email-callback-secret-0123456789-abc", "crm-token-0123456789", "sms-token-0123456789", "email-token-0123456789",
	}
	tests := []struct {
		name    string
		env     map[string]string
		wantLLM string
	}{
		{"auto with a key", map[string]string{"ANTHROPIC_API_KEY": key}, "anthropic"},
		{"demo with a key", map[string]string{"ANTHROPIC_API_KEY": key, "LLM_MODE": "demo"}, "demo"},
		{"auto without a key", nil, "demo"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := &servicetest.Buffer{}
			url, _ := pgtest.New(t)
			inst := startOnOverriding(t, url, "api", []string{"api"}, logs, mergeEnv(map[string]string{"LOG_LEVEL": "debug"}, tc.env), overrides{})
			if err := inst.Stop(); err != nil {
				t.Fatal(err)
			}

			selected := 0
			for _, rec := range logs.Records(t) {
				if msg, _ := rec["msg"].(string); strings.Contains(msg, "LLM selected") {
					selected++
					if rec["level"] != "INFO" || rec["llm"] != tc.wantLLM {
						t.Errorf("the selection line = %v, want an INFO naming the %s LLM", rec, tc.wantLLM)
					}
				}
				if rec["level"] == "WARN" && strings.Contains(fmt.Sprint(rec["msg"]), "ANTHROPIC_API_KEY") {
					t.Errorf("a warning about the key: %v", rec)
				}
			}
			if selected != 1 {
				t.Errorf("%d selection lines, want 1\n%s", selected, logs)
			}
			for _, secret := range secrets {
				if strings.Contains(logs.String(), secret) {
					t.Errorf("the logs carry a secret (%.6s...):\n%s", secret, logs)
				}
			}
		})
	}
}

// startupFailure runs an api role against crmURL, which it will not get a
// catalog from, and returns what run returned. The wait between attempts is
// not a real one, and nothing the failed start began may be left running.
func startupFailure(t *testing.T, crmURL string) error {
	t.Helper()
	url, _ := pgtest.New(t)
	getenv := envOf(withServices(map[string]string{"DATABASE_URL": url, "HTTP_ADDR": "127.0.0.1:0", "APP_ROLE": "api", "CRM_URL": crmURL}))
	before := goleak.IgnoreCurrent()
	ov := overrides{Catalog: func(o *catalogOptions) {
		o.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	}}

	err := runOverriding(t.Context(), nil, getenv, io.Discard, nil, ov)

	if leak := goleak.Find(before); leak != nil {
		t.Errorf("a failed startup left goroutines behind: %v", leak)
	}
	return err
}

func TestRun_TheAPIRoleFailsStartupWhenTheCrmNeverAnswers(t *testing.T) {
	err := startupFailure(t, "http://"+deadAddr(t))

	var un *crmclient.UnavailableError
	if err == nil || !errors.As(err, &un) {
		t.Fatalf("run = %v, want a startup error that wraps the crm being unavailable", err)
	}
	if !strings.Contains(err.Error(), "crm") || !strings.Contains(err.Error(), "catalog") {
		t.Errorf("run = %v, want it to say that the crm's catalog was not available", err)
	}
}

// A wrong token cannot be cured by waiting, and must not be echoed.
func TestRun_TheAPIRoleFailsStartupAtOnceWhenTheCrmRefusesItsToken(t *testing.T) {
	var asked int
	crm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"status":401,"code":"unauthorized","detail":"bad token"}`)
	}))
	t.Cleanup(crm.Close)

	err := startupFailure(t, crm.URL)

	var rej *crmclient.RequestError
	if !errors.As(err, &rej) || rej.Status != http.StatusUnauthorized {
		t.Fatalf("run = %v, want the crm's 401 refusal", err)
	}
	if asked != 1 {
		t.Errorf("the crm was asked %d times, want once: a refusal is not retried", asked)
	}
	if strings.Contains(err.Error(), "crm-token-0123456789") {
		t.Errorf("the token reached the error: %v", err)
	}
}

func TestVersionOf(t *testing.T) {
	tests := []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{"no build info", nil, false, "dev"},
		{"a go run or go test build", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, "dev"},
		{"a build with no version", &debug.BuildInfo{}, true, "dev"},
		{"a tagged build", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, true, "v1.2.3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := versionOf(tc.info, tc.ok); got != tc.want {
				t.Errorf("versionOf = %q, want %q", got, tc.want)
			}
		})
	}
}
