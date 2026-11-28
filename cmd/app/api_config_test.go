package main

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
)

// apiEnv is a valid configuration of the api role: servicesEnv already has the
// users, secrets and services, this adds the database.
func apiEnv(extra map[string]string) map[string]string {
	return withServices(mergeEnv(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db", "APP_ROLE": "api"}, extra))
}

// Row 1: every missing or invalid variable of the api role is named, all in
// one error.
func TestLoadConfig_TheAPIRoleNamesEveryMissingVariableTogether(t *testing.T) {
	_, err := loadConfig(envOf(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db", "APP_ROLE": "api"}))

	if err == nil {
		t.Fatal("loadConfig accepted an api role with nothing configured")
	}
	for _, name := range []string{
		"CRM_URL", "CRM_API_TOKEN", "SMS_SERVICE_URL", "SMS_SERVICE_TOKEN", "EMAIL_SERVICE_URL", "EMAIL_SERVICE_TOKEN",
		"DEMO_USERNAME", "DEMO_PASSWORD", "SESSION_SECRET", "SMS_CALLBACK_SECRET", "EMAIL_CALLBACK_SECRET",
	} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the error should name %s:\n%v", name, err)
		}
	}
}

// The worker never signs anyone in and never receives a callback, so its
// deployment must not have to carry those settings, nor may a leftover one
// stop it from starting.
func TestLoadConfig_TheWorkerRoleNeedsNoneOfTheAPISettings(t *testing.T) {
	env := map[string]string{
		"DATABASE_URL": "postgres://u:p@localhost/db", "APP_ROLE": "worker",
		"CRM_URL": "http://crm:8070", "CRM_API_TOKEN": "t", "SMS_SERVICE_URL": "http://sms:8090", "SMS_SERVICE_TOKEN": "t",
		"EMAIL_SERVICE_URL": "http://email:8090", "EMAIL_SERVICE_TOKEN": "t",
	}
	if _, err := loadConfig(envOf(env)); err != nil {
		t.Fatalf("a worker with no api settings: %v", err)
	}

	env["SESSION_SECRET"], env["LLM_MODE"], env["TRUSTED_PROXIES"], env["WORKER_URL"] = "short", "anthropic", "garbage", "ftp://worker"
	if _, err := loadConfig(envOf(env)); err != nil {
		t.Errorf("leftover api settings stopped a worker: %v", err)
	}
}

func TestLoadConfig_TheCombinedRoleNeedsTheAPISettingsToo(t *testing.T) {
	env := withServices(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"})
	delete(env, "SESSION_SECRET")

	_, err := loadConfig(envOf(env))

	if err == nil || !strings.Contains(err.Error(), "SESSION_SECRET") {
		t.Fatalf("err = %v, want the missing SESSION_SECRET named for the default (all) role", err)
	}
}

func TestLoadConfig_EveryInvalidAPIVariableIsNamedTogether(t *testing.T) {
	secrets := []string{"short-session", "short-next", "short-sms-cb", "short-sms-next", "short-email-cb", "short-email-next", "short-anthropic"}
	env := apiEnv(map[string]string{
		"SESSION_SECRET": secrets[0], "SESSION_SECRET_NEXT": secrets[1], "SESSION_TTL": "soon", "COOKIE_SECURE": "maybe",
		"TRUSTED_PROXIES":     "10.0.0.0/8,not-a-cidr",
		"SMS_CALLBACK_SECRET": secrets[2], "SMS_CALLBACK_SECRET_NEXT": secrets[3],
		"EMAIL_CALLBACK_SECRET": secrets[4], "EMAIL_CALLBACK_SECRET_NEXT": secrets[5],
		"SMS_SERVICE_MODE": "live", "EMAIL_SERVICE_MODE": "live", "APP_ENV": "production", "LLM_MODE": "gpt",
		"ANTHROPIC_API_KEY": secrets[6], "CRM_URL": "not a url",
	})

	_, err := loadConfig(envOf(env))

	if err == nil {
		t.Fatal("loadConfig accepted an invalid configuration")
	}
	for _, name := range []string{
		"SESSION_SECRET", "SESSION_SECRET_NEXT", "SESSION_TTL", "COOKIE_SECURE", "TRUSTED_PROXIES",
		"SMS_CALLBACK_SECRET", "SMS_CALLBACK_SECRET_NEXT", "EMAIL_CALLBACK_SECRET", "EMAIL_CALLBACK_SECRET_NEXT",
		"SMS_SERVICE_MODE", "EMAIL_SERVICE_MODE", "APP_ENV", "LLM_MODE", "CRM_URL",
	} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the error should name %s:\n%v", name, err)
		}
	}
	for _, secret := range secrets {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error leaks %q:\n%v", secret, err)
		}
	}
}

