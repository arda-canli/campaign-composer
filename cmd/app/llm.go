package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/demo"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

const (
	defaultLLMModel   = "claude-opus-5-5"
	defaultLLMEffort  = "medium"
	defaultLLMTimeout = 120 * time.Second
	// minLLMTimeout keeps a value like "30" (parsed as an error) or "500ms"
	// from becoming a client that can never finish a turn.
	minLLMTimeout = time.Second

	llmAuto      = "auto"
	llmDemo      = "demo"
	llmAnthropic = "anthropic"

	mismatchDrop  = "drop_block"
	mismatchError = "error"
)

// llmConfig is how the api role picks and configures its language model.
type llmConfig struct {
	// LLMMode is auto, demo or anthropic. LLMModel and LLMEffort also feed the
	// engine and its fingerprint.
	LLMMode, LLMModel, LLMEffort string
	// LLMTimeout bounds one request to Anthropic, the stream included; the
	// engine's own wall clock still wins when it is shorter.
	LLMTimeout time.Duration
	// LLMThinkingMismatch is what the API does with a thinking block that no
	// longer matches the history: drop_block degrades, error fails loudly
	// (the live eval runs with it).
	LLMThinkingMismatch string
	AnthropicAPIKey     config.Secret

	// anthropicBaseURL points the client at a fake server. No variable sets
	// it: the one outbound call goes to Anthropic.
	anthropicBaseURL string
}

// loadLLM reads the LLM settings through l and returns the problems it checks
// itself. A key is never part of an error.
func (c *llmConfig) loadLLM(l *config.Loader) []error {
	c.LLMMode = l.OneOf("LLM_MODE", llmAuto, llmAuto, llmDemo, llmAnthropic)
	c.LLMModel = l.String("LLM_MODEL", defaultLLMModel)
	c.LLMEffort = l.OneOf("LLM_EFFORT", defaultLLMEffort, anthropic.Efforts()...)
	c.LLMTimeout = l.Duration("LLM_TIMEOUT", defaultLLMTimeout)
	c.LLMThinkingMismatch = l.OneOf("LLM_THINKING_MISMATCH", mismatchDrop, mismatchDrop, mismatchError)
	c.AnthropicAPIKey = l.Secret("ANTHROPIC_API_KEY", false)

	var errs []error
	if c.LLMTimeout < minLLMTimeout {
		errs = append(errs, fmt.Errorf("LLM_TIMEOUT: must be at least %s (got %s)", minLLMTimeout, c.LLMTimeout))
	}
	if c.LLMMode == llmAnthropic && c.AnthropicAPIKey.Value() == "" {
		errs = append(errs, errors.New("ANTHROPIC_API_KEY: required when LLM_MODE=anthropic"))
	}
	return errs
}

// useAnthropic says whether Claude is the model: always in anthropic mode, in
// auto mode when there is a key, never in demo mode.
func (c llmConfig) useAnthropic() bool {
	switch c.LLMMode {
	case llmAnthropic:
		return true
	case llmAuto:
		return c.AnthropicAPIKey.Value() != ""
	}
	return false
}

// effectiveLLMMode is the mode the app really runs in, as /v1/app reports it.
func (c llmConfig) effectiveLLMMode() string {
	if c.useAnthropic() {
		return api.LLMAnthropic
	}
	return api.LLMDemo
}

// newLLM builds the model the mode selects and says, in one line, which it
// is and why. The key itself never reaches a log.
func (c llmConfig) newLLM(ctx context.Context, log *slog.Logger) (llm.LLM, error) {
	if !c.useAnthropic() {
		reason := "LLM_MODE=demo"
		if c.LLMMode == llmAuto {
			reason = "LLM_MODE=auto and ANTHROPIC_API_KEY is not set"
		}
		log.InfoContext(ctx, "composer LLM selected", "llm", llmDemo, "mode", c.LLMMode, "reason", reason)
		return demo.New(demo.Options{}), nil
	}

	client, err := anthropic.New(anthropic.Options{
		APIKey: c.AnthropicAPIKey, Model: c.LLMModel, Timeout: c.LLMTimeout, MismatchBehavior: c.LLMThinkingMismatch,
		BaseURL: c.anthropicBaseURL, Log: log,
	})
	if err != nil {
		return nil, fmt.Errorf("anthropic client: %w", err)
	}
	reason := "LLM_MODE=anthropic"
	if c.LLMMode == llmAuto {
		reason = "LLM_MODE=auto and ANTHROPIC_API_KEY is set"
	}
	log.InfoContext(ctx, "composer LLM selected", "llm", llmAnthropic, "mode", c.LLMMode, "model", c.LLMModel, "reason", reason)
	return client, nil
}
