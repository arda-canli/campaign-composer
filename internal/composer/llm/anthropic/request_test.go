package anthropic_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
)

// send makes one turn against a server that answers okStream and returns the
// one request it received.
func send(t *testing.T, req llm.TurnRequest, mods ...func(*anthropic.Options)) anthropictest.Request {
	t.Helper()
	srv := anthropictest.Start(t)
	srv.Enqueue(okStream())
	c := newClient(t, srv, mods...)

	if _, err := c.Turn(deadline(t), req, nil); err != nil {
		t.Fatalf("Turn: %v", err)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the server got %d requests, want 1", len(reqs))
	}
	return reqs[0]
}

// Row 1: the request body, decoded and checked field by field.
func TestRequest_BodyCarriesEverySetting(t *testing.T) {
	req := baseRequest()

	r := send(t, req)
	body := decode(t, r.Body)

	if r.Method != http.MethodPost || r.Path != "/v1/messages" || r.Query != "beta=true" {
		t.Errorf("request is %s %s?%s, want POST /v1/messages?beta=true (the beta namespace)", r.Method, r.Path, r.Query)
	}
	if got := body["model"]; got != "claude-test-1" {
		t.Errorf("model = %v, want claude-test-1", got)
	}
	if got := body["max_tokens"]; got != float64(16000) {
		t.Errorf("max_tokens = %v, want 16000: the engine's budget, thinking included", got)
	}
	if got := body["stream"]; got != true {
		t.Errorf("stream = %v, want true", got)
	}

	wantThinking := map[string]any{"type": "adaptive", "block_binding": map[string]any{"prefix_mismatch_behavior": "drop_block"}}
	if diff := cmp.Diff(wantThinking, body["thinking"]); diff != "" {
		t.Errorf("thinking (-want +got); never enabled or disabled, which is a 400 on Opus 5.5:\n%s", diff)
	}
	if diff := cmp.Diff(map[string]any{"effort": "medium"}, body["output_config"]); diff != "" {
		t.Errorf("output_config (-want +got):\n%s", diff)
	}

	wantSystem := []any{map[string]any{
		"type": "text", "text": req.System, "cache_control": map[string]any{"type": "ephemeral", "ttl": "1h"},
	}}
	if diff := cmp.Diff(wantSystem, body["system"]); diff != "" {
		t.Errorf("system (-want +got); one block carrying the 1h breakpoint that also covers the tools:\n%s", diff)
	}
	if diff := cmp.Diff(map[string]any{"type": "ephemeral", "ttl": "1h"}, body["cache_control"]); diff != "" {
		t.Errorf("top-level cache_control (-want +got); automatic caching for the growing tail:\n%s", diff)
	}
}

func TestRequest_HeadersCarryTheBetaAndOnlyTheAPIKey(t *testing.T) {
	r := send(t, baseRequest())

	if got := r.Header.Values("Anthropic-Beta"); !slices.Equal(got, []string{"thinking-binding-controls-2026-08-01"}) {
		t.Errorf("anthropic-beta = %q, want exactly thinking-binding-controls-2026-08-01", got)
	}
	if got := r.Header.Get("X-Api-Key"); got != fakeKey {
		t.Errorf("x-api-key = %q, want the configured key", got)
	}
	if r.Header.Get("Anthropic-Version") == "" {
		t.Error("anthropic-version is missing")
	}
	if got := r.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("content-type = %q, want application/json", got)
	}
}

