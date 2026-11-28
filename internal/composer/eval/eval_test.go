package eval_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/eval"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// These tests prove the harness of the live eval with a scripted model, so
// that a bug in it is found by make test and not after the user's key has been
// spent: the CRM is the real API over a seeded database, the runner and the
// engine are the real ones, and the conversation is stored in and reloaded
// from Postgres.

const briefRuleJSON = `{"conditions":[` +
	`{"type":"attribute","field":"city","op":"in","values":["İstanbul"]},` +
	`{"type":"event","event":"cart_add","op":"occurred_within_days","days":30,"min_count":1},` +
	`{"type":"event","event":"purchase","op":"not_occurred_within_days","days":30,"min_count":1}]}`

func rule(t *testing.T, s string) segment.Rule {
	t.Helper()
	r, err := segment.DecodeRule([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func proposeCall(t *testing.T, id string, mod func(*proposal.Input)) llm.Call {
	t.Helper()
	in := proposal.Input{
		Name: "Sepet hatırlatma %30", Rule: rule(t, briefRuleJSON),
		AudienceSummary: "Son 30 günde sepete ürün ekleyip almayan İstanbul'daki müşteriler.",
		Channels:        []string{"sms", "email"}, Language: "tr",
		SMSBody:      "Selam {{first_name}}, sepetin seni bekliyor! %30 indirim, kaçırma.",
		EmailSubject: "{{first_name}}, sepetindeki ürünler seni bekliyor",
		EmailBody:    "Merhaba {{first_name}},\n\nSepetinde bıraktığın ürünlerde bugün %30 indirim var.",
	}
	if mod != nil {
		mod(&in)
	}
	// The seeded audience speaks both languages, so a proposal covers the
	// other one too, unless the test has set its own alternate.
	if in.AltLanguage == "" {
		in.AltLanguage, in.AltSMSBody = "en", "Hi {{first_name}}, your cart is waiting! 30% off."
		in.AltEmailSubject, in.AltEmailBody = "{{first_name}}, your cart is waiting", "Hello {{first_name}},\n\n30% off the items in your cart today."
		if in.Language == "en" {
			in.AltLanguage, in.AltSMSBody = "tr", "Selam {{first_name}}, sepetin seni bekliyor! %30 indirim."
			in.AltEmailSubject, in.AltEmailBody = "{{first_name}}, sepetin seni bekliyor", "Merhaba {{first_name}},\n\nSepetinde bugün %30 indirim var."
		}
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return llm.Call{ID: id, Name: "propose_campaign", Input: string(b)}
}

func countCall(id string) llm.Call {
	return llm.Call{ID: id, Name: "count_audience", Input: `{"rule":` + briefRuleJSON + `}`}
}

// cached gives a turn the usage of one that read the cache.
func cached(turn llm.Turn, read int) llm.Turn {
	return llm.WithUsage(turn, llm.Usage{InputTokens: 100, OutputTokens: 400, CacheReadTokens: read, CacheWriteTokens: 50})
}

func twoCases() []eval.Case {
	cases := eval.DefaultCases()
	// The example brief with its refine, and a brief whose answer will be wrong.
	return []eval.Case{cases[0], cases[4]}
}

func TestRun_ReportsWhatHeldAndWhatDidNot(t *testing.T) {
	script := llm.NewScript(
		// The example brief: count, propose; then the refine, a shorter SMS.
		llm.Reply(llm.WithUsage(llm.ToolUseTurn(countCall("toolu_1")), llm.Usage{InputTokens: 900, OutputTokens: 300, CacheWriteTokens: 5000})),
		llm.Reply(cached(llm.ToolUseTurn(proposeCall(t, "toolu_2", nil)), 5000)),
		llm.Reply(cached(llm.ToolUseTurn(proposeCall(t, "toolu_3", func(in *proposal.Input) { in.SMSBody = "Selam {{first_name}}, %30 indirim seni bekliyor." })), 5300)),
		// The English brief asks for Bursa and email only; the model answers with İstanbul and both.
		llm.Reply(cached(llm.ToolUseTurn(proposeCall(t, "toolu_4", nil)), 5000)),
	)

	rep := eval.Run(t, eval.Options{LLM: script, Model: "claude-test-1", Effort: "medium", Cases: twoCases(), Customers: 300})

	if len(rep.Cases) != 2 {
		t.Fatalf("%d cases reported, want 2", len(rep.Cases))
	}
	first, second := rep.Cases[0], rep.Cases[1]
	if !first.Passed() {
		t.Errorf("the example brief did not pass: %+v\n%s", first.Checks, rep.Table())
	}
	if first.Ended != composer.EndProposed || len(first.RefineChecks) == 0 {
		t.Errorf("the example brief ended %q with %d refine checks, want a refine that was checked", first.Ended, len(first.RefineChecks))
	}
	if first.Turns != 3 || first.Usage.CacheReadTokens != 10300 || first.Usage.InputTokens != 1100 || first.Usage.OutputTokens != 1100 {
		t.Errorf("the example brief's turns %d and usage %+v do not add up the scripted turns", first.Turns, first.Usage)
	}
	if second.Passed() {
		t.Error("the Bursa brief passed with an İstanbul proposal")
	}
	var failed []string
	for _, c := range second.Checks {
		if !c.OK {
			failed = append(failed, c.Name)
		}
	}
	for _, want := range []string{"city", "channels", "purchase occurred_within_days"} {
		if !contains(failed, want) {
			t.Errorf("the wrong proposal did not fail %q; failed: %v", want, failed)
		}
	}
	if rep.Passed() != 1 {
		t.Errorf("Passed = %d, want 1 of 2", rep.Passed())
	}
	if !rep.HygieneOK() {
		t.Errorf("the hygiene checks failed with a well-behaved model:\n%s", rep.Table())
	}
	table := rep.Table()
	t.Logf("the report, as the live eval prints it:\n%s", table)
	for _, want := range []string{"example brief (tr)", "PASS", "FAIL", "briefs passed 1 of 2", "estimated cost $", "x city"} {
		if !strings.Contains(table, want) {
			t.Errorf("the table lacks %q:\n%s", want, table)
		}
	}
}

// D-024: the seeded audience of the example brief speaks both languages, so a
// proposal without the English copy is sent back, and the repaired one is
// checked for the alternate.
func TestRun_AMixedAudienceNeedsTheOtherLanguage(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(cached(llm.ToolUseTurn(countCall("toolu_1")), 0)),
		llm.Reply(cached(llm.ToolUseTurn(llm.Call{ID: "toolu_2", Name: "propose_campaign", Input: withoutAlt(t)}), 5000)),
		llm.Reply(cached(llm.ToolUseTurn(proposeCall(t, "toolu_3", nil)), 5300)),
	)
	one := []eval.Case{eval.DefaultCases()[0]}
	one[0].Refine = ""

	rep := eval.Run(t, eval.Options{LLM: script, Model: "claude-test-1", Effort: "medium", Cases: one, Customers: 300})

	c := rep.Cases[0]
	if !c.Passed() || c.Repairs != 1 {
		t.Fatalf("passed = %t, repairs = %d; want a pass after one repair:\n%s", c.Passed(), c.Repairs, rep.Table())
	}
	found := false
	for _, ch := range c.Checks {
		if ch.Name == "alternate copy for the other language" {
			found = ch.OK
		}
	}
	if !found {
		t.Errorf("no passing alternate-copy check among %+v: the seeded audience was not mixed, or the check is missing", c.Checks)
	}
}

// withoutAlt is the example brief's proposal with the alternate left empty.
func withoutAlt(t *testing.T) string {
	t.Helper()
	in := proposal.Input{
		Name: "Sepet hatırlatma %30", Rule: rule(t, briefRuleJSON),
		AudienceSummary: "Son 30 günde sepete ürün ekleyip almayan İstanbul'daki müşteriler.",
		Channels:        []string{"sms", "email"}, Language: "tr",
		SMSBody:      "Selam {{first_name}}, sepetin seni bekliyor! %30 indirim, kaçırma.",
		EmailSubject: "{{first_name}}, sepetindeki ürünler seni bekliyor",
		EmailBody:    "Merhaba {{first_name}},\n\nSepetinde bıraktığın ürünlerde bugün %30 indirim var.",
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// D-024, amended: the copy languages follow the audience, not the brief. An
// English brief for the mixed İstanbul audience gets Turkish copy with an
// English alternate; the English main copy is sent back, and the eval expects
// the repaired Turkish one.
func TestRun_TheMainLanguageFollowsTheAudienceNotTheBrief(t *testing.T) {
	english := func(in *proposal.Input) {
		in.Language = "en"
		in.SMSBody = "Hi {{first_name}}, your cart is waiting! 15% off."
		in.EmailSubject = "{{first_name}}, your cart is waiting"
		in.EmailBody = "Hello {{first_name}},\n\n15% off the items in your cart today."
		in.AltLanguage = "tr"
		in.AltSMSBody = "Selam {{first_name}}, sepetin seni bekliyor! %15 indirim."
		in.AltEmailSubject = "{{first_name}}, sepetin seni bekliyor"
		in.AltEmailBody = "Merhaba {{first_name}},\n\nSepetinde bugün %15 indirim var."
	}
	script := llm.NewScript(
		llm.Reply(cached(llm.ToolUseTurn(countCall("toolu_1")), 0)),
		llm.Reply(cached(llm.ToolUseTurn(proposeCall(t, "toolu_2", english)), 5000)),
		llm.Reply(cached(llm.ToolUseTurn(proposeCall(t, "toolu_3", nil)), 5300)),
	)
	one := []eval.Case{eval.DefaultCases()[3]}

	rep := eval.Run(t, eval.Options{LLM: script, Model: "claude-test-1", Effort: "medium", Cases: one, Customers: 300})

	c := rep.Cases[0]
	if !c.Passed() || c.Repairs != 1 {
		t.Fatalf("passed = %t, repairs = %d; want a pass after one repair:\n%s", c.Passed(), c.Repairs, rep.Table())
	}
	for _, ch := range c.Checks {
		if ch.Name == "language" && !strings.Contains(ch.Detail, "tr") {
			t.Errorf("the language check = %+v, want it to expect the audience's Turkish", ch)
		}
	}
}

// What no model can excuse is reported apart: dropped thinking, a cold cache
// on a later turn.
func TestRun_HygieneFlagsDroppedThinkingAndAColdCache(t *testing.T) {
	dropped := llm.ToolUseTurn(countCall("toolu_1"))
	dropped.InputTransformations = []llm.Transformation{{Type: "thinking_dropped", Reason: "prefix_binding_mismatch", Path: "messages.2.content.0"}}
	script := llm.NewScript(
		llm.Reply(llm.WithUsage(dropped, llm.Usage{InputTokens: 900, CacheWriteTokens: 5000})),
		// The second turn reads nothing from the cache.
		llm.Reply(llm.WithUsage(llm.ToolUseTurn(proposeCall(t, "toolu_2", nil)), llm.Usage{InputTokens: 5900, OutputTokens: 400})),
	)
	one := []eval.Case{eval.DefaultCases()[0]}
	one[0].Refine = ""

	rep := eval.Run(t, eval.Options{LLM: script, Model: "claude-test-1", Effort: "medium", Cases: one, Customers: 300})

	if rep.HygieneOK() {
		t.Fatalf("the hygiene checks passed for a run with dropped thinking and a cold cache:\n%s", rep.Table())
	}
	var failed []string
	for _, h := range rep.Hygiene {
		if !h.OK {
			failed = append(failed, h.Name)
		}
	}
	for _, want := range []string{"input_transformations", "cache reads"} {
		found := false
		for _, f := range failed {
			found = found || strings.Contains(f, want)
		}
		if !found {
			t.Errorf("no failed hygiene check mentions %q: %v", want, failed)
		}
	}
	if !rep.Cases[0].Passed() {
		t.Errorf("the model's answer was right and must still pass: %+v", rep.Cases[0].Checks)
	}
}

// A rule that asks for the wrong window of days is a wrong answer even though
// it is a valid rule: the validator cannot know what the brief meant.
func TestRun_AWrongWindowOfDaysFailsTheBrief(t *testing.T) {
	week := strings.ReplaceAll(briefRuleJSON, `"days":30`, `"days":7`)
	script := llm.NewScript(llm.Reply(cached(llm.ToolUseTurn(proposeCall(t, "toolu_1", func(in *proposal.Input) { in.Rule = rule(t, week) })), 0)))
	one := []eval.Case{eval.DefaultCases()[0]}
	one[0].Refine = ""

	rep := eval.Run(t, eval.Options{LLM: script, Model: "claude-test-1", Effort: "medium", Cases: one, Customers: 300})

	var failed []string
	for _, c := range rep.Cases[0].Checks {
		if !c.OK {
			failed = append(failed, c.Name+": "+c.Detail)
		}
	}
	if rep.Cases[0].Passed() || len(failed) != 2 || !strings.Contains(failed[0], "window of 30 days") {
		t.Errorf("a 7-day window passed a 30-day brief, or failed the wrong checks: %v", failed)
	}
}

func TestPrices_CostOfAUsage(t *testing.T) {
	p := eval.DefaultPrices()

	// 1M of each kind, at $4 in, $20 out, reads 0.05x, 1-hour writes 2x.
	got := p.Cost(llm.Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 1_000_000, CacheWriteTokens: 1_000_000})

	if want := 4.0 + 20.0 + 0.2 + 8.0; got < want-1e-9 || got > want+1e-9 {
		t.Errorf("Cost = %v, want %v", got, want)
	}
}

func TestDefaultCases_AreFiveBriefsThreeTurkishAndTwoEnglish(t *testing.T) {
	cases := eval.DefaultCases()

	tr, en := 0, 0
	for _, c := range cases {
		switch c.Want.Language {
		case "tr":
			tr++
		case "en":
			en++
		}
		if c.Brief == "" || c.Want.City == "" || len(c.Want.Events) == 0 || len(c.Want.Channels) == 0 {
			t.Errorf("case %q is missing a part of its expectation: %+v", c.Name, c.Want)
		}
	}
	if len(cases) != 5 || tr != 3 || en != 2 {
		t.Errorf("%d cases, %d Turkish, %d English; want 5, 3, 2", len(cases), tr, en)
	}
	if !strings.Contains(cases[0].Brief, "Son 30 günde sepetine ürün ekleyip") || cases[0].Refine == "" {
		t.Errorf("the first case must be the example brief, with a refine: %+v", cases[0])
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
