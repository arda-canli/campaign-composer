package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
)

// anthropicKey is recognisable: a test that finds it in a log or an error has
// found a leak.
const anthropicKey = "sk-ant-test-key-0123456789-abcdef"

// Row 8: the mode table. auto is the demo until a key is set, demo never calls
// Claude whatever the environment holds, and anthropic without a key is a
// startup failure that names both settings.
func TestLLM_TheModeTable(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		wantMode string // what /v1/app reports
		wantErr  []string
	}{
		{"auto without a key", nil, "demo", nil},
		{"auto with a key", map[string]string{"ANTHROPIC_API_KEY": anthropicKey}, "anthropic", nil},
		{"demo with a key", map[string]string{"LLM_MODE": "demo", "ANTHROPIC_API_KEY": anthropicKey}, "demo", nil},
		{"demo without a key", map[string]string{"LLM_MODE": "demo"}, "demo", nil},
		{"anthropic with a key", map[string]string{"LLM_MODE": "anthropic", "ANTHROPIC_API_KEY": anthropicKey}, "anthropic", nil},
		{"anthropic without a key", map[string]string{"LLM_MODE": "anthropic"}, "", []string{"ANTHROPIC_API_KEY", "LLM_MODE"}},
		{"a blank key is no key", map[string]string{"LLM_MODE": "auto", "ANTHROPIC_API_KEY": "  "}, "demo", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadConfig(envOf(apiEnv(tc.env)))

			if len(tc.wantErr) > 0 {
				if err == nil {
					t.Fatal("loadConfig accepted it")
				}
				for _, name := range tc.wantErr {
					if !strings.Contains(err.Error(), name) {
						t.Errorf("the error should name %s:\n%v", name, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.effectiveLLMMode(); got != tc.wantMode {
				t.Errorf("effectiveLLMMode = %q, want %q", got, tc.wantMode)
			}
			model, err := cfg.newLLM(t.Context(), discardLog())
			if err != nil {
				t.Fatalf("newLLM: %v", err)
			}
			_, isClaude := model.(*anthropic.Client)
			if isClaude != (tc.wantMode == "anthropic") {
				t.Errorf("newLLM built a %T for the %q mode", model, tc.wantMode)
			}
		})
	}
}

// One line says which LLM runs and why, whatever the mode, and no line holds
// the key.
func TestLLM_TheSelectionIsLoggedOnceAndNeverWithTheKey(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantLLM string
	}{
		{"auto with a key", map[string]string{"ANTHROPIC_API_KEY": anthropicKey}, "anthropic"},
		{"auto without a key", nil, "demo"},
		{"demo with a key", map[string]string{"LLM_MODE": "demo", "ANTHROPIC_API_KEY": anthropicKey}, "demo"},
		{"anthropic", map[string]string{"LLM_MODE": "anthropic", "ANTHROPIC_API_KEY": anthropicKey}, "anthropic"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadConfig(envOf(apiEnv(tc.env)))
			if err != nil {
				t.Fatal(err)
			}
			logs := &servicetest.Buffer{}

			if _, err := cfg.newLLM(t.Context(), slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))); err != nil {
				t.Fatal(err)
			}

			var lines []map[string]any
			for _, rec := range logs.Records(t) {
				if msg, _ := rec["msg"].(string); strings.Contains(msg, "LLM") {
					lines = append(lines, rec)
				}
			}
			if len(lines) != 1 {
				t.Fatalf("%d lines about the LLM, want 1:\n%s", len(lines), logs)
			}
			line := lines[0]
			reason, _ := line["reason"].(string)
			if line["level"] != "INFO" || line["llm"] != tc.wantLLM || reason == "" {
				t.Errorf("the line = %v, want an INFO naming the %s LLM and the reason", line, tc.wantLLM)
			}
			if strings.Contains(logs.String(), anthropicKey) || strings.Contains(logs.String(), "ignored") {
				t.Errorf("the logs carry the key, or still say it is ignored:\n%s", logs)
			}
		})
	}
}

