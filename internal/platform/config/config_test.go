package config_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoaderReadsTypedValues(t *testing.T) {
	l := config.New(env(map[string]string{
		"NAME":    "worker",
		"PORT":    "8080",
		"RATIO":   "0.25",
		"DEBUG":   "true",
		"TIMEOUT": "1m30s",
		"MODE":    "mock",
		"API_KEY": "sk-secret",
		"REQ":     "present",
	}))

	if got := l.String("NAME", "x"); got != "worker" {
		t.Errorf("String = %q", got)
	}
	if got := l.Int("PORT", 1); got != 8080 {
		t.Errorf("Int = %d", got)
	}
	if got := l.Float("RATIO", 1); got != 0.25 {
		t.Errorf("Float = %v", got)
	}
	if got := l.Bool("DEBUG", false); !got {
		t.Errorf("Bool = %v", got)
	}
	if got := l.Duration("TIMEOUT", time.Second); got != 90*time.Second {
		t.Errorf("Duration = %v", got)
	}
	if got := l.OneOf("MODE", "prod", "mock", "prod"); got != "mock" {
		t.Errorf("OneOf = %q", got)
	}
	if got := l.Secret("API_KEY", true); got.Value() != "sk-secret" {
		t.Errorf("Secret.Value = %q", got.Value())
	}
	if got := l.Required("REQ"); got != "present" {
		t.Errorf("Required = %q", got)
	}
	if err := l.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
}

func TestLoaderFallsBackToDefaultsWhenUnsetOrBlank(t *testing.T) {
	l := config.New(env(map[string]string{"BLANK": "   "}))

	if got := l.String("MISSING", "dflt"); got != "dflt" {
		t.Errorf("String = %q", got)
	}
	if got := l.String("BLANK", "dflt"); got != "dflt" {
		t.Errorf("String(blank) = %q", got)
	}
	if got := l.Int("MISSING", 7); got != 7 {
		t.Errorf("Int = %d", got)
	}
	if got := l.Float("MISSING", 1.5); got != 1.5 {
		t.Errorf("Float = %v", got)
	}
	if got := l.Bool("MISSING", true); !got {
		t.Errorf("Bool = %v", got)
	}
	if got := l.Duration("MISSING", 3*time.Second); got != 3*time.Second {
		t.Errorf("Duration = %v", got)
	}
	if got := l.OneOf("MISSING", "json", "json", "text"); got != "json" {
		t.Errorf("OneOf = %q", got)
	}
	if got := l.Secret("MISSING", false); got.Value() != "" {
		t.Errorf("Secret = %q", got.Value())
	}
	if err := l.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
}

