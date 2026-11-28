package api_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// funnelJSON is GET /v1/campaigns/{id}/funnel as the UI reads it. The counts
// are pointers because sms and email are null when the CRM was not asked.
type funnelJSON struct {
	RuleVersion int `json:"rule_version"`
	Customers   int `json:"customers"`
	Steps       []struct {
		Label string `json:"label"`
		Total int    `json:"total"`
		SMS   *int   `json:"sms"`
		Email *int   `json:"email"`
		Both  *int   `json:"both"`
	} `json:"steps"`
	Without []struct {
		Index int    `json:"index"`
		Label string `json:"label"`
		Total int    `json:"total"`
		SMS   *int   `json:"sms"`
		Email *int   `json:"email"`
	} `json:"without"`
	Narrowest *int `json:"narrowest"`
}

type counts struct{ total, sms, email, both int }

// funnelRule is the example rule: İstanbul, cart add, no purchase.
func funnelRule() segment.Rule {
	days := 30
	return segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: &days},
		{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: &days},
	}}
}

// keyOf names a rule by the wording of its conditions, in order, so a fake CRM
// can answer from a table and the test can see which rules were asked.
func keyOf(r segment.Rule) string {
	parts := make([]string, len(r.Conditions))
	for i, c := range r.Conditions {
		parts[i] = segment.DescribeCondition(c)
	}
	return strings.Join(parts, " | ")
}

// tableCRM answers each rule from the table, and fails the test for a rule the
// table does not know: asking for a count nobody planned is a bug of its own.
func tableCRM(t *testing.T, f *fixture, table map[string]counts) {
	t.Helper()
	f.crm.script(func(r segment.Rule) (crmclient.Count, error) {
		c, ok := table[keyOf(r)]
		if !ok {
			t.Errorf("the funnel asked the crm to count %q, which the test did not plan", keyOf(r))
			return crmclient.Count{}, errors.New("unplanned rule")
		}
		return crmclient.Count{Rule: r, Total: c.total, SMS: c.sms, Email: c.email, Both: c.both}, nil
	})
}

func withCustomers(n int) func(*fixtureOptions) {
	return func(o *fixtureOptions) { o.customers = func(context.Context) (int, error) { return n, nil } }
}

func (f *fixture) seedWithRule(n uint, r segment.Rule) domain.Campaign {
	f.t.Helper()
	return f.seed(n, func(c *domain.Campaign) { c.Rule, c.RuleDescription = &r, segment.Describe(r, catalog) })
}

func funnelPath(c domain.Campaign) string { return "/v1/campaigns/" + c.ID.String() + "/funnel" }

func intp(n int) *int { return &n }

