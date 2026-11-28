package demo_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/demo"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The rule the example brief must produce. The event conditions carry
// min_count 1 because the strict tool schema requires every property, which
// is what Claude's own calls look like.
func exampleRule() segment.Rule {
	return segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: ptr(30), MinCount: ptr(1)},
		{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: ptr(30), MinCount: ptr(1)},
	}}
}

// Row 1: the example brief, with simulated tool results fed back.
func TestCaseBriefPlaysCountSampleProposeInTurkish(t *testing.T) {
	c := newConvo(t, newDemo(&sleeper{}), exampleBrief)

	count := wantCall(t, c.next(), "count_audience")
	if diff := cmp.Diff(exampleRule(), ruleOf(t, count.Input)); diff != "" {
		t.Errorf("count_audience rule mismatch (-want +got):\n%s", diff)
	}
	c.reply(result(count.ToolUseID, countJSON(1284, 1100, 1200), false))

	sample := wantCall(t, c.next(), "sample_audience")
	if diff := cmp.Diff(exampleRule(), ruleOf(t, sample.Input)); diff != "" {
		t.Errorf("sample_audience rule mismatch (-want +got):\n%s", diff)
	}
	var sampleIn struct {
		Limit int `json:"limit"`
	}
	if err := json.Unmarshal(sample.Input, &sampleIn); err != nil || sampleIn.Limit != 3 {
		t.Errorf("sample limit = %d (err %v), want 3", sampleIn.Limit, err)
	}
	if count.ToolUseID == sample.ToolUseID {
		t.Errorf("tool_use IDs must be unique, both are %q", count.ToolUseID)
	}
	c.reply(result(sample.ToolUseID, sampleJSON, false))

	turn := c.next()
	propose := wantCall(t, turn, "propose_campaign")
	in := proposalOf(t, propose.Input)

	if diff := cmp.Diff(exampleRule(), in.Rule); diff != "" {
		t.Errorf("proposed rule mismatch (-want +got):\n%s", diff)
	}
	if in.Language != "tr" {
		t.Errorf("language = %q, want tr", in.Language)
	}
	if diff := cmp.Diff([]string{"sms", "email"}, in.Channels); diff != "" {
		t.Errorf("channels mismatch (-want +got):\n%s", diff)
	}
	for name, s := range map[string]string{"name": in.Name, "sms_body": in.SMSBody, "email_body": in.EmailBody} {
		if !strings.Contains(s, "%30") {
			t.Errorf("%s = %q, want it to state the %%30 discount", name, s)
		}
	}
	if !strings.Contains(in.EmailSubject, "{{first_name}}") || !strings.Contains(in.SMSBody, "{{first_name}}") {
		t.Errorf("copy must personalise with {{first_name}}: sms %q, subject %q", in.SMSBody, in.EmailSubject)
	}
	for _, s := range []string{in.SMSBody, in.EmailSubject, in.EmailBody, in.Name, in.AudienceSummary} {
		if strings.ContainsAny(s, "‑—–") {
			t.Errorf("%q has a typographic dash: keep the SMS plain", s)
		}
	}
	if !strings.Contains(in.AudienceSummary, "İstanbul") || !strings.Contains(in.AudienceSummary, "30") {
		t.Errorf("audience_summary = %q, want the city and the window stated", in.AudienceSummary)
	}
	if n := utf8.RuneCountInString(in.AudienceSummary); n > 400 {
		t.Errorf("audience_summary is %d characters, limit 400", n)
	}
	if n := utf8.RuneCountInString(in.Name); n == 0 || n > 80 {
		t.Errorf("name is %d characters, want 1..80", n)
	}
	c.invariants()
}