func TestLoaderCollectsEveryProblemInCallOrder(t *testing.T) {
	l := config.New(env(map[string]string{
		"WORKERS":  "many",
		"INTERVAL": "soon",
	}))

	l.Required("DATABASE_URL")
	l.Int("WORKERS", 4)
	l.Duration("INTERVAL", time.Second)

	err := l.Err()
	if err == nil {
		t.Fatal("Err = nil, want the three problems")
	}
	lines := strings.Split(err.Error(), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d problems, want 3:\n%v", len(lines), err)
	}
	for i, key := range []string{"DATABASE_URL", "WORKERS", "INTERVAL"} {
		if !strings.Contains(lines[i], key) {
			t.Errorf("problem %d = %q, want it to name %s", i, lines[i], key)
		}
	}
	if lines[0] != "DATABASE_URL is required" {
		t.Errorf("required message = %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "WORKERS: not an integer: ") {
		t.Errorf("int message = %q", lines[1])
	}
	if !strings.Contains(lines[1], "many") {
		t.Errorf("int message %q should include the offending value", lines[1])
	}
}

func TestLoaderReturnsDefaultAfterParseFailure(t *testing.T) {
	l := config.New(env(map[string]string{"N": "abc", "F": "x", "B": "maybe", "D": "5 parsecs"}))
	if got := l.Int("N", 9); got != 9 {
		t.Errorf("Int = %d, want default 9", got)
	}
	if got := l.Float("F", 2.5); got != 2.5 {
		t.Errorf("Float = %v, want default 2.5", got)
	}
	if got := l.Bool("B", true); !got {
		t.Errorf("Bool = %v, want default true", got)
	}
	if got := l.Duration("D", time.Minute); got != time.Minute {
		t.Errorf("Duration = %v, want default 1m", got)
	}
	msg := l.Err().Error()
	for _, want := range []string{"N: not an integer", "F: not a number", "B: not a boolean", "D: not a duration"} {
		if !strings.Contains(msg, want) {
			t.Errorf("Err() = %q, missing %q", msg, want)
		}
	}
}

func TestBoolUsesParseBoolSemantics(t *testing.T) {
	for in, want := range map[string]bool{"1": true, "t": true, "TRUE": true, "0": false, "f": false, "False": false} {
		l := config.New(env(map[string]string{"B": in}))
		if got := l.Bool("B", !want); got != want {
			t.Errorf("Bool(%q) = %v, want %v", in, got, want)
		}
		if err := l.Err(); err != nil {
			t.Errorf("Bool(%q) recorded %v", in, err)
		}
	}
}

func TestOneOfRejectsValuesOutsideTheSet(t *testing.T) {
	l := config.New(env(map[string]string{"FORMAT": "yaml"}))
	if got := l.OneOf("FORMAT", "json", "json", "text"); got != "json" {
		t.Errorf("OneOf = %q, want the default on error", got)
	}
	err := l.Err()
	if err == nil {
		t.Fatal("Err = nil, want a problem")
	}
	for _, want := range []string{"FORMAT", "json", "text", "yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Err() = %q, missing %q", err, want)
		}
	}
}

func TestSecretRequiredRecordsProblemWithoutLeaking(t *testing.T) {
	l := config.New(env(nil))
	l.Secret("API_KEY", true)
	if err := l.Err(); err == nil || err.Error() != "API_KEY is required" {
		t.Fatalf("Err = %v, want \"API_KEY is required\"", err)
	}
}

func TestSecretNeverPrintsItsValue(t *testing.T) {
	const raw = "sk-very-secret"
	s := config.Secret(raw)

	type holder struct{ Key config.Secret }
	h := holder{Key: s}

	prints := map[string]string{
		"struct %v":  fmt.Sprintf("%v", h),
		"struct %+v": fmt.Sprintf("%+v", h),
		"String()":   s.String(),
	}
	for _, verb := range []string{"%s", "%v", "%+v", "%#v", "%q", "%x"} {
		prints[verb] = fmt.Sprintf(verb, s)
	}
	for verb, out := range prints {
		if strings.Contains(out, raw) {
			t.Errorf("%s leaked the secret: %q", verb, out)
		}
	}
	if got := s.String(); got != "[redacted]" {
		t.Errorf("String() = %q, want [redacted]", got)
	}
	if got := config.Secret("").String(); got != "" {
		t.Errorf("empty String() = %q, want empty", got)
	}
	if s.Value() != raw {
		t.Errorf("Value() = %q, want the raw value", s.Value())
	}
}

func TestSecretIsRedactedInSlogAndJSON(t *testing.T) {
	const raw = "sk-very-secret"
	s := config.Secret(raw)

	for name, newHandler := range map[string]func(*bytes.Buffer) slog.Handler{
		"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
		"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
	} {
		var buf bytes.Buffer
		slog.New(newHandler(&buf)).Info("loaded", "api_key", s, slog.Any("grouped", map[string]config.Secret{"k": s}))
		out := buf.String()
		if strings.Contains(out, raw) {
			t.Errorf("%s handler leaked the secret: %s", name, out)
		}
		if !strings.Contains(out, "[redacted]") {
			t.Errorf("%s handler output lacks the redaction marker: %s", name, out)
		}
	}

	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("empty", "api_key", config.Secret(""))
	if strings.Contains(buf.String(), "redacted") {
		t.Errorf("empty secret should log as empty, got %s", buf.String())
	}

	b, err := json.Marshal(struct{ Key config.Secret }{s})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), raw) {
		t.Errorf("json.Marshal leaked the secret: %s", b)
	}
}
