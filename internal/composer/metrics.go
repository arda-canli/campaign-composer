package composer

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// metrics are the composer's own, next to the generic HTTP ones of the api.
// Label values come from a fixed set: tool names, stop reasons and the like
// are model or provider text, and a metric label may not carry them.
type metrics struct {
	runs        *prometheus.CounterVec
	turns       prometheus.Histogram
	repairs     prometheus.Counter
	toolCalls   *prometheus.CounterVec
	llmRequests *prometheus.CounterVec
	tokens      *prometheus.CounterVec
	dropped     *prometheus.CounterVec
}

// newMetrics registers the composer's metrics on reg. A failure leaves reg
// as it was found.
func newMetrics(reg prometheus.Registerer, model string) (*metrics, error) {
	byModel := prometheus.Labels{"model": model}
	m := &metrics{
		runs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "composer_runs_total",
			Help: "Compose runs, by how they ended (proposed, question, failed, canceled).",
		}, []string{"end"}),
		turns: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "composer_turns",
			Help:    "Model calls per compose run, re-issues included.",
			Buckets: []float64{1, 2, 3, 4, 5, 6, 7, 8, 12, 16},
		}),
		repairs: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "composer_repairs_total",
			Help: "Invalid proposals sent back to Claude to repair.",
		}),
		toolCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "composer_tool_calls_total",
			Help: "Tool calls of Claude, by tool (unknown for any name that is not ours) and result (ok, error).",
		}, []string{"tool", "result"}),
		llmRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "llm_requests_total",
			Help:        "Model calls, by stop reason (other for any the loop does not know, error for a failed call).",
			ConstLabels: byModel,
		}, []string{"stop_reason"}),
		tokens: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "llm_tokens_total",
			Help:        "Tokens of the model calls, by kind (input, output, cache_read, cache_write).",
			ConstLabels: byModel,
		}, []string{"kind"}),
		dropped: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "composer_thinking_dropped_total",
			Help: "Thinking blocks the provider dropped because our history no longer matched their binding. Each one is a bug.",
		}, []string{"reason"}),
	}
	all := []prometheus.Collector{m.runs, m.turns, m.repairs, m.toolCalls, m.llmRequests, m.tokens, m.dropped}
	for i, c := range all {
		if err := reg.Register(c); err != nil {
			for _, done := range all[:i] {
				reg.Unregister(done)
			}
			return nil, err
		}
	}
	return m, nil
}

func (m *metrics) runEnded(res Result) {
	m.runs.WithLabelValues(string(res.End)).Inc()
	// A run rejected before any model call says nothing about how many turns
	// runs take.
	if res.Turns > 0 {
		m.turns.Observe(float64(res.Turns))
	}
	m.repairs.Add(float64(res.Repairs))
}

func (m *metrics) toolCall(name string, ok bool) {
	result := "error"
	if ok {
		result = "ok"
	}
	m.toolCalls.WithLabelValues(toolLabel(name), result).Inc()
}

func (m *metrics) llmRequest(stopReason string) { m.llmRequests.WithLabelValues(stopReason).Inc() }

func (m *metrics) llmResponse(stopReason string, u llm.Usage) {
	switch llm.StopReason(stopReason) {
	case llm.StopEndTurn, llm.StopToolUse, llm.StopMaxTokens, llm.StopRefusal, llm.StopPauseTurn:
	default:
		stopReason = "other"
	}
	m.llmRequest(stopReason)
	m.tokens.WithLabelValues("input").Add(float64(u.InputTokens))
	m.tokens.WithLabelValues("output").Add(float64(u.OutputTokens))
	m.tokens.WithLabelValues("cache_read").Add(float64(u.CacheReadTokens))
	m.tokens.WithLabelValues("cache_write").Add(float64(u.CacheWriteTokens))
}

func (m *metrics) thinkingDropped(reason string) {
	if reason == "" {
		reason = "unknown"
	}
	m.dropped.WithLabelValues(reason).Inc()
}