// Row 2: an English brief with a window, a city and one channel.
func TestEnglishBriefGivesTheEnglishSMSOnlyRule(t *testing.T) {
	c := newConvo(t, newDemo(&sleeper{}), englishBrief)

	count := wantCall(t, c.next(), "count_audience")
	want := segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"Ankara"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: ptr(14), MinCount: ptr(1)},
		{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: ptr(14), MinCount: ptr(1)},
	}}
	if diff := cmp.Diff(want, ruleOf(t, count.Input)); diff != "" {
		t.Errorf("count_audience rule mismatch (-want +got):\n%s", diff)
	}
	c.reply(result(count.ToolUseID, countJSON(300, 250, 280), false))
	sample := wantCall(t, c.next(), "sample_audience")
	c.reply(result(sample.ToolUseID, sampleJSON, false))

	in := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input)
	if diff := cmp.Diff(want, in.Rule); diff != "" {
		t.Errorf("proposed rule mismatch (-want +got):\n%s", diff)
	}
	if in.Language != "en" {
		t.Errorf("language = %q, want en", in.Language)
	}
	if diff := cmp.Diff([]string{"sms"}, in.Channels); diff != "" {
		t.Errorf("channels mismatch (-want +got):\n%s", diff)
	}
	if in.EmailSubject != "" || in.EmailBody != "" {
		t.Errorf("email fields must be empty for an SMS-only campaign, got subject %q body %q", in.EmailSubject, in.EmailBody)
	}
	if in.SMSBody == "" || !strings.Contains(in.SMSBody, "{{first_name}}") {
		t.Errorf("sms_body = %q, want English copy with {{first_name}}", in.SMSBody)
	}
	if strings.ContainsAny(in.SMSBody, "çğıöşüÇĞİÖŞÜ%") {
		t.Errorf("sms_body = %q: English copy with no discount must not have Turkish letters or a percent sign", in.SMSBody)
	}
	if !strings.Contains(in.AudienceSummary, "Ankara") || !strings.Contains(in.AudienceSummary, "14") {
		t.Errorf("audience_summary = %q, want the city and window stated", in.AudienceSummary)
	}
	c.invariants()
}

// Row 3: the repair path.
func TestRepairProposesTheShorterVariantThenGivesUp(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	firstIn := proposalOf(t, call(t, first).Input)

	c.reply(result(call(t, first).ToolUseID, issueJSON, true))
	second := wantCall(t, c.next(), "propose_campaign")
	shorter := proposalOf(t, second.Input)

	if got, was := utf8.RuneCountInString(shorter.SMSBody), utf8.RuneCountInString(firstIn.SMSBody); got >= was {
		t.Errorf("the repaired SMS has %d characters, want fewer than the first one's %d", got, was)
	}
	if got, was := utf8.RuneCountInString(shorter.EmailBody), utf8.RuneCountInString(firstIn.EmailBody); got >= was {
		t.Errorf("the repaired email body has %d characters, want fewer than the first one's %d", got, was)
	}
	if diff := cmp.Diff(firstIn.Rule, shorter.Rule); diff != "" {
		t.Errorf("a copy repair must not change the rule (-first +repaired):\n%s", diff)
	}
	if second.ToolUseID == call(t, first).ToolUseID {
		t.Errorf("a repeated propose_campaign needs a fresh tool_use ID, got %q twice", second.ToolUseID)
	}

	// The same issue again: the demo gives up with text, so the engine's
	// nudge and failure path shows.
	c.reply(result(second.ToolUseID, issueJSON, true))
	giveUp := c.next()
	if giveUp.StopReason != llm.StopEndTurn || len(giveUp.Blocks) != 1 || giveUp.Blocks[0].Type != llm.BlockText || strings.TrimSpace(giveUp.Blocks[0].Text) == "" {
		t.Fatalf("want an end_turn with one text block, got stop %q, blocks %+v", giveUp.StopReason, giveUp.Blocks)
	}

	// The engine's nudge changes nothing: still stuck, still text.
	c.reply(text("The marketer sees none of your text. Call propose_campaign now with the proposal, or ask_marketer with one question if you cannot propose."))
	if again := c.next(); again.StopReason != llm.StopEndTurn {
		t.Errorf("after the nudge: stop reason %q, want end_turn", again.StopReason)
	}
	c.invariants()
}