// Row 1: the numbers of the funnel are exactly what the CRM said, put in the
// rule's order, with the leave-one-out count of each condition beside them.
func TestFunnel_StepsAndWithoutAreTheCRMsCountsOfPrefixesAndLeaveOneOuts(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, funnelRule())
	const (
		a = "city is İstanbul"
		b = "added to cart in the last 30 days"
		n = "no purchase in the last 30 days"
	)
	tableCRM(t, f, map[string]counts{
		// Each both is above the bound sms + email - total: the audience
		// holds people with no consent, so the overlap is counted, not derived.
		a:                         {1000, 800, 900, 750},
		a + " | " + b:             {300, 250, 280, 240},
		a + " | " + b + " | " + n: {120, 100, 110, 95},
		b + " | " + n:             {900, 700, 800, 650},
		a + " | " + n:             {600, 500, 550, 470},
	})

	rec := f.do(http.MethodGet, funnelPath(c), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if diff := cmp.Diff(sorted("rule_version", "customers", "steps", "without", "narrowest"), keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	got := decode[funnelJSON](t, rec)
	if got.RuleVersion != c.Version || got.Customers != 5000 {
		t.Errorf("rule_version = %d, customers = %d, want the campaign's version %d and 5000", got.RuleVersion, got.Customers, c.Version)
	}
	type step = struct {
		Label string `json:"label"`
		Total int    `json:"total"`
		SMS   *int   `json:"sms"`
		Email *int   `json:"email"`
		Both  *int   `json:"both"`
	}
	// Step 0 is everyone, and the CRM was not asked: no overlap is known.
	wantSteps := []step{
		{"All customers", 5000, nil, nil, nil},
		{"City is İstanbul", 1000, intp(800), intp(900), intp(750)},
		{"Added to cart in the last 30 days", 300, intp(250), intp(280), intp(240)},
		{"No purchase in the last 30 days", 120, intp(100), intp(110), intp(95)},
	}
	if diff := cmp.Diff(wantSteps, got.Steps); diff != "" {
		t.Errorf("steps (-want +got):\n%s", diff)
	}
	type without = struct {
		Index int    `json:"index"`
		Label string `json:"label"`
		Total int    `json:"total"`
		SMS   *int   `json:"sms"`
		Email *int   `json:"email"`
	}
	wantWithout := []without{
		{0, "City is İstanbul", 900, intp(700), intp(800)},
		{1, "Added to cart in the last 30 days", 600, intp(500), intp(550)},
		// Without the last condition is the step before it, as counted once.
		{2, "No purchase in the last 30 days", 300, intp(250), intp(280)},
	}
	if diff := cmp.Diff(wantWithout, got.Without); diff != "" {
		t.Errorf("without (-want +got):\n%s", diff)
	}
	// The conditions remove 80%, 70% and 60% of what reached them.
	if got.Narrowest == nil || *got.Narrowest != 0 {
		t.Errorf("narrowest = %v, want condition 0", got.Narrowest)
	}
	// 2n-1 distinct counts, each asked once: the full rule is the last step and
	// the base of nothing else.
	asked := f.crm.asked()
	keys := make([]string, len(asked))
	for i, r := range asked {
		keys[i] = keyOf(r)
	}
	slices.Sort(keys)
	if len(keys) != 5 || len(slices.Compact(slices.Clone(keys))) != 5 {
		t.Errorf("the crm was asked %d times %q, want 5 distinct counts for 3 conditions", len(keys), keys)
	}
}

func TestFunnel_TheNarrowestConditionIsTheOneThatRemovesTheLargestShareOfWhatReachedIt(t *testing.T) {
	// Totals of the steps, with the share each condition removes of the step
	// before it. Shares, not absolute drops: 4000 to 400 is 90%, bigger than
	// 5000 to 4000's 20% although 1000 fewer people went at the first.
	tests := []struct {
		name   string
		totals []int // step 1..n
		want   *int
	}{
		{"the middle one", []int{4000, 400, 200}, intp(1)},
		{"the last one", []int{4000, 3000, 300}, intp(2)},
		{"the first one", []int{500, 400, 300}, intp(0)},
		// 5000 -> 2500 and 2500 -> 1250 both remove half: the earliest wins.
		{"a tie goes to the earliest", []int{2500, 1250, 1000}, intp(0)},
		// 1/3 twice from different totals, equal as fractions: no float noise
		// may break the tie the other way.
		{"a tie between equal fractions of different sizes", []int{3000, 2000, 1500}, intp(0)},
		{"nothing removed anywhere", []int{5000, 5000, 5000}, intp(0)},
		{"an audience that is already empty", []int{0, 0, 0}, intp(0)},
		{"empty after the second step", []int{4000, 0, 0}, intp(1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, withCustomers(5000))
			c := f.seedWithRule(1, funnelRule())
			full := funnelRule().Conditions
			f.crm.script(func(r segment.Rule) (crmclient.Count, error) {
				// Only the prefixes decide narrowest; any other rule is a
				// leave-one-out, whose number nothing here reads.
				total := 1
				for k := 1; k <= len(full); k++ {
					if cmp.Equal(r.Conditions, full[:k]) {
						total = tt.totals[k-1]
					}
				}
				return crmclient.Count{Rule: r, Total: total, SMS: total, Email: total}, nil
			})

			got := decode[funnelJSON](t, f.do(http.MethodGet, funnelPath(c), nil))

			if !cmp.Equal(tt.want, got.Narrowest) {
				t.Errorf("narrowest = %v, want %v (steps %v)", deref(got.Narrowest), deref(tt.want), got.Steps)
			}
		})
	}
}