// Row 1: the tools, in order, with their flags, and the schema exactly as it
// was given, property order included: propose_campaign's fields are ordered so
// that the audience streams before the copy.
func TestRequest_ToolsKeepOrderFlagsAndSchemaVerbatim(t *testing.T) {
	req := baseRequest()

	r := send(t, req)

	var body struct {
		Tools []struct {
			Name                string          `json:"name"`
			Description         string          `json:"description"`
			Strict              *bool           `json:"strict"`
			EagerInputStreaming *bool           `json:"eager_input_streaming"`
			InputSchema         json.RawMessage `json:"input_schema"`
			CacheControl        any             `json:"cache_control"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) != len(req.Tools) {
		t.Fatalf("%d tools sent, want %d", len(body.Tools), len(req.Tools))
	}
	for i, want := range req.Tools {
		got := body.Tools[i]
		if got.Name != want.Name || got.Description != want.Description {
			t.Errorf("tool %d = %q %q, want %q %q (the order is part of the cached prefix)", i, got.Name, got.Description, want.Name, want.Description)
		}
		if got.Strict == nil || *got.Strict != want.Strict {
			t.Errorf("tool %s strict = %v, want %v", want.Name, got.Strict, want.Strict)
		}
		if eager := got.EagerInputStreaming != nil && *got.EagerInputStreaming; eager != want.EagerInputStreaming {
			t.Errorf("tool %s eager_input_streaming = %v, want %v", want.Name, eager, want.EagerInputStreaming)
		}
		if got.CacheControl != nil {
			t.Errorf("tool %s carries cache_control; the system breakpoint covers tools and system together", want.Name)
		}
		schema, err := json.Marshal(want.Schema)
		if err != nil {
			t.Fatal(err)
		}
		// The SDK writes compact JSON with HTML escaping on, so that is the
		// form that is compared; the bytes, property order included, must match.
		if !bytes.Equal(got.InputSchema, compact(t, schema)) {
			t.Errorf("tool %s input_schema differs from the schema given:\n got %s\nwant %s", want.Name, got.InputSchema, compact(t, schema))
		}
	}
}

func TestRequest_ToolFlagsThatAreOffAreNotSent(t *testing.T) {
	req := baseRequest()
	req.Tools = []llm.Tool{{Name: "plain", Description: "d", Schema: map[string]any{"type": "object"}}}

	r := send(t, req)

	tool, _ := sub(decode(t, r.Body), "tools", 0).(map[string]any)
	if tool["name"] != "plain" {
		t.Fatalf("the tool was not sent: %v", tool)
	}
	if has(tool, "strict") || has(tool, "eager_input_streaming") {
		t.Errorf("an unflagged tool was sent with flags: %v", tool)
	}
}

// Forced tool choice is a 400 on Opus 5.5, sampling parameters were removed,
// and an assistant prefill is not supported: none of them may ever be sent.
func TestRequest_NeverSendsToolChoiceSamplingOrPrefill(t *testing.T) {
	req := baseRequest()

	r := send(t, req)
	body := decode(t, r.Body)

	for _, key := range []string{"tool_choice", "temperature", "top_p", "top_k", "stop_sequences", "metadata", "service_tier"} {
		if has(body, key) {
			t.Errorf("the request carries %s = %v", key, body[key])
		}
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) != len(req.Messages) {
		t.Fatalf("%d messages sent, want the %d given", len(msgs), len(req.Messages))
	}
	if role := sub(msgs, len(msgs)-1, "role"); role == "assistant" {
		t.Error("the last message is an assistant message, which is a prefill")
	}
}

func TestRequest_EffortIsPassedThroughAndNothingElseIsAccepted(t *testing.T) {
	for _, effort := range anthropic.Efforts() {
		req := baseRequest()
		req.Effort = effort

		body := decode(t, send(t, req).Body)

		if got := sub(body, "output_config", "effort"); got != effort {
			t.Errorf("effort %q was sent as %v", effort, got)
		}
	}

	for _, effort := range []string{"", "mediun", "LOW", "extreme"} {
		srv := anthropictest.Start(t)
		c := newClient(t, srv)
		req := baseRequest()
		req.Effort = effort

		_, err := c.Turn(deadline(t), req, nil)

		var api *llm.APIError
		if !errors.As(err, &api) || api.Kind != llm.ErrInvalidRequest {
			t.Errorf("effort %q: err = %v, want an invalid-request error", effort, err)
		}
		if n := len(srv.Requests()); n != 0 {
			t.Errorf("effort %q: %d requests were sent for a request that cannot be valid", effort, n)
		}
	}
}

func TestRequest_ThinkingMismatchBehaviourIsConfigurable(t *testing.T) {
	r := send(t, baseRequest(), func(o *anthropic.Options) { o.MismatchBehavior = "error" })

	got := sub(decode(t, r.Body), "thinking", "block_binding", "prefix_mismatch_behavior")
	if got != "error" {
		t.Errorf("prefix_mismatch_behavior = %v, want error (the live eval runs with it, so any history edit fails loudly)", got)
	}
}

func TestNew_RejectsWhatCannotWork(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*anthropic.Options)
	}{
		{"no key", func(o *anthropic.Options) { o.APIKey = "" }},
		{"no model", func(o *anthropic.Options) { o.Model = "" }},
		{"an unknown mismatch behaviour", func(o *anthropic.Options) { o.MismatchBehavior = "ignore" }},
		{"a negative timeout", func(o *anthropic.Options) { o.Timeout = -1 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := anthropic.Options{APIKey: fakeKey, Model: "claude-test-1"}
			tc.mod(&o)

			if _, err := anthropic.New(o); err == nil {
				t.Error("New accepted it")
			}
		})
	}
}