func TestLoadConfig_APIValuesOutsideTheirBounds(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"a 31-byte session secret", map[string]string{"SESSION_SECRET": strings.Repeat("k", 31)}, "SESSION_SECRET"},
		{"a short rotation secret", map[string]string{"SESSION_SECRET_NEXT": "too-short"}, "SESSION_SECRET_NEXT"},
		{"a session shorter than a second", map[string]string{"SESSION_TTL": "500ms"}, "SESSION_TTL"},
		{"a negative session", map[string]string{"SESSION_TTL": "-1h"}, "SESSION_TTL"},
		{"a proxy address without a prefix length", map[string]string{"TRUSTED_PROXIES": "10.0.0.1"}, "TRUSTED_PROXIES"},
		{"a short callback secret", map[string]string{"EMAIL_CALLBACK_SECRET": strings.Repeat("k", 31)}, "EMAIL_CALLBACK_SECRET"},
		{"an unknown environment", map[string]string{"APP_ENV": "staging"}, "APP_ENV"},
		{"a worker url that is not http", map[string]string{"WORKER_URL": "ftp://worker:8081"}, "WORKER_URL"},
		{"a worker url without a host", map[string]string{"WORKER_URL": "http://"}, "WORKER_URL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadConfig(envOf(apiEnv(tc.env)))

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to name %s", err, tc.want)
			}
		})
	}
}

// LLM_MODE=anthropic is a real mode now: with a key it loads, without one it
// is a startup failure that names both settings, and the key is never in the
// error.
func TestLoadConfig_LLMModeAnthropicNeedsItsKey(t *testing.T) {
	if _, err := loadConfig(envOf(apiEnv(map[string]string{"LLM_MODE": "anthropic", "ANTHROPIC_API_KEY": "sk-ant-secret-0123456789"}))); err != nil {
		t.Fatalf("LLM_MODE=anthropic with a key: %v", err)
	}

	_, err := loadConfig(envOf(apiEnv(map[string]string{"LLM_MODE": "anthropic", "SESSION_SECRET": "short-and-secret"})))

	if err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") || !strings.Contains(err.Error(), "LLM_MODE=anthropic") {
		t.Fatalf("err = %v, want the missing key named with the mode", err)
	}
	if !strings.Contains(err.Error(), "SESSION_SECRET") {
		t.Errorf("err = %v, want the LLM problem listed together with the others", err)
	}
	if strings.Contains(err.Error(), "short-and-secret") {
		t.Errorf("a secret reached the error:\n%v", err)
	}
}