func deref(p *int) string {
	if p == nil {
		return "null"
	}
	return strconv.Itoa(*p)
}

// A rule of one condition has nothing to leave out but the condition: the
// answer to "without it" is everyone, which is step 0, and costs no count.
func TestFunnel_AOneConditionRuleIsOneCountAndWithoutItIsEveryone(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, segment.Rule{Conditions: funnelRule().Conditions[:1]})
	tableCRM(t, f, map[string]counts{"city is İstanbul": {1000, 800, 900, 750}})

	rec := f.do(http.MethodGet, funnelPath(c), nil)

	got := decode[funnelJSON](t, rec)
	wantSteps := `[{"label":"All customers","total":5000,"sms":null,"email":null,"both":null},{"label":"City is İstanbul","total":1000,"sms":800,"email":900,"both":750}]`
	wantWithout := `[{"index":0,"label":"City is İstanbul","total":5000,"sms":null,"email":null}]`
	if !strings.Contains(rec.Body.String(), `"steps":`+wantSteps) || !strings.Contains(rec.Body.String(), `"without":`+wantWithout) {
		t.Errorf("body = %s\nwant steps %s and without %s", rec.Body, wantSteps, wantWithout)
	}
	if got.Narrowest == nil || *got.Narrowest != 0 {
		t.Errorf("narrowest = %s, want 0", deref(got.Narrowest))
	}
	if n := len(f.crm.asked()); n != 1 {
		t.Errorf("the crm was asked %d times, want once", n)
	}
}

// tenConditions builds a rule of ten cities and a fake crm that knows what a
// subset of them reaches: 10,000 minus 100 for each weight in it, so every
// step and every leave-one-out has an exact, distinct total.
func tenConditions(t *testing.T, f *fixture) segment.Rule {
	t.Helper()
	var r segment.Rule
	for i := range 10 {
		r.Conditions = append(r.Conditions, segment.Condition{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"Şehir" + strconv.Itoa(i)}})
	}
	f.crm.script(func(sub segment.Rule) (crmclient.Count, error) {
		total := 10000
		for _, c := range sub.Conditions {
			w, err := strconv.Atoi(strings.TrimPrefix(c.Values[0], "Şehir"))
			if err != nil {
				return crmclient.Count{}, err
			}
			total -= 100 * (w + 1)
		}
		return crmclient.Count{Rule: sub, Total: total, SMS: total * 8 / 10, Email: total * 9 / 10}, nil
	})
	return r
}

