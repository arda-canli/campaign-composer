// Package composer runs one compose run of the campaign composer: it turns a
// marketer's brief, message or answer into a validated campaign proposal by
// owning the tool-use loop with Claude (rules §7, design §5).
//
// The engine is pure orchestration. It builds an append-only conversation,
// streams model turns through [llm.LLM], executes Claude's five narrow tools
// against the CRM, validates every proposal in Go with a bounded repair loop
// and handles every stop reason and budget. It has no HTTP, no database and no
// state between runs: persistence, the run lease and the SSE endpoint belong
// to the layer above, which stores [Result.Appended] and hands it back.
package composer

import (
	"crypto/sha256"
	_ "embed" // the prompt is a file in the repo, reviewed like code
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// promptVersion names the system prompt file. A change of the prompt is a new
// version and a new file: a conversation started under the old one cannot be
// replayed under the new one.
const promptVersion = "v1"

//go:embed prompts/system.v1.md
var systemV1 string

// Budgets bound a run. A zero field takes the default shown.
type Budgets struct {
	MaxTurns       int           // 8: every model call counts, re-issues included
	MaxRepairs     int           // 2: invalid proposals Claude may fix
	MaxInvalidJSON int           // 1: re-issues after propose input that is not a JSON object
	MaxNudges      int           // 1
	WallClock      time.Duration // 120s for the whole run
	MaxTokens      int           // 16000 per turn, thinking included
	MaxTokensCap   int           // 32000: the re-issue after max_tokens doubles up to this
	InputTokens    int           // 300000 for the run: input, cache read and cache write
	OutputTokens   int           // 40000 for the run
	MaxToolCalls   int           // 5 per turn; extra calls are answered with an error, unrun
	ToolTimeout    time.Duration // 5s per tool call
}

// Options configures [NewEngine].
type Options struct {
	LLM llm.LLM
	CRM CRM
	// Catalog is the CRM's, from its schema; the rule schema in the tools is
	// generated from it.
	Catalog segment.Catalog
	// Model is only for the fingerprint, logs and metrics: the LLM
	// implementation owns the model id it calls.
	Model string
	// Effort is "medium" when empty.
	Effort     string
	Budgets    Budgets
	Clock      clock.Clock
	Log        *slog.Logger
	Registerer prometheus.Registerer
}

// Engine runs compose runs. It is safe for concurrent use: a run keeps all
// its state to itself.
type Engine struct {
	opts    Options
	budgets Budgets
	system  string
	tools   []llm.Tool
	finger  string
	metrics *metrics
}

// NewEngine validates o and returns an Engine.
func NewEngine(o Options) (*Engine, error) {
	if o.LLM == nil {
		return nil, errors.New("composer: LLM is required")
	}
	if o.CRM == nil {
		return nil, errors.New("composer: CRM is required")
	}
	b, err := o.Budgets.withDefaults()
	if err != nil {
		return nil, err
	}
	if o.Effort == "" {
		o.Effort = "medium"
	}
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.Registerer == nil {
		o.Registerer = prometheus.NewRegistry()
	}
	m, err := newMetrics(o.Registerer, o.Model)
	if err != nil {
		return nil, fmt.Errorf("composer: register metrics: %w", err)
	}
	e := &Engine{opts: o, budgets: b, system: systemV1, tools: buildTools(o.Catalog), metrics: m}
	toolsJSON, err := json.Marshal(e.tools)
	if err != nil {
		return nil, fmt.Errorf("composer: encode tools: %w", err)
	}
	e.finger = fingerprint(o.Model, promptVersion, e.system, o.Effort, toolsJSON)
	return e, nil
}

// withDefaults fills the zero fields and rejects the impossible ones.
func (b Budgets) withDefaults() (Budgets, error) {
	for name, v := range map[string]int{
		"MaxTurns": b.MaxTurns, "MaxRepairs": b.MaxRepairs, "MaxInvalidJSON": b.MaxInvalidJSON, "MaxNudges": b.MaxNudges,
		"MaxTokens": b.MaxTokens, "MaxTokensCap": b.MaxTokensCap, "InputTokens": b.InputTokens, "OutputTokens": b.OutputTokens,
		"MaxToolCalls": b.MaxToolCalls, "WallClock": int(b.WallClock), "ToolTimeout": int(b.ToolTimeout),
	} {
		if v < 0 {
			return b, fmt.Errorf("composer: budget %s must not be negative", name)
		}
	}
	def := func(v *int, d int) {
		if *v == 0 {
			*v = d
		}
	}
	def(&b.MaxTurns, 8)
	def(&b.MaxRepairs, 2)
	def(&b.MaxInvalidJSON, 1)
	def(&b.MaxNudges, 1)
	def(&b.MaxTokens, 16000)
	def(&b.MaxTokensCap, 32000)
	def(&b.InputTokens, 300000)
	def(&b.OutputTokens, 40000)
	def(&b.MaxToolCalls, 5)
	if b.WallClock == 0 {
		b.WallClock = 120 * time.Second
	}
	if b.ToolTimeout == 0 {
		b.ToolTimeout = 5 * time.Second
	}
	if b.MaxTokensCap < b.MaxTokens {
		return b, errors.New("composer: budget MaxTokensCap must be at least MaxTokens")
	}
	return b, nil
}

// System returns the system prompt, byte-identical on every call: a thinking
// block's signature binds it, so it must never vary within a conversation.
func (e *Engine) System() string { return e.system }

// Tools returns the five tools in their fixed order: count_audience,
// sample_audience, find_customer, ask_marketer, propose_campaign. The tools
// are also frozen for a conversation, for the same reason as the prompt.
func (e *Engine) Tools() []llm.Tool { return slices.Clone(e.tools) }

// PromptVersion names the prompt file.
func (e *Engine) PromptVersion() string { return promptVersion }

// Fingerprint identifies what a conversation was built with. A conversation
// started under another fingerprint cannot be replayed: the preserved
// thinking would no longer match, and replaying it would be a 400.
func (e *Engine) Fingerprint() string { return e.finger }

// fingerprint hashes everything a stored conversation depends on. The prompt
// text is in it as well as its version, so an edit that forgot to bump the
// version still changes it. Each part is length-prefixed, so one cannot
// borrow bytes from the next.
func fingerprint(model, version, system, effort string, toolsJSON []byte) string {
	h := sha256.New()
	for _, part := range [][]byte{[]byte(model), []byte(version), []byte(system), []byte(effort), toolsJSON} {
		fmt.Fprintf(h, "%d:", len(part))
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}