func TestLoadConfig_APIDefaults(t *testing.T) {
	cfg, err := loadConfig(envOf(apiEnv(nil)))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.AppEnv != "demo" || cfg.LLMMode != "auto" || cfg.LLMModel != "claude-opus-5-5" || cfg.LLMEffort != "medium" {
		t.Errorf("app env %q, LLM %q/%q/%q; want demo, auto, claude-opus-5-5 and medium", cfg.AppEnv, cfg.LLMMode, cfg.LLMModel, cfg.LLMEffort)
	}
	if cfg.SMSServiceMode != "mock" || cfg.EmailServiceMode != "mock" {
		t.Errorf("service modes %q/%q, want mock/mock", cfg.SMSServiceMode, cfg.EmailServiceMode)
	}
	if cfg.SessionTTL != 12*time.Hour || cfg.CookieSecure || len(cfg.TrustedProxies) != 0 || cfg.SessionSecretNext != "" {
		t.Errorf("session TTL %s, cookie secure %v, proxies %v, next secret set %v; want 12h, false, none, no",
			cfg.SessionTTL, cfg.CookieSecure, cfg.TrustedProxies, cfg.SessionSecretNext != "")
	}
	if cfg.DemoUsername != "elif" || cfg.DemoPassword.Value() != "demo-password-1" || cfg.DemoDisplayName != "Elif K." {
		t.Errorf("demo user = %q / %q, want what the environment says", cfg.DemoUsername, cfg.DemoDisplayName)
	}
	if cfg.WorkerURL != "" {
		t.Errorf("WorkerURL = %q, want none: without it the status does not list a worker", cfg.WorkerURL)
	}
}

func TestLoadConfig_APIValuesAreRead(t *testing.T) {
	cfg, err := loadConfig(envOf(apiEnv(map[string]string{
		"APP_ENV": "uat", "SESSION_TTL": "2h", "COOKIE_SECURE": "true", "TRUSTED_PROXIES": " 172.18.0.0/16 , fd00::/8 ,",
		"SESSION_SECRET_NEXT":      "session-next-0123456789-0123456789",
		"SMS_CALLBACK_SECRET_NEXT": "sms-callback-next-0123456789-abcdef", "EMAIL_CALLBACK_SECRET_NEXT": "email-callback-next-0123456789-abc",
		"SMS_SERVICE_MODE": "prod", "EMAIL_SERVICE_MODE": "prod",
		"LLM_MODE": "demo", "LLM_MODEL": "claude-test-1", "LLM_EFFORT": "high", "WORKER_URL": "http://worker:8081",
	})))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorkerURL != "http://worker:8081" {
		t.Errorf("WorkerURL = %q, want http://worker:8081", cfg.WorkerURL)
	}

	if cfg.AppEnv != "uat" || cfg.SessionTTL != 2*time.Hour || !cfg.CookieSecure || cfg.SMSServiceMode != "prod" || cfg.EmailServiceMode != "prod" {
		t.Errorf("config = %+v, want the explicit values", cfg.apiConfig)
	}
	wantProxies := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("fd00::/8")}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0] != wantProxies[0] || cfg.TrustedProxies[1] != wantProxies[1] {
		t.Errorf("trusted proxies = %v, want %v (blanks around entries and a trailing comma are fine)", cfg.TrustedProxies, wantProxies)
	}
	if cfg.LLMMode != "demo" || cfg.LLMModel != "claude-test-1" || cfg.LLMEffort != "high" {
		t.Errorf("LLM = %q/%q/%q, want demo, claude-test-1, high", cfg.LLMMode, cfg.LLMModel, cfg.LLMEffort)
	}
	if cfg.SessionSecretNext.Value() == "" || cfg.SMSCallbackSecretNext.Value() == "" || cfg.EmailCallbackSecretNext.Value() == "" {
		t.Error("a rotation secret was not read")
	}
}