func TestFunnel_ATenConditionRuleIsNineteenDistinctCountsWithExactNumbers(t *testing.T) {
	f := newFixture(t, withCustomers(10000))
	c := f.seedWithRule(1, tenConditions(t, f))

	got := decode[funnelJSON](t, f.do(http.MethodGet, funnelPath(c), nil))

	if len(got.Steps) != 11 || len(got.Without) != 10 {
		t.Fatalf("%d steps and %d without entries, want 11 and 10", len(got.Steps), len(got.Without))
	}
	prefix := 0
	for i := 1; i <= 10; i++ {
		prefix += i
		want := 10000 - 100*prefix
		if s := got.Steps[i]; s.Total != want || s.SMS == nil || *s.SMS != want*8/10 || s.Email == nil || *s.Email != want*9/10 || s.Label != fmt.Sprintf("City is Şehir%d", i-1) {
			t.Errorf("step %d = %+v, want total %d labelled City is Şehir%d", i, s, want, i-1)
		}
	}
	for j, w := range got.Without {
		want := 10000 - 100*(55-(j+1))
		if w.Index != j || w.Total != want || w.SMS == nil || *w.SMS != want*8/10 || w.Label != fmt.Sprintf("City is Şehir%d", j) {
			t.Errorf("without[%d] = %+v, want total %d", j, w, want)
		}
	}
	// Each condition removes 100*w of what is left, a growing share of a
	// shrinking total: the last is the narrowest.
	if got.Narrowest == nil || *got.Narrowest != 9 {
		t.Errorf("narrowest = %s, want 9", deref(got.Narrowest))
	}
	asked := f.crm.asked()
	keys := make([]string, len(asked))
	for i, r := range asked {
		keys[i] = keyOf(r)
	}
	if len(asked) != 19 || len(slices.Compact(slices.Sorted(slices.Values(keys)))) != 19 {
		t.Errorf("the crm was asked %d times (%d distinct), want 19 distinct counts for 10 conditions", len(asked), len(slices.Compact(slices.Sorted(slices.Values(keys)))))
	}
}

// Row 1: at most four counts at the crm at once, however many conditions: each
// one is a scan of the customer table on its side. The same bound is proven
// without any waiting by the synctest test next to the implementation.
func TestFunnel_RunsTheCountsTogetherAndNeverMoreThanFourAtOnce(t *testing.T) {
	f := newFixture(t, withCustomers(20000), func(o *fixtureOptions) { o.funnelTime = 10 * time.Second })
	c := f.seedWithRule(1, tenConditions(t, f))
	inner := func(r segment.Rule) crmclient.Count {
		return crmclient.Count{Rule: r, Total: 100, SMS: 80, Email: 90}
	}
	var mu sync.Mutex
	var inflight, peak, arrived int
	four := make(chan struct{})
	f.crm.scriptCtx(func(ctx context.Context, r segment.Rule) (crmclient.Count, error) {
		mu.Lock()
		inflight++
		peak = max(peak, inflight)
		arrived++
		first := arrived <= 4
		if arrived == 4 {
			close(four)
		}
		mu.Unlock()
		defer func() {
			mu.Lock()
			inflight--
			mu.Unlock()
		}()
		if first {
			// The first four wait for each other: counted one after the
			// other, the first would wait for the context instead.
			select {
			case <-four:
			case <-ctx.Done():
				return crmclient.Count{}, ctx.Err()
			}
		}
		return inner(r), nil
	})

	rec := f.do(http.MethodGet, funnelPath(c), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s (four counts never met: they are not concurrent)", rec.Code, rec.Body)
	}
	if peak > 4 {
		t.Errorf("%d counts were in flight at once, want at most 4", peak)
	}
}

// No partial funnel: a funnel with a hole misleads more than none.
func TestFunnel_AFailingCountIsA503WithNoPartialBody(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, funnelRule())
	f.crm.script(func(r segment.Rule) (crmclient.Count, error) {
		if len(r.Conditions) == 2 && r.Conditions[0].Field == "city" && r.Conditions[1].Event == "purchase" {
			return crmclient.Count{}, &crmclient.UnavailableError{Status: 503, Err: errors.New("dial tcp 10.9.8.7:8070: connection refused")}
		}
		return crmclient.Count{Rule: r, Total: 10, SMS: 5, Email: 5}, nil
	})

	rec := f.do(http.MethodGet, funnelPath(c), nil)

	wantProblem(t, rec, http.StatusServiceUnavailable, "unavailable")
	for _, leak := range []string{"steps", "without", "10.9.8.7", "refused"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the answer contains %q: %s", leak, rec.Body)
		}
	}
	if logs := f.logs.String(); !strings.Contains(logs, "funnel") {
		t.Errorf("the failure was not logged:\n%s", logs)
	}
}

