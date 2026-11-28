package demo_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func cityCond(values ...string) segment.Condition {
	return segment.Condition{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: values}
}

func cartCond(days int) segment.Condition {
	return segment.Condition{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: ptr(days), MinCount: ptr(1)}
}

func noPurchaseCond(days int) segment.Condition {
	return segment.Condition{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: ptr(days), MinCount: ptr(1)}
}

// The heuristics of the spec, one brief at a time: what the demo reads out of
// a brief shows in the rule it counts, in the language and channels of its
// proposal and in the discount its copy states.
func TestBriefHeuristics(t *testing.T) {
	for _, tc := range []struct {
		name, brief string
		conds       []segment.Condition
		language    string
		channels    []string
		discount    string // "" = none; otherwise a text the sms must contain
	}{
		{
			name:  "Turkish, cart only, another city",
			brief: "Son 7 günde sepete ürün ekleyen İzmir müşterilerine %15 indirim gönder",
			conds: []segment.Condition{cityCond("İzmir"), cartCond(7)}, language: "tr", channels: []string{"sms", "email"}, discount: "%15",
		},
		{
			name:  "upper-case ASCII city folds to the catalog spelling",
			brief: "ISTANBUL müşterilerine sepet hatırlatması gönder",
			conds: []segment.Condition{cityCond("İstanbul"), cartCond(30)}, language: "tr", channels: []string{"sms", "email"},
		},
		{
			name:  "ASCII Turkish with no diacritics at all",
			brief: "Son 7 gun icinde sepete urun ekleyip alisveris yapmayan Istanbul kullanicilarina %15 indirim",
			conds: []segment.Condition{cityCond("İstanbul"), cartCond(7), noPurchaseCond(7)}, language: "tr", channels: []string{"sms", "email"}, discount: "%15",
		},
		{
			name:  "two cities in the order of the brief",
			brief: "Ankara ve İzmir'deki kullanıcılar sepetini unutanlar için hatırlatma",
			conds: []segment.Condition{cityCond("Ankara", "İzmir"), cartCond(30)}, language: "tr", channels: []string{"sms", "email"},
		},
		{
			name:  "a city is a whole word, not a prefix",
			brief: "Bursalı müşterilerin sepet hatırlatması",
			conds: []segment.Condition{cartCond(30)}, language: "tr", channels: []string{"sms", "email"},
		},
		{
			name:  "did not buy without a cart",
			brief: "Ankara'da alışveriş yapmayan müşterilere hatırlatma",
			conds: []segment.Condition{cityCond("Ankara"), noPurchaseCond(30)}, language: "tr", channels: []string{"sms", "email"},
		},
		{
			name:  "a brief with no behaviour and no city falls back to the example audience",
			brief: "Send our customers a 20% offer",
			conds: []segment.Condition{cartCond(30), noPurchaseCond(30)}, language: "en", channels: []string{"sms", "email"}, discount: "20%",
		},
		{
			name:  "a city alone is the whole rule",
			brief: "Antalya customers get 15% off",
			conds: []segment.Condition{cityCond("Antalya")}, language: "en", channels: []string{"sms", "email"}, discount: "15%",
		},
		{
			name:  "typographic apostrophe in didn't",
			brief: "Ankara customers who added to cart in the last 5 days but didn’t buy",
			conds: []segment.Condition{cityCond("Ankara"), cartCond(5), noPurchaseCond(5)}, language: "en", channels: []string{"sms", "email"},
		},
		{
			name:  "a Turkish city name does not make an English brief Turkish",
			brief: "Remind İzmir customers who added to cart and did not buy",
			conds: []segment.Condition{cityCond("İzmir"), cartCond(30), noPurchaseCond(30)}, language: "en", channels: []string{"sms", "email"},
		},
		{
			name:  "windows beyond the catalog's bound are clamped",
			brief: "400 gün içinde sepete ürün ekleyen Ankara müşterileri",
			conds: []segment.Condition{cityCond("Ankara"), cartCond(365)}, language: "tr", channels: []string{"sms", "email"},
		},
		{
			name:  "a zero-day window is no window",
			brief: "Ankara'da 0 gün içinde sepet bırakanlar",
			conds: []segment.Condition{cityCond("Ankara"), cartCond(30)}, language: "tr", channels: []string{"sms", "email"},
		},
		{
			name:  "singular day",
			brief: "Ankara customers who put something in the cart 1 day ago",
			conds: []segment.Condition{cityCond("Ankara"), cartCond(1)}, language: "en", channels: []string{"sms", "email"},
		},
		{
			name:  "only e-posta",
			brief: "Sepetini unutan Ankara müşterilerine sadece e-posta gönder",
			conds: []segment.Condition{cityCond("Ankara"), cartCond(30)}, language: "tr", channels: []string{"email"},
		},
		{
			name:  "SADECE SMS in capitals",
			brief: "SADECE SMS: Ankara sepet hatırlatması",
			conds: []segment.Condition{cityCond("Ankara"), cartCond(30)}, language: "tr", channels: []string{"sms"},
		},
		{
			name:  "only email",
			brief: "Only email: Ankara cart reminder with 10% off",
			conds: []segment.Condition{cityCond("Ankara"), cartCond(30)}, language: "en", channels: []string{"email"}, discount: "10%",
		},
		{
			name:  "both channel restrictions together mean both",
			brief: "only sms for Ankara cart, only email for Izmir cart",
			conds: []segment.Condition{cityCond("Ankara", "İzmir"), cartCond(30)}, language: "en", channels: []string{"sms", "email"},
		},
		{
			name:  "a nonsense percentage is no discount",
			brief: "Ankara sepet hatırlatması %0 %150",
			conds: []segment.Condition{cityCond("Ankara"), cartCond(30)}, language: "tr", channels: []string{"sms", "email"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, turn := proposeAfterBrief(t, newDemo(&sleeper{}), tc.brief)

			if diff := cmp.Diff(tc.conds, ruleOf(t, c.turns[0].Blocks[0].Input).Conditions); diff != "" {
				t.Errorf("count_audience rule mismatch (-want +got):\n%s", diff)
			}
			in := proposalOf(t, call(t, turn).Input)
			if diff := cmp.Diff(tc.conds, in.Rule.Conditions); diff != "" {
				t.Errorf("proposed rule mismatch (-want +got):\n%s", diff)
			}
			if in.Language != tc.language {
				t.Errorf("language = %q, want %q", in.Language, tc.language)
			}
			if diff := cmp.Diff(tc.channels, in.Channels); diff != "" {
				t.Errorf("channels mismatch (-want +got):\n%s", diff)
			}
			if tc.discount != "" && !strings.Contains(in.SMSBody+in.EmailBody, tc.discount) {
				t.Errorf("copy %q / %q does not state the discount %q", in.SMSBody, in.EmailBody, tc.discount)
			}
			if tc.discount == "" && strings.ContainsAny(in.SMSBody+in.EmailSubject+in.EmailBody, "%") {
				t.Errorf("copy mentions a discount the brief did not give: %q", in.SMSBody)
			}
			// A copy that talks about the cart only for an audience of cart adders.
			copyText := strings.ToLower(in.SMSBody + " " + in.EmailBody)
			cart := strings.Contains(copyText, "sepet") || strings.Contains(copyText, "cart")
			hasCart := false
			for _, cond := range in.Rule.Conditions {
				hasCart = hasCart || cond.Event == "cart_add"
			}
			if cart != hasCart {
				t.Errorf("copy %q talks about the cart: %v, but the rule has a cart condition: %v", copyText, cart, hasCart)
			}
		})
	}
}