// Compose passes every optional setting as an empty string when .env does not
// set it: that must read as unset, not as a bad value.
func TestLoadConfig_BlankOptionalAPISettingsAreUnset(t *testing.T) {
	blank := map[string]string{}
	for _, k := range []string{
		"APP_ENV", "SESSION_SECRET_NEXT", "SESSION_TTL", "COOKIE_SECURE", "TRUSTED_PROXIES", "SMS_CALLBACK_SECRET_NEXT",
		"EMAIL_CALLBACK_SECRET_NEXT", "SMS_SERVICE_MODE", "EMAIL_SERVICE_MODE", "LLM_MODE", "LLM_MODEL", "LLM_EFFORT", "ANTHROPIC_API_KEY", "DEMO_DISPLAY_NAME", "WORKER_URL",
	} {
		blank[k] = ""
	}

	cfg, err := loadConfig(envOf(apiEnv(blank)))

	if err != nil {
		t.Fatalf("blank optional settings: %v", err)
	}
	if cfg.AppEnv != "demo" || cfg.LLMMode != "auto" || cfg.LLMModel != "claude-opus-5-5" || cfg.SessionTTL != 12*time.Hour {
		t.Errorf("blank settings did not fall back to the defaults: %+v", cfg.apiConfig)
	}
}

// The api reports the pacing, so it validates the worker's settings like the
// worker does, and names the same variables.
func TestLoadConfig_TheAPIRoleValidatesThePacingSettings(t *testing.T) {
	_, err := loadConfig(envOf(apiEnv(map[string]string{"SMS_RATE_PER_SEC": "0", "EMAIL_RATE_PER_SEC": "10001", "PACER_HEADROOM": "0.5"})))

	if err == nil {
		t.Fatal("loadConfig accepted an api role with impossible pacing")
	}
	for _, name := range []string{"SMS_RATE_PER_SEC", "EMAIL_RATE_PER_SEC", "PACER_HEADROOM"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the error should name %s:\n%v", name, err)
		}
	}
}

func TestAppConfig_EffectiveHeadroomIsThePacersDefaultWhenUnset(t *testing.T) {
	for headroom, want := range map[float64]float64{0: pacer.DefaultHeadroom, 0.25: 0.25, 0.49: 0.49} {
		if got := (appConfig{PacerHeadroom: headroom}).effectiveHeadroom(); got != want {
			t.Errorf("effectiveHeadroom(%v) = %v, want %v", headroom, got, want)
		}
	}
	if pacer.DefaultHeadroom != 0.10 {
		t.Errorf("the pacer's default headroom is %v: the README and .env.example say 10%%", pacer.DefaultHeadroom)
	}
}

func TestLoadConfig_DemoSignInPrefillDefaultsOffAndIsRead(t *testing.T) {
	cfg, err := loadConfig(envOf(apiEnv(nil)))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DemoSignInPrefill {
		t.Error("DemoSignInPrefill is on by default; it must be opt-in")
	}

	cfg, err = loadConfig(envOf(apiEnv(map[string]string{"DEMO_SIGNIN_PREFILL": "true"})))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DemoSignInPrefill {
		t.Error("DEMO_SIGNIN_PREFILL=true was not read")
	}

	cfg, err = loadConfig(envOf(apiEnv(map[string]string{"DEMO_SIGNIN_PREFILL": ""})))
	if err != nil || cfg.DemoSignInPrefill {
		t.Errorf("a blank value (compose passes one when .env is silent) = %v, %v; want off, no error", cfg.DemoSignInPrefill, err)
	}
}

func TestLoadConfig_UATRefusesToHandOutItsPassword(t *testing.T) {
	_, err := loadConfig(envOf(apiEnv(map[string]string{"APP_ENV": "uat", "DEMO_SIGNIN_PREFILL": "true"})))

	if err == nil || !strings.Contains(err.Error(), "DEMO_SIGNIN_PREFILL") || !strings.Contains(err.Error(), "uat") {
		t.Fatalf("err = %v, want one naming DEMO_SIGNIN_PREFILL and uat", err)
	}
	if strings.Contains(err.Error(), "demo-password-1") {
		t.Errorf("the error leaks the password:\n%v", err)
	}
	if _, err := loadConfig(envOf(apiEnv(map[string]string{"APP_ENV": "uat", "DEMO_SIGNIN_PREFILL": "false"}))); err != nil {
		t.Errorf("uat with the flag off: %v", err)
	}
}