// A saved rule the CRM no longer accepts (a city that left the catalog) cannot
// be cured by asking again, so it is not a 503: the marketer has to edit it.
func TestFunnel_ARuleTheCRMRefusesIsA409ThatSaysToEditIt(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, funnelRule())
	f.crm.script(func(segment.Rule) (crmclient.Count, error) {
		return crmclient.Count{}, &crmclient.InvalidRuleError{Errors: []segment.FieldError{{Path: "conditions[0]", Code: "unknown_value", Message: "no such city"}}}
	})

	rec := f.do(http.MethodGet, funnelPath(c), nil)

	wantProblem(t, rec, http.StatusConflict, "conflict")
	if !strings.Contains(rec.Body.String(), "edit the rule") {
		t.Errorf("the answer does not say what to do: %s", rec.Body)
	}
}

func TestFunnel_ACountThatNeverAnswersIsA503AtTheDeadline(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f := newFixture(t, withCustomers(5000), func(o *fixtureOptions) { o.funnelTime = 20 * time.Millisecond })
	c := f.seedWithRule(1, funnelRule())
	f.crm.scriptCtx(func(ctx context.Context, r segment.Rule) (crmclient.Count, error) {
		if len(r.Conditions) == 3 {
			<-release // deliberately ignores ctx: the response must not wait for it
		}
		return crmclient.Count{Rule: r, Total: 10, SMS: 5, Email: 5}, nil
	})

	rec := f.do(http.MethodGet, funnelPath(c), nil)

	wantProblem(t, rec, http.StatusServiceUnavailable, "unavailable")
	if strings.Contains(rec.Body.String(), "steps") {
		t.Errorf("the answer carries a partial funnel: %s", rec.Body)
	}
}

func TestFunnel_TheCountsShareADefaultDeadlineOfThreeSeconds(t *testing.T) {
	var mu sync.Mutex
	var deadlines []time.Time
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, funnelRule())
	f.crm.scriptCtx(func(ctx context.Context, r segment.Rule) (crmclient.Count, error) {
		d, ok := ctx.Deadline()
		if !ok {
			return crmclient.Count{}, errors.New("no deadline")
		}
		mu.Lock()
		deadlines = append(deadlines, d)
		mu.Unlock()
		return crmclient.Count{Rule: r, Total: 10, SMS: 5, Email: 5}, nil
	})

	rec := f.do(http.MethodGet, funnelPath(c), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if api.DefaultFunnelTimeout != 3*time.Second {
		t.Errorf("DefaultFunnelTimeout = %s, want 3s", api.DefaultFunnelTimeout)
	}
	if len(deadlines) != 5 {
		t.Fatalf("%d counts, want 5", len(deadlines))
	}
	for _, d := range deadlines[1:] {
		if !d.Equal(deadlines[0]) {
			t.Errorf("the counts have different deadlines (%s and %s): they must share one", deadlines[0], d)
		}
	}
	if left := time.Until(deadlines[0]); left <= 2*time.Second || left > 3*time.Second {
		t.Errorf("%s left on the deadline, want just under 3s", left)
	}
}

func TestFunnel_WithoutACustomerCountTheRouteIs503(t *testing.T) {
	f := newFixture(t)
	c := f.seedWithRule(1, funnelRule())

	wantProblem(t, f.do(http.MethodGet, funnelPath(c), nil), http.StatusServiceUnavailable, "unavailable")
	if n := len(f.crm.asked()); n != 0 {
		t.Errorf("the crm was asked %d times though the funnel cannot be built", n)
	}
}

func TestFunnel_ACustomerCountThatFailsIsA503(t *testing.T) {
	f := newFixture(t, func(o *fixtureOptions) {
		o.customers = func(context.Context) (int, error) { return 0, errors.New("the crm's catalog has not been read yet") }
	})
	c := f.seedWithRule(1, funnelRule())

	wantProblem(t, f.do(http.MethodGet, funnelPath(c), nil), http.StatusServiceUnavailable, "unavailable")
}