func TestLLM_EffortModelTimeoutAndMismatchSettings(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		cfg, err := loadConfig(envOf(apiEnv(nil)))
		if err != nil {
			t.Fatal(err)
		}

		if cfg.LLMModel != "claude-opus-5-5" || cfg.LLMEffort != "medium" || cfg.LLMTimeout != 120*time.Second || cfg.LLMThinkingMismatch != "drop_block" {
			t.Errorf("defaults = %q %q %s %q, want claude-opus-5-5, medium, 120s, drop_block", cfg.LLMModel, cfg.LLMEffort, cfg.LLMTimeout, cfg.LLMThinkingMismatch)
		}
	})

	t.Run("every documented effort is accepted", func(t *testing.T) {
		for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
			cfg, err := loadConfig(envOf(apiEnv(map[string]string{"LLM_EFFORT": effort})))
			if err != nil || cfg.LLMEffort != effort {
				t.Errorf("LLM_EFFORT=%s: %v, %q", effort, err, cfg.LLMEffort)
			}
		}
	})

	t.Run("values read", func(t *testing.T) {
		cfg, err := loadConfig(envOf(apiEnv(map[string]string{"LLM_TIMEOUT": "45s", "LLM_THINKING_MISMATCH": "error", "LLM_MODEL": "claude-test-9"})))
		if err != nil {
			t.Fatal(err)
		}

		if cfg.LLMTimeout != 45*time.Second || cfg.LLMThinkingMismatch != "error" || cfg.LLMModel != "claude-test-9" {
			t.Errorf("read %s %q %q", cfg.LLMTimeout, cfg.LLMThinkingMismatch, cfg.LLMModel)
		}
	})

	t.Run("bad values are named together", func(t *testing.T) {
		_, err := loadConfig(envOf(apiEnv(map[string]string{"LLM_EFFORT": "extreme", "LLM_TIMEOUT": "0s", "LLM_THINKING_MISMATCH": "ignore"})))

		if err == nil {
			t.Fatal("loadConfig accepted them")
		}
		for _, name := range []string{"LLM_EFFORT", "LLM_TIMEOUT", "LLM_THINKING_MISMATCH"} {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("the error should name %s:\n%v", name, err)
			}
		}
	})

	for _, bad := range []string{"soon", "-5s", "500ms"} {
		if _, err := loadConfig(envOf(apiEnv(map[string]string{"LLM_TIMEOUT": bad}))); err == nil || !strings.Contains(err.Error(), "LLM_TIMEOUT") {
			t.Errorf("LLM_TIMEOUT=%s: err = %v, want it named", bad, err)
		}
	}
}

// The client newLLM builds carries the configuration: the key, the model and
// what the API does with a thinking block that no longer matches.
func TestLLM_TheClientCarriesTheConfiguration(t *testing.T) {
	srv := anthropictest.Start(t)
	srv.Enqueue(anthropictest.SSE(anthropictest.NewStream(anthropictest.Usage{Input: 1}, "[]").Text("ok").End("end_turn", 1)))
	cfg, err := loadConfig(envOf(apiEnv(map[string]string{
		"ANTHROPIC_API_KEY": anthropicKey, "LLM_MODEL": "claude-test-9", "LLM_THINKING_MISMATCH": "error",
	})))
	if err != nil {
		t.Fatal(err)
	}
	cfg.anthropicBaseURL = srv.URL
	model, err := cfg.newLLM(t.Context(), discardLog())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	_, err = model.Turn(ctx, llm.TurnRequest{
		System: "s", MaxTokens: 100, Effort: cfg.LLMEffort,
		Messages: []llm.Message{{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockText, Text: "hi"}}}},
	}, nil)

	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	body := string(reqs[0].Body)
	for _, want := range []string{`"model":"claude-test-9"`, `"prefix_mismatch_behavior":"error"`, `"effort":"medium"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the request lacks %s:\n%s", want, body)
		}
	}
	if got := reqs[0].Header.Get("X-Api-Key"); got != anthropicKey {
		t.Errorf("x-api-key = %q, want the configured key", got)
	}
}

// /v1/app tells the UI which LLM it is really talking to, the model included.
func TestApp_ReportsTheLLMThatActuallyRuns(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		wantMode string
	}{
		{"a key in auto mode", map[string]string{"ANTHROPIC_API_KEY": anthropicKey, "LLM_MODEL": "claude-test-2"}, "anthropic"},
		{"a key in demo mode", map[string]string{"ANTHROPIC_API_KEY": anthropicKey, "LLM_MODEL": "claude-test-2", "LLM_MODE": "demo"}, "demo"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newStack(t, stackOptions{env: tc.env})
			s.login()

			got := getJSON[struct {
				LLM struct{ Mode, Model string }
			}](s, "/v1/app")

			if got.LLM.Mode != tc.wantMode || got.LLM.Model != "claude-test-2" {
				t.Errorf("llm = %+v, want %s and the configured model", got.LLM, tc.wantMode)
			}
		})
	}
}
