//go:build live

package eval_test

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/composer/eval"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

// passRate is the share of the briefs that must meet every expectation. A
// model answer is not deterministic, so the bar is not all of them.
const passRate = 0.8

// TestLive_MiniEval runs the five briefs against the real Anthropic API. It
// spends the key in ANTHROPIC_API_KEY, so it is only built with -tags live and
// is never part of make test:
//
//	make eval
//
// The client runs with LLM_THINKING_MISMATCH=error here, so any edit of the
// history that a thinking signature would notice fails the request loudly
// instead of being dropped quietly (model-migration.md, "in CI set error").
func TestLive_MiniEval(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Fatal("ANTHROPIC_API_KEY is not set: the live eval calls the real API and needs the key (make eval refuses to start without it)")
	}
	model := envOr("LLM_MODEL", "claude-opus-5-5")
	effort := envOr("LLM_EFFORT", "medium")

	client, err := anthropic.New(anthropic.Options{
		APIKey: config.Secret(key), Model: model, MismatchBehavior: "error",
		Log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})),
	})
	if err != nil {
		t.Fatal(err)
	}

	prices := eval.DefaultPrices()
	prices.InputPerMTok = envFloat("EVAL_PRICE_INPUT_PER_MTOK", prices.InputPerMTok)
	prices.OutputPerMTok = envFloat("EVAL_PRICE_OUTPUT_PER_MTOK", prices.OutputPerMTok)
	prices.CacheReadMult = envFloat("EVAL_CACHE_READ_MULT", prices.CacheReadMult)
	prices.CacheWriteMult = envFloat("EVAL_CACHE_WRITE_MULT", prices.CacheWriteMult)

	rep := eval.Run(t, eval.Options{LLM: client, Model: model, Effort: effort, Prices: prices, Cases: eval.DefaultCases()})

	// Printed whatever the verdict, and to stdout, so that the table is the
	// output of make eval and not only of a failure.
	fmt.Println(rep.Table())

	if !rep.HygieneOK() {
		t.Error("a hygiene check failed: the history drifted, the cache did not warm or the stored conversation differs from the model's; this is a bug of ours, not of the model")
	}
	if got := float64(rep.Passed()) / float64(len(rep.Cases)); got < passRate {
		t.Errorf("%d of %d briefs passed, below the bar of %.0f%%", rep.Passed(), len(rep.Cases), passRate*100)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envFloat(key string, def float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def
	}
	return f
}
