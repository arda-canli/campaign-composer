package demo_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/demo"
)

// summaryOf drives a brief to its first proposal and returns the summary.
func summaryOf(t *testing.T, brief string) string {
	t.Helper()
	_, turn := proposeAfterBrief(t, newDemo(&sleeper{}), brief)
	return proposalOf(t, call(t, turn).Input).AudienceSummary
}

// The audience_summary must name every assumption the demo made.
func TestSummaryStatesTheAssumptions(t *testing.T) {
	for _, tc := range []struct {
		name, brief string
		want        []string
	}{
		{"a window the brief did not give", "Ankara'da sepet bırakanlara hatırlatma", []string{"Süre belirtilmediği", "30 gün"}},
		{"a behaviour the brief did not give", "Send our customers a 20% offer", []string{"named no behaviour", "20%"}},
		{"a window past the bound", "400 gün içinde sepete ürün ekleyen Ankara müşterileri", []string{"365"}},
		{"no discount", "Ankara cart reminder", []string{"no discount"}},
		{"a discount without a code", exampleBrief, []string{"%30", "kod", "Demo modu"}},
		{"the channel restriction", englishBrief, []string{"SMS only", "consent"}},
		{"email only", "Sepetini unutan Ankara müşterilerine sadece e-posta gönder", []string{"yalnızca e-posta"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := summaryOf(t, tc.brief)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("summary %q does not say %q", got, w)
				}
			}
		})
	}
}

// Ten cities and a long request cannot push the summary past its limit, and
// the note that this is the demo survives the cut.
func TestSummaryStaysWithinItsLimitAndKeepsTheDemoMarker(t *testing.T) {
	many := []string{"Adana", "Adıyaman", "Afyonkarahisar", "Ağrı", "Aksaray", "Amasya", "Ankara", "Antalya", "Ardahan", "Artvin", "Aydın", "Balıkesir"}
	ctxText := contextText(many, true)
	long := strings.Repeat("çok uzun bir istek ", 40)

	c := newConvoWithContext(t, newDemo(&sleeper{}), "Adana Adıyaman Afyonkarahisar Ağrı Aksaray Amasya Ankara Antalya Ardahan Artvin Aydın Balıkesir müşterileri sepet bırakanlar %30", ctxText)
	count := wantCall(t, c.next(), "count_audience")
	if n := len(ruleOf(t, count.Input).Conditions[0].Values); n != 10 {
		t.Errorf("city values = %d, want 10 (a condition may list 10)", n)
	}
	c.reply(result(count.ToolUseID, countJSON(5, 5, 5), false))
	sample := wantCall(t, c.next(), "sample_audience")
	c.reply(result(sample.ToolUseID, sampleJSON, false))
	first := wantCall(t, c.next(), "propose_campaign")

	c.say(long, result(first.ToolUseID, "saved", false))
	in := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input)
	if n := utf8.RuneCountInString(in.AudienceSummary); n > 400 {
		t.Errorf("summary is %d characters, limit 400: %q", n, in.AudienceSummary)
	}
	if !strings.HasSuffix(in.AudienceSummary, "Demo modu: hazır şablonlar, Claude değil.") {
		t.Errorf("the demo marker was cut: %q", in.AudienceSummary)
	}
	if !strings.Contains(in.AudienceSummary, "şehir daha") {
		t.Errorf("a long city list should be counted, not listed: %q", in.AudienceSummary)
	}
	if n := utf8.RuneCountInString(in.Name); n > 80 {
		t.Errorf("name is %d characters, limit 80", n)
	}
}

// A request the demo cannot apply is quoted briefly, with its whitespace
// squeezed, never in full.
func TestLongRequestsAreQuotedBriefly(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	request := "kelime\n" + strings.Repeat("yazı  ", 60)
	c.say(request, result(call(t, first).ToolUseID, "saved", false))
	got := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input).AudienceSummary

	if !strings.Contains(got, `("kelime yazı yazı`) || !strings.Contains(got, "…\")") {
		t.Errorf("summary %q should quote the start of the request, on one line, with an ellipsis", got)
	}
	if strings.Contains(got, strings.Repeat("yazı ", 20)) {
		t.Errorf("summary quotes far too much of the request: %q", got)
	}
}