func TestRepairWithDifferentIssuesKeepsRepairing(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	c.reply(result(call(t, first).ToolUseID, issueJSON, true))
	second := wantCall(t, c.next(), "propose_campaign")

	c.reply(result(second.ToolUseID, `{"issues":[{"field":"email_subject","code":"too_long_worst_case","message":"too long"}]}`, true))
	wantCall(t, c.next(), "propose_campaign")
	c.invariants()
}

// An empty audience: the demo proposes anyway, then widens the rule by the
// narrowest condition once the engine's validation says so.
func TestEmptyAudienceDropsTheNarrowestConditionAndProposesAgain(t *testing.T) {
	c := newConvo(t, newDemo(&sleeper{}), exampleBrief)
	count := wantCall(t, c.next(), "count_audience")
	c.reply(result(count.ToolUseID, countJSON(0, 0, 0), false))

	// No sample of nobody: straight to the proposal, with the full rule.
	first := wantCall(t, c.next(), "propose_campaign")
	if diff := cmp.Diff(exampleRule(), proposalOf(t, first.Input).Rule); diff != "" {
		t.Errorf("first proposal rule mismatch (-want +got):\n%s", diff)
	}

	empty := `{"issues":[{"field":"rule","code":"audience_empty","message":"the audience is empty on the selected channels; widen the rule"}]}`
	c.reply(result(first.ToolUseID, empty, true))
	second := wantCall(t, c.next(), "propose_campaign")
	in := proposalOf(t, second.Input)
	if diff := cmp.Diff(exampleRule().Conditions[1:], in.Rule.Conditions); diff != "" {
		t.Errorf("the city condition should be dropped (-want +got):\n%s", diff)
	}
	if !strings.Contains(in.AudienceSummary, "İstanbul") {
		t.Errorf("audience_summary = %q, want the widening stated, naming what was dropped", in.AudienceSummary)
	}

	// Still empty: the next condition goes, and the last one never does.
	c.reply(result(second.ToolUseID, empty, true))
	third := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input)
	if len(third.Rule.Conditions) != 1 {
		t.Errorf("conditions after the second widening = %d, want 1", len(third.Rule.Conditions))
	}
	c.reply(result(call(t, c.turns[len(c.turns)-1]).ToolUseID, empty, true))
	if last := c.next(); last.StopReason != llm.StopEndTurn {
		t.Errorf("with one condition left and still empty: stop %q, want end_turn", last.StopReason)
	}
	c.invariants()
}

// An empty audience on the selected channels only: the brief asked for SMS
// and nobody consented to it.
func TestNoReachOnTheSelectedChannelCountsAsEmpty(t *testing.T) {
	c := newConvo(t, newDemo(&sleeper{}), englishBrief)
	count := wantCall(t, c.next(), "count_audience")
	c.reply(result(count.ToolUseID, countJSON(40, 0, 35), false))
	wantCall(t, c.next(), "propose_campaign")
}

