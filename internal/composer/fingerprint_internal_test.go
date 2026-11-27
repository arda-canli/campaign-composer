package composer

import "testing"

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