// What an empty audience takes away is named, in order: the city, then the
// "did not buy" exclusion, never the last condition.
func TestEmptyAudienceDropsInTheDocumentedOrder(t *testing.T) {
	c := newConvo(t, newDemo(&sleeper{}), englishBrief)
	count := wantCall(t, c.next(), "count_audience")
	c.reply(result(count.ToolUseID, countJSON(0, 0, 0), false))
	turn := wantCall(t, c.next(), "propose_campaign")

	empty := `{"issues":[{"field":"rule","code":"audience_empty","message":"widen"}]}`
	c.reply(result(turn.ToolUseID, empty, true))
	second := wantCall(t, c.next(), "propose_campaign")
	c.reply(result(second.ToolUseID, empty, true))
	third := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input)

	if len(third.Rule.Conditions) != 1 || third.Rule.Conditions[0].Event != "cart_add" {
		t.Errorf("after two widenings the rule should be the cart condition alone, got %+v", third.Rule.Conditions)
	}
	for _, w := range []string{"city condition (Ankara)", "did-not-buy condition"} {
		if !strings.Contains(third.AudienceSummary, w) {
			t.Errorf("summary %q does not name the dropped %q", third.AudienceSummary, w)
		}
	}
	c.invariants()
}

// Results the demo cannot read are not a reason to stall: it samples when it
// cannot tell the audience is empty, and proposes when the count failed.
func TestUnreadableOrFailedCountsStillLeadToAProposal(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		isError       bool
		want          string
	}{
		{"not JSON", "nope", false, "sample_audience"},
		{"no per-channel numbers", `{"total":7}`, false, "sample_audience"},
		{"nobody on any channel", `{"total":7,"sms":0,"email":0}`, false, "propose_campaign"},
		{"nobody at all", `{"total":0}`, false, "propose_campaign"},
		// The engine's result also carries the overlap; the demo has no use for it and must not trip on it.
		{"nobody, with the overlap the engine adds", `{"total":4,"sms":0,"email":0,"both":0}`, false, "propose_campaign"},
		{"somebody, with the overlap the engine adds", `{"total":4,"sms":2,"email":2,"both":1}`, false, "sample_audience"},
		{"a tool error", `{"issues":[{"field":"rule.conditions[0]","code":"unknown_value","message":"x"}]}`, true, "propose_campaign"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newConvo(t, newDemo(&sleeper{}), exampleBrief)
			count := wantCall(t, c.next(), "count_audience")
			c.reply(result(count.ToolUseID, tc.content, tc.isError))
			wantCall(t, c.next(), tc.want)
		})
	}
}

// An error result that is not a list of issues is still compared: the same
// text twice means the demo is stuck.
func TestUnparsableErrorsAreComparedAsText(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), englishBrief)
	c.reply(result(call(t, first).ToolUseID, `{"error":"boom"}`, true))
	second := wantCall(t, c.next(), "propose_campaign")
	c.reply(result(second.ToolUseID, `{"error":"boom"}`, true))
	giveUp := c.next()
	if giveUp.StopReason != llm.StopEndTurn || !strings.Contains(giveUp.Blocks[0].Text, "demo mode") {
		t.Errorf("want the English give-up text, got %q (stop %q)", giveUp.Blocks[0].Text, giveUp.StopReason)
	}
}