// Row 4: refine messages.
func TestRefineSwitchesTheCopyVariant(t *testing.T) {
	d := newDemo(&sleeper{})
	c, first := proposeAfterBrief(t, d, exampleBrief)
	firstIn := proposalOf(t, call(t, first).Input)
	owed := func(id string) llm.Block { return result(id, "saved as draft v1, 1,284 people", false) }

	// The shorter variant a repair picks and the one "kısa" picks are the same.
	rc, rfirst := proposeAfterBrief(t, d, exampleBrief)
	rc.reply(result(call(t, rfirst).ToolUseID, issueJSON, true))
	repaired := proposalOf(t, wantCall(t, rc.next(), "propose_campaign").Input)

	c.say("daha kısa olsun", owed(call(t, first).ToolUseID))
	shortTurn := wantCall(t, c.next(), "propose_campaign")
	short := proposalOf(t, shortTurn.Input)
	if short.SMSBody != repaired.SMSBody || short.EmailSubject != repaired.EmailSubject || short.EmailBody != repaired.EmailBody {
		t.Errorf("\"daha kısa olsun\" should give the shorter variant:\n got sms %q\nwant sms %q", short.SMSBody, repaired.SMSBody)
	}
	if diff := cmp.Diff(firstIn.Rule, short.Rule); diff != "" {
		t.Errorf("a copy refine must keep the rule (-want +got):\n%s", diff)
	}
	if utf8.RuneCountInString(short.SMSBody) >= utf8.RuneCountInString(firstIn.SMSBody) {
		t.Errorf("shorter SMS %q is not shorter than %q", short.SMSBody, firstIn.SMSBody)
	}

	c.say("more friendly", owed(shortTurn.ToolUseID))
	friendlyTurn := wantCall(t, c.next(), "propose_campaign")
	friendly := proposalOf(t, friendlyTurn.Input)
	if friendly.SMSBody == short.SMSBody || friendly.SMSBody == firstIn.SMSBody {
		t.Errorf("\"more friendly\" should give a third variant, got the sms %q again", friendly.SMSBody)
	}
	if !strings.Contains(friendly.SMSBody, "%30") {
		t.Errorf("the friendly variant lost the discount: %q", friendly.SMSBody)
	}
	if utf8.RuneCountInString(friendly.EmailBody) <= utf8.RuneCountInString(firstIn.EmailBody) {
		t.Errorf("the friendly email body should be warmer, so longer, than the standard one")
	}

	c.say("daha samimi yap", owed(friendlyTurn.ToolUseID))
	if again := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input); again.SMSBody != friendly.SMSBody {
		t.Errorf("\"daha samimi yap\" gives %q, want the friendly variant %q", again.SMSBody, friendly.SMSBody)
	}
	c.invariants()
}

func TestRefineWithSomethingElseKeepsTheCopyAndSaysSo(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	firstIn := proposalOf(t, call(t, first).Input)

	c.say("Bir de hafta sonuna kadar geçerli olduğunu yaz", result(call(t, first).ToolUseID, "saved as draft v1, 1,284 people", false))
	in := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input)

	if in.SMSBody != firstIn.SMSBody || in.EmailBody != firstIn.EmailBody {
		t.Errorf("an unsupported request must leave the copy alone, got sms %q", in.SMSBody)
	}
	if !strings.Contains(in.AudienceSummary, "hafta sonuna") {
		t.Errorf("audience_summary = %q, want the marketer's request noted", in.AudienceSummary)
	}
	if n := utf8.RuneCountInString(in.AudienceSummary); n > 400 {
		t.Errorf("audience_summary is %d characters, limit 400", n)
	}
	c.invariants()
}

func TestRefineAfterAnEnglishBriefAnswersInEnglish(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), englishBrief)
	firstIn := proposalOf(t, call(t, first).Input)
	c.say("make it more friendly", result(call(t, first).ToolUseID, "saved as draft v1, 250 people", false))
	in := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input)
	if in.SMSBody == firstIn.SMSBody || in.Language != "en" || len(in.Channels) != 1 || in.Channels[0] != "sms" {
		t.Errorf("friendly refine of the English brief: %+v", in)
	}
	c.invariants()
}

// The demo never asks: it must always reach a proposal.
func TestNeverCallsAskMarketer(t *testing.T) {
	for _, brief := range []string{"", "?", "hello", "Bir şey", "💥", exampleBrief, englishBrief} {
		c := newConvo(t, newDemo(&sleeper{}), brief)
		proposed := false
		for range 6 {
			b := call(t, c.next())
			if b.ToolName == "ask_marketer" || b.ToolName == "find_customer" {
				t.Fatalf("brief %q: the demo called %s", brief, b.ToolName)
			}
			if proposed = b.ToolName == "propose_campaign"; proposed {
				break
			}
			c.reply(result(b.ToolUseID, countJSON(10, 10, 10), false))
		}
		if !proposed {
			t.Errorf("brief %q: no proposal within 6 turns", brief)
		}
	}
}

func TestAConversationWithoutMarketerTextIsAnInvalidRequest(t *testing.T) {
	d := newDemo(&sleeper{})
	_, err := d.Turn(context.Background(), llm.TurnRequest{}, nil)
	var apiErr *llm.APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != llm.ErrInvalidRequest {
		t.Errorf("error = %v, want an *llm.APIError of kind invalid_request", err)
	}
}