func TestFunnel_ACampaignWithoutARuleIsA409AndNoCountIsAsked(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, funnelPath(c), nil)

	p := wantProblem(t, rec, http.StatusConflict, "conflict")
	if !strings.Contains(p.Detail, "no audience yet") {
		t.Errorf("detail = %q, want it to say there is no audience yet", p.Detail)
	}
	if n := len(f.crm.asked()); n != 0 {
		t.Errorf("the crm was asked %d times for a campaign without a rule", n)
	}
}

// A stored rule with no conditions is no audience either: there is nothing to
// narrow, and the crm cannot count an empty rule.
func TestFunnel_ARuleWithNoConditionsIsA409(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, segment.Rule{Conditions: []segment.Condition{}})

	wantProblem(t, f.do(http.MethodGet, funnelPath(c), nil), http.StatusConflict, "conflict")
	if n := len(f.crm.asked()); n != 0 {
		t.Errorf("the crm was asked %d times for an empty rule", n)
	}
}

func TestFunnel_AnUnknownCampaignIs404(t *testing.T) {
	f := newFixture(t, withCustomers(5000))

	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+id+"/funnel", nil), http.StatusNotFound, "not_found")
	}
	if n := len(f.crm.asked()); n != 0 {
		t.Errorf("the crm was asked %d times for a campaign that does not exist", n)
	}
}

// A funnel built for one version of the rule is not the funnel of the next: the
// UI compares rule_version with the campaign's.
func TestFunnel_ReportsTheVersionOfTheRuleItWasBuiltFor(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, funnelRule())
	tableCRM(t, f, map[string]counts{
		"city is İstanbul": {1000, 800, 900, 750}, "city is İstanbul | added to cart in the last 30 days": {300, 250, 280, 240},
		"city is İstanbul | added to cart in the last 30 days | no purchase in the last 30 days": {120, 100, 110, 95},
		"added to cart in the last 30 days | no purchase in the last 30 days":                    {900, 700, 800, 650},
		"city is İstanbul | no purchase in the last 30 days":                                     {600, 500, 550, 470},
	})
	f.approveInStore(c.ID) // any status change bumps the version

	got := decode[funnelJSON](t, f.do(http.MethodGet, funnelPath(c), nil))

	if now := f.campaign(c.ID); got.RuleVersion != now.Version || now.Version == c.Version {
		t.Errorf("rule_version = %d, campaign version now %d (was %d)", got.RuleVersion, now.Version, c.Version)
	}
}

func TestFunnel_NothingItLogsNamesACustomerOrAWord(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, funnelRule())
	f.crm.script(func(segment.Rule) (crmclient.Count, error) { return crmclient.Count{}, errors.New("boom") })

	f.do(http.MethodGet, funnelPath(c), nil)

	for _, private := range []string{"İstanbul", "cart", "purchase", c.Brief} {
		if strings.Contains(f.logs.String(), private) {
			t.Errorf("the logs carry %q:\n%s", private, f.logs)
		}
	}
}

func TestFunnel_RequiresASessionAndIsNotCached(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, funnelRule())

	wantProblem(t, f.anonymous(http.MethodGet, funnelPath(c), nil), http.StatusUnauthorized, "unauthenticated")
	if cc := f.do(http.MethodGet, funnelPath(c), nil).Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

func TestFunnel_ItsLatencyIsRecordedByResult(t *testing.T) {
	f := newFixture(t, withCustomers(5000))
	c := f.seedWithRule(1, funnelRule())

	f.do(http.MethodGet, funnelPath(c), nil)
	f.crm.script(func(segment.Rule) (crmclient.Count, error) { return crmclient.Count{}, errors.New("boom") })
	f.do(http.MethodGet, funnelPath(c), nil)

	for result, want := range map[string]float64{"ok": 1, "unavailable": 1} {
		if n := metric(t, f, "campaign_api_funnel_duration_seconds", map[string]string{"result": result}); n != want {
			t.Errorf("funnel duration observations{result=%s} = %v, want %v", result, n, want)
		}
	}
}