// A new message after a failed run starts afresh: the demo is no longer stuck.
func TestARefineAfterGivingUpProposesAgain(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	c.reply(result(call(t, first).ToolUseID, issueJSON, true))
	second := wantCall(t, c.next(), "propose_campaign")
	c.reply(result(second.ToolUseID, issueJSON, true))
	if c.next().StopReason != llm.StopEndTurn {
		t.Fatal("setup: the demo should have given up")
	}
	c.say("daha samimi")
	third := wantCall(t, c.next(), "propose_campaign")

	// It is a new run: the issue that ended the last one is a first offence
	// again, so the demo repairs it instead of giving up at once.
	c.reply(result(third.ToolUseID, issueJSON, true))
	wantCall(t, c.next(), "propose_campaign")
	c.invariants()
}

// The wire bytes keep the marketer's own characters: nothing in the input is
// HTML, so nothing is escaped to \u0026.
func TestInputIsNotHTMLEscaped(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	c.say("Ben & sen <3", result(call(t, first).ToolUseID, "saved", false))
	input := wantCall(t, c.next(), "propose_campaign").Input
	if !strings.Contains(string(input), "Ben & sen <3") {
		t.Errorf("the request was escaped on the wire: %s", input)
	}
}

// An answer to a question is a marketer message like any other.
func TestAnAnswerIsHandledLikeAMessage(t *testing.T) {
	c, first := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	firstIn := proposalOf(t, call(t, first).Input)
	c.reply(result(call(t, first).ToolUseID, "saved", false), text("The marketer answers your question:\nsamimi olsun"))
	in := proposalOf(t, wantCall(t, c.next(), "propose_campaign").Input)
	if in.SMSBody == firstIn.SMSBody {
		t.Errorf("an answer that says \"samimi\" should bring the friendly variant, got %q again", in.SMSBody)
	}
}

// The engine stores assistant turns as Raw, but a conversation built from
// decoded blocks works too.
func TestAssistantTurnsGivenAsBlocksAreUnderstood(t *testing.T) {
	d := newDemo(&sleeper{})
	c := newConvo(t, d, exampleBrief)
	msgs := slices.Concat(c.msgs, []llm.Message{
		{Role: llm.RoleAssistant, Blocks: []llm.Block{{Type: llm.BlockToolUse, ToolUseID: "toolu_x", ToolName: "count_audience", Input: []byte(`{}`)}}},
		{Role: llm.RoleUser, Blocks: []llm.Block{result("toolu_x", countJSON(1284, 1100, 1200), false)}},
	})
	turn, err := d.Turn(context.Background(), llm.TurnRequest{Messages: msgs}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantCall(t, turn, "sample_audience") // it knows the call was a count, so a non-empty audience is sampled next
}

// One demo instance serves many runs at once: it keeps no state.
func TestConcurrentTurnsOnOneInstance(t *testing.T) {
	shared := demo.New(demo.Options{Sleep: func(context.Context, time.Duration) error { return nil }})
	briefs := []string{exampleBrief, englishBrief}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Only the goroutine's own conversation is touched here, and errors
			// are reported with Errorf: Fatalf must stay on the test goroutine.
			msgs := newConvo(t, shared, briefs[i%2]).msgs
			turn, err := shared.Turn(context.Background(), llm.TurnRequest{Messages: msgs}, func(llm.Delta) {})
			if err != nil || turn.StopReason != llm.StopToolUse || turn.Blocks[0].ToolName != "count_audience" {
				t.Errorf("run %d: %+v, %v", i, turn, err)
			}
		}()
	}
	wg.Wait()
}

// The default sleeper honours the context: a long delay does not hold a
// cancelled stream.
func TestDefaultSleeperReturnsWhenTheContextEnds(t *testing.T) {
	d := demo.New(demo.Options{ChunkDelay: time.Hour})
	c := newConvo(t, d, exampleBrief)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	done := make(chan error, 1)
	go func() {
		_, err := d.Turn(ctx, llm.TurnRequest{Messages: c.msgs}, func(llm.Delta) {
			if n++; n == 2 {
				// The next chunk would wait an hour; cancelling must cut it short.
				go cancel()
			}
		})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stream did not stop after the context was cancelled")
	}
}