// Row 5: determinism.
func TestTheSameRequestGivesTheSameTurnAndDeltas(t *testing.T) {
	requests := func() []*convo {
		var out []*convo
		for _, brief := range []string{exampleBrief, englishBrief} {
			c := newConvo(t, newDemo(&sleeper{}), brief)
			out = append(out, c)
		}
		return out
	}
	type observed struct {
		turn   llm.Turn
		deltas []llm.Delta
	}
	play := func(c *convo, d llm.LLM) []observed {
		var out []observed
		count := wantCall(t, c.next(), "count_audience")
		out = append(out, observed{c.turns[0], c.deltas[0]})
		c.reply(result(count.ToolUseID, countJSON(5, 5, 5), false))
		sample := wantCall(t, c.next(), "sample_audience")
		out = append(out, observed{c.turns[1], c.deltas[1]})
		c.reply(result(sample.ToolUseID, sampleJSON, false))
		c.next()
		out = append(out, observed{c.turns[2], c.deltas[2]})
		// The very same last request again, to the very same instance.
		req := c.reqs[2]
		var again []llm.Delta
		turn, err := d.Turn(context.Background(), req, func(x llm.Delta) { again = append(again, x) })
		if err != nil {
			t.Fatal(err)
		}
		return append(out, observed{turn, again})
	}

	a, b := requests(), requests()
	for i := range a {
		first := play(a[i], a[i].d)
		second := play(b[i], b[i].d)
		if diff := cmp.Diff(first, second, cmp.AllowUnexported(observed{})); diff != "" {
			t.Errorf("brief %d: two fresh demos differ (-first +second):\n%s", i, diff)
		}
		if diff := cmp.Diff(first[2], first[3], cmp.AllowUnexported(observed{})); diff != "" {
			t.Errorf("brief %d: the same instance answered the same request differently (-first +again):\n%s", i, diff)
		}
	}
}

func TestSeedChangesToolUseIDsOnly(t *testing.T) {
	a := demo.New(demo.Options{Sleep: (&sleeper{}).Sleep, Seed: 1})
	b := demo.New(demo.Options{Sleep: (&sleeper{}).Sleep, Seed: 2})
	ta, tb := newConvo(t, a, exampleBrief).next(), newConvo(t, b, exampleBrief).next()
	ia, ib := call(t, ta), call(t, tb)
	if ia.ToolUseID == ib.ToolUseID {
		t.Errorf("different seeds gave the same tool_use ID %q", ia.ToolUseID)
	}
	if string(ia.Input) != string(ib.Input) {
		t.Errorf("seed must not change the content: %s vs %s", ia.Input, ib.Input)
	}
}

// Row 6: streaming.
func TestToolInputStreamsInChunksThatConcatenateToTheInput(t *testing.T) {
	s := &sleeper{}
	c, turn := proposeAfterBrief(t, newDemo(s), exampleBrief)
	deltas := c.deltas[2]
	b := call(t, turn)

	if len(deltas) < 3 {
		t.Fatalf("only %d deltas", len(deltas))
	}
	start := deltas[0]
	if start.Kind != llm.DeltaToolStart || start.ToolUseID != b.ToolUseID || start.ToolName != "propose_campaign" {
		t.Errorf("first delta = %+v, want the tool start of %s", start, b.ToolUseID)
	}
	var got strings.Builder
	for i, d := range deltas[1:] {
		if d.Kind != llm.DeltaToolInput || d.ToolUseID != b.ToolUseID || d.Index != start.Index {
			t.Fatalf("delta %d = %+v, want tool input of block %d", i+1, d, start.Index)
		}
		if !utf8.ValidString(d.PartialJSON) {
			t.Errorf("delta %d splits a character: %q", i+1, d.PartialJSON)
		}
		if n := len(d.PartialJSON); n > 16 || (i < len(deltas)-2 && n < 12) {
			t.Errorf("delta %d is %d bytes, want about 12", i+1, n)
		}
		got.WriteString(d.PartialJSON)
	}
	if got.String() != string(b.Input) {
		t.Errorf("deltas concatenate to\n%s\nwant\n%s", got.String(), b.Input)
	}
	if !json.Valid(b.Input) {
		t.Errorf("input is not valid JSON: %s", b.Input)
	}
	// The audience must stream before the copy, so the UI shows it first.
	if n, sms := strings.Index(got.String(), `"rule"`), strings.Index(got.String(), `"sms_body"`); n < 0 || sms < n {
		t.Errorf("rule at %d, sms_body at %d: the audience must come before the copy", n, sms)
	}
}

