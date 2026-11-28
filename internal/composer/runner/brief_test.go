package runner_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// Row 1: a brief run, from the request to everything it leaves behind.
func TestCompose_BriefRunStreamsPersistsAndFreesTheLease(t *testing.T) {
	count := oddly(withUsage(tools(countCall("toolu_1")), 1000, 100, 0, 400))
	propose := oddly(withUsage(tools(proposeCall("toolu_2")), 60, 900, 1400, 0))
	e := newEnv(t, []llm.Step{llm.Reply(count), llm.Reply(propose)})
	c := e.draft(1)
	listener := campaigntest.Listen(t, e.Pool)
	// 22:00 UTC is already the next day in Istanbul, where the marketer is.
	start := time.Date(2026, 11, 26, 22, 0, 0, 0, time.UTC)
	e.Clock.Set(start)

	e.Gate.hold(1)
	s := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)
	e.Clock.Advance(8 * time.Second) // the run takes a while
	e.Gate.open()
	h := s.header
	for name, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-store", "X-Accel-Buffering": "no",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	frames := s.all(t)

	// The stream: run, the engine's events in order, then done.
	wantKeys := []string{
		"run",
		"step", "step", "audience", // count_audience
		"step", "step", // propose_campaign
		"validation", "proposal", "done",
	}
	if diff := cmp.Diff(wantKeys, withoutDrafts(keys(frames))); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if got := eventData(t, frames, "run")["run_id"]; got != runID(1).String() {
		t.Errorf("run event = %v, want run %s", got, runID(1))
	}
	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Errorf("done = %v, want proposed", got)
	}
	prop := eventData(t, frames, "proposal")
	if prop["version"] != float64(2) {
		t.Errorf("proposal version = %v, want 2: the saved draft's, so the UI can PATCH without a re-read", prop["version"])
	}
	if prop["name"] != "Sepet hatırlatma %30" || prop["sms_body"] == "" {
		t.Errorf("proposal event = %v", prop)
	}
	if first := frames[len(frames)-1]; first.event != "done" {
		t.Errorf("the last frame is %q, want done", first.event)
	}

	// The draft: the backend's rule, count and the copy, one version up.
	got := e.campaign(c.ID)
	if got.Version != 2 || got.Name != "Sepet hatırlatma %30" || got.SMSBody == "" || got.EmailSubject == "" || got.EmailBody == "" ||
		got.RuleDescription == "" || got.Status != "draft" {
		t.Errorf("the draft was not saved: %+v", got)
	}
	if got.Audience == nil || got.Audience.Total != 1284 || got.Audience.SMS != 1100 || got.Audience.Email != 1200 ||
		got.Audience.MaxFirstNameLen.SMS != 9 {
		t.Errorf("audience = %+v, want the fresh count", got.Audience)
	}
	if got.Audience == nil || got.Audience.Both == nil || *got.Audience.Both != 1050 {
		t.Errorf("audience = %+v, want the overlap the CRM counted (1050) saved with it", got.Audience)
	}
	if got.Audience == nil || got.Audience.NonGSMNames == nil || *got.Audience.NonGSMNames != (domain.ChannelInts{SMS: 120, Email: 340}) {
		t.Errorf("audience = %+v, want the names with letters outside GSM-7 the CRM counted saved with it", got.Audience)
	}
	if nonGSM, ok := prop["count"].(map[string]any)["non_gsm_names"].(map[string]any); !ok || nonGSM["sms"] != 120.0 || nonGSM["email"] != 340.0 {
		t.Errorf("the proposal event's count = %v, want non_gsm_names {sms: 120, email: 340}", prop["count"])
	}
	ruleJSON, _ := json.Marshal(got.Rule)
	if !jsonSubset(t, ruleJSON, `{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]}`) {
		t.Errorf("the saved rule is not the normalised one: %s", ruleJSON)
	}
	if !jsonSubset(t, ruleJSON, mustJSON(t, prop["rule"])) || !jsonSubset(t, []byte(mustJSON(t, prop["rule"])), string(ruleJSON)) {
		t.Errorf("the saved rule differs from the proposal event's:\n%s\n%s", ruleJSON, mustJSON(t, prop["rule"]))
	}

	// The conversation: the assistant's raw content comes back byte for byte,
	// thinking block, signature and odd whitespace included.
	conv, ok, err := e.Store.LoadConversation(t.Context(), c.ID)
	if err != nil || !ok {
		t.Fatalf("LoadConversation = %v, %v", ok, err)
	}
	if conv.Fingerprint != e.Engine.Fingerprint() {
		t.Errorf("fingerprint = %q, want the engine's", conv.Fingerprint)
	}
	var roles []llm.Role
	for _, m := range conv.Messages {
		roles = append(roles, m.Role)
	}
	if diff := cmp.Diff([]llm.Role{"user", "system", "assistant", "user", "assistant"}, roles); diff != "" {
		t.Fatalf("stored roles (-want +got):\n%s", diff)
	}
	if !bytes.Equal(conv.Messages[2].Raw, count.Raw) || !bytes.Equal(conv.Messages[4].Raw, propose.Raw) {
		t.Errorf("the stored assistant turns are not byte-identical to the model's:\n%s\n%s", conv.Messages[2].Raw, conv.Messages[4].Raw)
	}
	if conv.Messages[0].Blocks[0].Text != "The marketer's brief:\n"+exampleBrief {
		t.Errorf("the brief message = %q", conv.Messages[0].Blocks[0].Text)
	}
	if conv.LastDay.Format(time.DateOnly) != "2026-11-27" {
		t.Errorf("last day = %s, want the marketer's date in Europe/Istanbul (the 27th), not the UTC one", conv.LastDay)
	}
	if !strings.Contains(conv.Messages[1].Blocks[0].Text, "Today is 2026-11-27.") ||
		!strings.Contains(conv.Messages[1].Blocks[0].Text, "The CRM holds 5,000 customers.") {
		t.Errorf("the context message = %q, want the marketer's date and the CRM's size", conv.Messages[1].Blocks[0].Text)
	}
	if conv.LastProposal == nil || conv.LastProposal.Name != "Sepet hatırlatma %30" || conv.LastProposal.SMSBody != got.SMSBody {
		t.Errorf("last proposal = %+v", conv.LastProposal)
	}
	// The snapshot is the whole proposal, so the review screen can give it back:
	// the backend's rule and its description, as the proposal event carried them.
	if conv.LastProposal == nil || !cmp.Equal(conv.LastProposal.Rule, got.Rule) || conv.LastProposal.RuleDescription != got.RuleDescription || got.RuleDescription == "" {
		t.Errorf("last proposal = %+v, want the saved rule %+v and its description %q", conv.LastProposal, got.Rule, got.RuleDescription)
	}
	// And the language of the copy, so Reset to Claude's draft restores it too.
	if got.Language == "" || conv.LastProposal.Language != got.Language {
		t.Errorf("last proposal language = %q, want the saved campaign's %q", conv.LastProposal.Language, got.Language)
	}

	// The run record is the cost record.
	runs := e.runs(c.ID)
	if len(runs) != 1 {
		t.Fatalf("%d run records, want 1", len(runs))
	}
	r := runs[0]
	if r.ID != runID(1) || r.Kind != "brief" || r.End != "proposed" || r.Failure != nil || r.Turns != 2 || r.Repairs != 0 ||
		r.In != 1060 || r.Out != 1000 || r.CacheRead != 1400 || r.CacheWrite != 400 || r.UserName != displayName ||
		!r.Started.Equal(start) || !r.Finished.Equal(start.Add(8*time.Second)) {
		t.Errorf("run record = %+v", r)
	}

	if l := e.lease(c.ID); l.RunID != nil || l.Until != nil || l.Runs != 1 {
		t.Errorf("lease = %+v, want it cleared after 1 run", l)
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
	e.checkInvariants()
	if got := e.metric("composer_runner_active", nil); got != 0 {
		t.Errorf("composer_runner_active = %v after the run, want 0", got)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// jsonSubset reports whether every key of want (recursively, arrays by
// position) is in got with the same value.
func jsonSubset(t *testing.T, got []byte, want string) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	return subset(g, w)
}

func subset(got, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range w {
			if !subset(g[k], v) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) < len(w) {
			return false
		}
		for i := range w {
			if !subset(g[i], w[i]) {
				return false
			}
		}
		return true
	}
	return cmp.Equal(got, want)
}