// Everything the demo proposes passes the real validator, on every path, for
// an audience of one language and for a mixed one (whose count the demo read).
func TestEveryProposalPassesValidation(t *testing.T) {
	catalog := segment.DefaultCatalog(cities)
	audiences := map[string]struct {
		split     string // the count result's "languages", "" for none
		languages []crmclient.LanguageCount
	}{
		"unknown split": {},
		"mixed":         {split: trAndEN, languages: trAndENCounts},
	}
	for audience, aud := range audiences {
		for _, name := range []string{"standard", "short", "friendly"} {
			for _, brief := range []string{exampleBrief, englishBrief, "Antalya customers get 15% off", "Ankara'da alışveriş yapmayan müşteriler"} {
				var c *convo
				var turn llm.Turn
				if aud.split == "" {
					c, turn = proposeAfterBrief(t, newDemo(&sleeper{}), brief)
				} else {
					c, turn = proposeWithSplit(t, brief, aud.split)
				}
				switch name {
				case "short":
					c.say("shorter please", result(call(t, turn).ToolUseID, "saved", false))
					turn = c.next()
				case "friendly":
					c.say("make it friendlier", result(call(t, turn).ToolUseID, "saved", false))
					turn = c.next()
				}
				for _, names := range []int{9, 20} {
					counter := fakeCounter{total: 1284, sms: 1100, email: 1200, names: names, languages: aud.languages}
					p, issues, err := proposal.Validate(t.Context(), call(t, turn).Input, catalog, counter, brief)
					if err != nil || len(issues) > 0 {
						t.Errorf("%s / %s / %.30q / name %d: err %v, issues %+v", audience, name, brief, names, err, issues)
					}
					if aud.split != "" && p.AltCopy == nil {
						t.Errorf("%s / %s / %.30q: a mixed audience got no alternate", audience, name, brief)
					}
				}
			}
		}
	}
}

// Row 8: the proposal of the example brief, exactly as acceptance asks.
func TestCaseBriefProposalValidatesWithoutIssuesOrSurprises(t *testing.T) {
	_, turn := proposeAfterBrief(t, newDemo(&sleeper{}), exampleBrief)
	counter := fakeCounter{total: 1284, sms: 1100, email: 1200, names: 9}
	got, issues, err := proposal.Validate(t.Context(), call(t, turn).Input, segment.DefaultCatalog(cities), counter, exampleBrief)
	if err != nil || len(issues) != 0 {
		t.Fatalf("Validate: err %v, issues %+v", err, issues)
	}
	for _, w := range got.Warnings {
		if w.Code != proposal.WarnSMSUCS2 {
			t.Errorf("unexpected warning %+v: only the UCS-2 note is expected for Turkish copy", w)
		}
	}
	if got.Count.Total != 1284 || got.Language != "tr" {
		t.Errorf("proposal = %+v", got)
	}
}
