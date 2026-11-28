package demo_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	trAndEN = `[{"language":"en","total":300,"sms":250,"email":280},{"language":"tr","total":984,"sms":850,"email":920}]`
	onlyTR  = `[{"language":"tr","total":1284,"sms":1100,"email":1200}]`
)

const englishBothChannels = "Remind Ankara customers who added to cart in the last 14 days but didn't buy"

var (
	trAndENCounts = []crmclient.LanguageCount{
		{Language: "en", Total: 300, SMS: 250, Email: 280},
		{Language: "tr", Total: 984, SMS: 850, Email: 920},
	}
)

// proposeWithSplit drives a conversation whose count result carries langs.
func proposeWithSplit(t *testing.T, brief, langs string) (*convo, llm.Turn) {
	t.Helper()
	c := newConvo(t, newDemo(&sleeper{}), brief)
	count := wantCall(t, c.next(), "count_audience")
	c.reply(result(count.ToolUseID, countJSONWithLanguages(1284, 1100, 1200, langs), false))
	sample := wantCall(t, c.next(), "sample_audience")
	c.reply(result(sample.ToolUseID, sampleJSON, false))
	turn := c.next()
	wantCall(t, turn, "propose_campaign")
	return c, turn
}

func TestTheDemoWritesTheOtherLanguageWhenTheAudienceSpeaksIt(t *testing.T) {
	cases := []struct {
		brief, language, alt string
		counts               []crmclient.LanguageCount
		langs                string
	}{
		{exampleBrief, "tr", "en", trAndENCounts, trAndEN},
		{englishBothChannels, "tr", "en", trAndENCounts, trAndEN},
	}
	for _, tc := range cases {
		c, turn := proposeWithSplit(t, tc.brief, tc.langs)
		in := proposalOf(t, call(t, turn).Input)
		if in.Language != tc.language || in.AltLanguage != tc.alt {
			t.Errorf("language %q / alt %q, want %q / %q", in.Language, in.AltLanguage, tc.language, tc.alt)
		}
		if in.AltSMSBody == "" || in.AltEmailSubject == "" || in.AltEmailBody == "" {
			t.Errorf("the alternate is incomplete: %+v", in)
		}
		if in.AltSMSBody == in.SMSBody {
			t.Errorf("the alternate SMS is the primary text: %q", in.AltSMSBody)
		}
		counter := fakeCounter{total: 1284, sms: 1100, email: 1200, names: 20, languages: tc.counts}
		p, issues, err := proposal.Validate(t.Context(), call(t, turn).Input, segment.DefaultCatalog(cities), counter, tc.brief)
		if err != nil || len(issues) != 0 {
			t.Errorf("%.30q: err %v, issues %+v", tc.brief, err, issues)
		}
		if p.AltCopy == nil {
			t.Errorf("%.30q: no alternate in the validated proposal", tc.brief)
		}
		c.invariants()
	}
}

func TestTheDemoLeavesTheAlternateEmptyWithOneLanguageOrAnUnknownSplit(t *testing.T) {
	for name, count := range map[string]string{
		"one language": countJSONWithLanguages(1284, 1100, 1200, onlyTR),
		"unknown":      countJSON(1284, 1100, 1200),
	} {
		c := newConvo(t, newDemo(&sleeper{}), exampleBrief)
		first := wantCall(t, c.next(), "count_audience")
		c.reply(result(first.ToolUseID, count, false))
		sample := wantCall(t, c.next(), "sample_audience")
		c.reply(result(sample.ToolUseID, sampleJSON, false))
		in := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input)
		if in.AltLanguage != "" || in.AltSMSBody != "" || in.AltEmailSubject != "" || in.AltEmailBody != "" {
			t.Errorf("%s: alternate = %+v, want none", name, in)
		}
	}
}

// A language that only has consent on a channel the brief does not use needs
// no copy.
func TestTheDemoIgnoresALanguageWithNoReachOnTheChosenChannels(t *testing.T) {
	langs := `[{"language":"en","total":40,"sms":0,"email":40},{"language":"tr","total":1244,"sms":1100,"email":1160}]`
	_, turn := proposeWithSplit(t, "İstanbul'daki müşterilere sadece SMS ile %30 indirim hatırlatması gönder", langs)
	in := proposalOf(t, call(t, turn).Input)
	if diff := cmp.Diff([]string{"sms"}, in.Channels); diff != "" {
		t.Fatalf("channels (-want +got):\n%s", diff)
	}
	if in.AltLanguage != "" {
		t.Errorf("AltLanguage = %q, want none: nobody speaks English on SMS", in.AltLanguage)
	}
}