func TestSleepsBetweenChunksWithTheChunkDelay(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delay time.Duration
		want  time.Duration
	}{
		{"default", 0, 25 * time.Millisecond},
		{"custom", 40 * time.Millisecond, 40 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &sleeper{}
			d := demo.New(demo.Options{Sleep: s.Sleep, ChunkDelay: tc.delay})
			c := newConvo(t, d, exampleBrief)
			c.next()
			chunks := len(c.deltas[0]) - 1 // the first delta announces the tool
			if len(s.calls) != chunks-1 {
				t.Errorf("Sleep called %d times for %d chunks, want once between each pair (%d)", len(s.calls), chunks, chunks-1)
			}
			for _, got := range s.calls {
				if got != tc.want {
					t.Errorf("slept %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestNoDeltaHandlerMeansNoSleeping(t *testing.T) {
	s := &sleeper{}
	req := newConvo(t, newDemo(s), exampleBrief)
	turn, err := req.d.Turn(context.Background(), llm.TurnRequest{Messages: req.msgs}, nil)
	if err != nil || turn.StopReason != llm.StopToolUse {
		t.Fatalf("Turn = %+v, %v; want a tool call", turn, err)
	}
	if len(s.calls) != 0 {
		t.Errorf("Sleep called %d times with no one watching the stream", len(s.calls))
	}
}

func TestDefaultSleepIsReal(t *testing.T) {
	d := demo.New(demo.Options{ChunkDelay: 1})
	c := newConvo(t, d, exampleBrief)
	if turn := c.next(); turn.StopReason != llm.StopToolUse {
		t.Errorf("stop = %q", turn.StopReason)
	}
	if len(c.deltas[0]) < 3 {
		t.Errorf("no streaming with the default sleeper")
	}
}

func TestACancelledContextStopsTheTurn(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	c := newConvo(t, newDemo(&sleeper{}), exampleBrief)
	var deltas []llm.Delta
	_, err := c.d.Turn(cancelled, llm.TurnRequest{Messages: c.msgs}, func(d llm.Delta) { deltas = append(deltas, d) })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if len(deltas) != 0 {
		t.Errorf("%d deltas after the context was cancelled", len(deltas))
	}
}

func TestACancelledContextStopsTheTurnEvenWithNobodyWatching(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	c := newConvo(t, newDemo(&sleeper{}), exampleBrief)
	if _, err := c.d.Turn(cancelled, llm.TurnRequest{Messages: c.msgs}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestCancellingMidStreamStopsPromptly(t *testing.T) {
	// Cancel from the delta handler: the next check must notice, with a
	// Sleep that does not look at the context at all.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := demo.New(demo.Options{Sleep: func(context.Context, time.Duration) error { return nil }})
	c := newConvo(t, d, exampleBrief)
	var deltas []llm.Delta
	_, err := d.Turn(ctx, llm.TurnRequest{Messages: c.msgs}, func(x llm.Delta) {
		deltas = append(deltas, x)
		if len(deltas) == 3 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if len(deltas) != 3 {
		t.Errorf("%d deltas, want the stream to stop right after the third", len(deltas))
	}
}

func TestASleepErrorEndsTheTurn(t *testing.T) {
	boom := errors.New("boom")
	d := demo.New(demo.Options{Sleep: func(context.Context, time.Duration) error { return boom }})
	c := newConvo(t, d, exampleBrief)
	_, err := d.Turn(context.Background(), llm.TurnRequest{Messages: c.msgs}, func(llm.Delta) {})
	if !errors.Is(err, boom) {
		t.Errorf("error = %v, want the sleeper's error", err)
	}
}

func TestTextTurnsStreamAsTextDeltas(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	c.reply(result(call(t, first).ToolUseID, issueJSON, true))
	second := wantCall(t, c.next(), "propose_campaign")
	c.reply(result(second.ToolUseID, issueJSON, true))
	giveUp := c.next()

	var got strings.Builder
	for _, d := range c.deltas[len(c.deltas)-1] {
		if d.Kind != llm.DeltaText {
			t.Fatalf("delta %+v, want text", d)
		}
		got.WriteString(d.Text)
	}
	if got.String() != giveUp.Blocks[0].Text || got.Len() == 0 {
		t.Errorf("text deltas = %q, want %q", got.String(), giveUp.Blocks[0].Text)
	}
}

func TestRawIsAContentBlockArrayWithoutThinking(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	c.reply(result(call(t, first).ToolUseID, issueJSON, true))
	second := wantCall(t, c.next(), "propose_campaign")
	c.reply(result(second.ToolUseID, issueJSON, true))
	c.next() // the give-up text turn

	for i, turn := range c.turns {
		var blocks []struct {
			Type  string          `json:"type"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
			Text  string          `json:"text"`
		}
		if err := json.Unmarshal(turn.Raw, &blocks); err != nil || len(blocks) != 1 {
			t.Fatalf("turn %d raw %s: want a one-block array (err %v)", i, turn.Raw, err)
		}
		b, want := blocks[0], turn.Blocks[0]
		if b.Type == "thinking" || b.Type != string(want.Type) {
			t.Errorf("turn %d raw block type %q, want %q", i, b.Type, want.Type)
		}
		if want.Type == llm.BlockToolUse && (b.ID != want.ToolUseID || b.Name != want.ToolName || string(b.Input) != string(want.Input)) {
			t.Errorf("turn %d raw %s disagrees with block %+v", i, turn.Raw, want)
		}
		if want.Type == llm.BlockText && b.Text != want.Text {
			t.Errorf("turn %d raw text %q, want %q", i, b.Text, want.Text)
		}
	}
	c.invariants()
}

func TestUsageIsPlausibleAndGrowsWithTheConversation(t *testing.T) {
	c, _ := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	prev := 0
	for i, turn := range c.turns {
		u := turn.Usage
		if u.InputTokens <= 0 || u.OutputTokens <= 0 {
			t.Errorf("turn %d usage = %+v, want positive input and output", i, u)
		}
		if u.InputTokens < prev {
			t.Errorf("turn %d input tokens %d fell below the previous turn's %d", i, u.InputTokens, prev)
		}
		prev = u.InputTokens
	}
	if last := c.turns[2]; last.Usage.OutputTokens <= c.turns[0].Usage.OutputTokens {
		t.Errorf("the proposal (%d tokens) should cost more output than a count call (%d)", last.Usage.OutputTokens, c.turns[0].Usage.OutputTokens)
	}
}

// Cities arrive in the context message, with or without a closing period.
func TestCityListParsesWithAndWithoutAClosingPeriod(t *testing.T) {
	for _, period := range []bool{false, true} {
		c := newConvoWithContext(t, newDemo(&sleeper{}), "Remind Şanlıurfa customers who added to cart", contextText(cities, period))
		rule := ruleOf(t, wantCall(t, c.next(), "count_audience").Input)
		if len(rule.Conditions) == 0 || !slices.Equal(rule.Conditions[0].Values, []string{"Şanlıurfa"}) {
			t.Errorf("period=%v: rule = %+v, want the city Şanlıurfa first", period, rule)
		}
	}
}

// A catalog value with no letters in it cannot be named in a brief; it must
// not stop the others from matching.
func TestACityWithoutLettersIsIgnored(t *testing.T) {
	c := newConvoWithContext(t, newDemo(&sleeper{}), "Ankara sepet", contextText([]string{"-", "Ankara"}, true))
	rule := ruleOf(t, wantCall(t, c.next(), "count_audience").Input)
	if len(rule.Conditions) == 0 || !slices.Equal(rule.Conditions[0].Values, []string{"Ankara"}) {
		t.Errorf("rule = %+v, want Ankara", rule)
	}
}
