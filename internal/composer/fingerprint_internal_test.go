package composer

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The prompt and its version are fixed in a build, so the fingerprint's
// sensitivity to them is tested on the function that computes it. The other
// inputs are tested through the engine, in golden_test.go.
func TestFingerprintHashesEveryInput(t *testing.T) {
	tools := []byte(`[{"Name":"count_audience"}]`)
	base := fingerprint("model", "v1", "system prompt", "medium", tools)

	changed := map[string]string{
		"the model":          fingerprint("model-2", "v1", "system prompt", "medium", tools),
		"the prompt version": fingerprint("model", "v2", "system prompt", "medium", tools),
		"the prompt text":    fingerprint("model", "v1", "system prompt.", "medium", tools),
		"the effort":         fingerprint("model", "v1", "system prompt", "high", tools),
		"the tools":          fingerprint("model", "v1", "system prompt", "medium", []byte(`[]`)),
		// Parts are length-prefixed: moving a byte between neighbours is a change.
		"a byte moved between model and version": fingerprint("modelv", "1", "system prompt", "medium", tools),
	}
	for what, got := range changed {
		if got == base {
			t.Errorf("the fingerprint does not change with %s", what)
		}
	}
	if again := fingerprint("model", "v1", "system prompt", "medium", tools); again != base {
		t.Error("the fingerprint is not deterministic")
	}
}

// A conversation stored under prompt v1 (before the alternate-language copy,
// D-024) must not be replayed: its thinking blocks are bound to the old system
// prompt and tool list. The v1 text is kept in the repo for this.
func TestFingerprintOfPromptV1IsNotTheRunningOne(t *testing.T) {
	v1, err := os.ReadFile("prompts/system.v1.md")
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewEngine(Options{LLM: llm.NewScript(), CRM: noCRM{}, Catalog: segment.DefaultCatalog([]string{"İstanbul"}), Model: "claude-test-1"})
	if err != nil {
		t.Fatal(err)
	}
	toolsJSON, err := json.Marshal(e.tools)
	if err != nil {
		t.Fatal(err)
	}
	if old := fingerprint("claude-test-1", "v1", string(v1), e.opts.Effort, toolsJSON); old == e.Fingerprint() {
		t.Error("a conversation built under prompt v1 would be replayed under v2")
	}
	if e.PromptVersion() != "v2" {
		t.Errorf("PromptVersion = %q, want v2", e.PromptVersion())
	}
}

// noCRM is a CRM that is never called: the engine only needs one to exist.
type noCRM struct{}

func (noCRM) Count(context.Context, segment.Rule) (crmclient.Count, error) {
	return crmclient.Count{}, nil
}

func (noCRM) Sample(context.Context, segment.Rule, int, string) ([]crmclient.Customer, error) {
	return nil, nil
}

func (noCRM) FindCustomers(context.Context, string, int) ([]crmclient.Customer, error) {
	return nil, nil
}
