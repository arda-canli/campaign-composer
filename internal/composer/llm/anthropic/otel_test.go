package anthropic_test

import (
	"context"
	"net/http"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
)

// liveSpan is a span with a valid context, which is what makes a propagator
// write a trace-context header.
type liveSpan struct {
	noop.Span
	sc trace.SpanContext
}

func (s liveSpan) SpanContext() trace.SpanContext { return s.sc }

type liveTracer struct{ noop.Tracer }

func (liveTracer) Start(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1, 2, 3}, SpanID: trace.SpanID{4, 5}, TraceFlags: trace.FlagsSampled,
	})
	return trace.ContextWithSpanContext(ctx, sc), liveSpan{sc: sc}
}

type liveProvider struct{ noop.TracerProvider }

func (liveProvider) Tracer(string, ...trace.TracerOption) trace.Tracer { return liveTracer{} }

// The SDK emits a span, and sends the trace context to the API, for every
// call if the application registers an OpenTelemetry provider. This is the one
// call that leaves for a third party, so it carries neither.
func TestEnvironment_ARegisteredTracerProviderAddsNothingToTheRequest(t *testing.T) {
	otel.SetTracerProvider(liveProvider{})
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(noop.NewTracerProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
	})
	rt := &capture{}
	c, err := anthropic.New(anthropic.Options{APIKey: fakeKey, Model: "claude-test-1", HTTPClient: &http.Client{Transport: rt}})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.Turn(deadline(t), baseRequest(), nil); err != nil {
		t.Fatalf("Turn: %v", err)
	}

	if got := rt.reqs[0].Header.Get("Traceparent"); got != "" {
		t.Errorf("traceparent = %q: the request carries the application's trace context to the provider", got)
	}
}