// The count the demo read can be older than the one validation uses (a repair
// widens the rule without a new count). When validation says a language is
// uncovered, the next proposal covers it.
func TestTheDemoAddsTheAlternateWhenValidationAsksForIt(t *testing.T) {
	c, turn := proposeWithSplit(t, exampleBrief, onlyTR)
	issues := `{"issues":[{"field":"alt_language","code":"missing_language_copy","message":"m"}]}`
	c.reply(result(call(t, turn).ToolUseID, issues, true))
	turn = c.next()
	in := proposalOf(t, wantCall(t, turn, "propose_campaign").Input)
	if in.AltLanguage != "en" || in.AltSMSBody == "" {
		t.Errorf("after the issue the proposal has alt %q / %q, want the English copy", in.AltLanguage, in.AltSMSBody)
	}
	// The same issue again, with nothing more to try, leaves the demo stuck.
	c.reply(result(call(t, turn).ToolUseID, issues, true))
	if got := c.next(); got.StopReason != llm.StopEndTurn {
		t.Errorf("a repeated missing_language_copy must not loop: stop = %q", got.StopReason)
	}
}

const onlyEN = `[{"language":"en","total":1284,"sms":1100,"email":1200}]`

// The copy languages follow the audience (D-024, amended): an English brief
// for an audience with Turkish speakers gets Turkish copy and an English
// alternate, while name and summary stay in the brief's language.
func TestTheDemoCopyLanguagesFollowTheAudience(t *testing.T) {
	cases := []struct {
		name, brief, langs, main, alt string
	}{
		{"english brief, mixed audience", englishBothChannels, trAndEN, "tr", "en"},
		{"turkish brief, mixed audience", exampleBrief, trAndEN, "tr", "en"},
		{"english brief, english speakers only", englishBothChannels, onlyEN, "en", ""},
		{"turkish brief, english speakers only", exampleBrief, onlyEN, "en", ""},
		{"english brief, turkish speakers only", englishBothChannels, onlyTR, "tr", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, turn := proposeWithSplit(t, tc.brief, tc.langs)
			in := proposalOf(t, call(t, turn).Input)
			if in.Language != tc.main || in.AltLanguage != tc.alt {
				t.Errorf("language %q / alt %q, want %q / %q", in.Language, in.AltLanguage, tc.main, tc.alt)
			}
			if (tc.main == "tr") != strings.Contains(in.SMSBody+in.EmailBody, "seni") {
				t.Errorf("the main copy is not in %q: %q", tc.main, in.SMSBody)
			}
			// name and audience_summary are for the marketer: the brief's language.
			if tc.brief == englishBothChannels && !strings.Contains(in.AudienceSummary, "Demo mode") {
				t.Errorf("an English brief's summary is not in English: %q", in.AudienceSummary)
			}
			counter := fakeCounter{total: 1284, sms: 1100, email: 1200, names: 20, languages: countsOf(tc.langs)}
			if _, issues, err := proposal.Validate(t.Context(), call(t, turn).Input, segment.DefaultCatalog(cities), counter, tc.brief); err != nil || len(issues) != 0 {
				t.Errorf("err %v, issues %+v", err, issues)
			}
		})
	}
}

func countsOf(raw string) []crmclient.LanguageCount {
	var out []crmclient.LanguageCount
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		panic(err)
	}
	return out
}

// An old count can disagree with validation; the demo then follows what
// validation says, once, and ends its turn if that does not help.
func TestTheDemoSwitchesTheMainLanguageWhenValidationAsksForIt(t *testing.T) {
	c, turn := proposeWithSplit(t, englishBothChannels, onlyEN)
	if got := proposalOf(t, call(t, turn).Input).Language; got != "en" {
		t.Fatalf("language = %q, want en from the count", got)
	}
	issues := `{"issues":[{"field":"language","code":"primary_language","message":"m"}]}`
	c.reply(result(call(t, turn).ToolUseID, issues, true))
	turn = c.next()
	if got := proposalOf(t, wantCall(t, turn, "propose_campaign").Input).Language; got != "tr" {
		t.Errorf("after primary_language the main copy is %q, want tr", got)
	}
	c.reply(result(call(t, turn).ToolUseID, issues, true))
	if got := c.next(); got.StopReason != llm.StopEndTurn {
		t.Errorf("a repeated primary_language must not loop: stop = %q", got.StopReason)
	}
}
