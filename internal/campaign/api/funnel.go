package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// maxFunnelCalls bounds the counts at the CRM at once. A rule of ten conditions
// is 19 counts, each a scan of the customer table on the CRM's side; four at a
// time keeps the funnel fast without letting one page view occupy the CRM.
const maxFunnelCalls = 4

// allCustomers is the label of the funnel's first step: nobody is left out yet.
const allCustomers = "All customers"

// funnelCounts is one point of the funnel. sms, email and both are nil where the
// CRM was not asked: it cannot count an empty rule, so "everyone" has a total
// only.
type funnelCounts struct {
	total            int
	sms, email, both *int
}

// funnelResult holds the counts of a rule: steps[0] is every customer and
// steps[i] the audience after the first i conditions; without[j] is the
// audience of the rule with condition j left out.
type funnelResult struct {
	steps   []funnelCounts
	without []funnelCounts
}

// computeFunnel counts the rule's prefixes and its leave-one-outs: 2n-1
// distinct counts for n conditions, because the full rule is both the last step
// and the base of nothing else, and leaving out the last condition is the
// prefix before it. Any count failing fails the whole call, and nothing partial
// is returned: a funnel with a hole misleads more than none.
//
// At most maxFunnelCalls counts run at once. The work runs in its own goroutine
// so that a counter which ignores ctx cannot hold the caller past its deadline;
// such a goroutine ends when its call does.
func computeFunnel(ctx context.Context, counter Counter, rule segment.Rule, customers int) (funnelResult, error) {
	n := len(rule.Conditions)
	steps := make([]funnelCounts, n+1)
	steps[0] = funnelCounts{total: customers}
	without := make([]funnelCounts, n)

	type job struct {
		rule segment.Rule
		dst  *funnelCounts
	}
	jobs := make([]job, 0, 2*n-1)
	for i := 1; i <= n; i++ {
		jobs = append(jobs, job{segment.Rule{Conditions: slices.Clone(rule.Conditions[:i])}, &steps[i]})
	}
	for j := range n - 1 {
		jobs = append(jobs, job{segment.Rule{Conditions: slices.Concat(rule.Conditions[:j], rule.Conditions[j+1:])}, &without[j]})
	}

	done := make(chan error, 1)
	go func() {
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(maxFunnelCalls)
		for _, j := range jobs {
			// Once one count has failed there is no funnel to build: stop asking.
			if gctx.Err() != nil {
				break
			}
			g.Go(func() error {
				got, err := counter.Count(gctx, j.rule)
				if err != nil {
					return err
				}
				*j.dst = funnelCounts{total: got.Total, sms: &got.SMS, email: &got.Email, both: &got.Both}
				return nil
			})
		}
		done <- g.Wait()
	}()

	select {
	case err := <-done:
		if err != nil {
			return funnelResult{}, err
		}
	case <-ctx.Done():
		return funnelResult{}, ctx.Err()
	}

	// Without the only condition there is nothing left to match: everyone.
	// Without the last of several is the step before it, counted once above.
	if n == 1 {
		without[0] = steps[0]
	} else {
		without[n-1] = steps[n-1]
	}
	return funnelResult{steps: steps, without: without}, nil
}

// narrowest is the index of the condition that removed the largest share of the
// audience that reached it, or -1 when there is no condition. A tie goes to the
// earliest. Shares are compared as fractions of whole numbers, not as floats,
// so two equal shares of different sizes are equal; a step with nobody left to
// remove has a share of zero.
func narrowest(steps []funnelCounts) int {
	best := -1
	var bestRemoved, bestBefore int64
	for i := 1; i < len(steps); i++ {
		before, after := int64(steps[i-1].total), int64(steps[i].total)
		removed := before - after
		if before <= 0 {
			removed, before = 0, 1
		}
		// removed/before > bestRemoved/bestBefore, without dividing.
		if best < 0 || removed*bestBefore > bestRemoved*before {
			best, bestRemoved, bestBefore = i-1, removed, before
		}
	}
	return best
}

type stepView struct {
	Label string `json:"label"`
	Total int    `json:"total"`
	SMS   *int   `json:"sms"`
	Email *int   `json:"email"`
	// Both is how many consented to both channels, null where the CRM was not
	// asked (everyone). The without entries do not carry it: the screens read
	// the overlap of the audience, not of its leave-one-outs.
	Both *int `json:"both"`
}

type withoutView struct {
	Index int    `json:"index"`
	Label string `json:"label"`
	Total int    `json:"total"`
	SMS   *int   `json:"sms"`
	Email *int   `json:"email"`
}

type funnelView struct {
	// RuleVersion is the campaign's version the funnel was built for, so the UI
	// can tell a stale funnel from a fresh one.
	RuleVersion int           `json:"rule_version"`
	Customers   int           `json:"customers"`
	Steps       []stepView    `json:"steps"`
	Without     []withoutView `json:"without"`
	// Narrowest is the index of the condition that removes the largest share
	// of those before it, in the rule's own numbering (the same as
	// without[].index); steps[narrowest+1] is the step it makes. Null with no
	// condition.
	Narrowest *int `json:"narrowest"`
}

// funnel answers where the audience narrows: the counts after each condition
// in turn, and, order-independent, what the audience would be without each one.
// The numbers are the CRM's, counted for the campaign's stored rule.
func (a *API) funnel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	c, err := a.store.GetCampaign(r.Context(), id)
	if err != nil {
		a.storeFailure(w, r, "funnel", "campaign", err)
		return
	}
	if c.Rule == nil || len(c.Rule.Conditions) == 0 {
		problem(w, r, http.StatusConflict, CodeConflict, "this campaign has no audience yet: write a brief or add a condition first")
		return
	}
	if a.customers == nil {
		problem(w, r, http.StatusServiceUnavailable, CodeUnavailable, "the audience service could not answer; try again in a moment")
		return
	}

	started := a.clock.Now()
	ctx, cancel := context.WithTimeout(r.Context(), a.funnelTime)
	defer cancel()
	view, err := a.buildFunnel(ctx, c.Version, *c.Rule)
	if err != nil {
		a.metrics.funnelDone(resultUnavailable, a.clock.Now().Sub(started))
		a.crmUnavailable(w, r, "funnel", err)
		return
	}
	a.metrics.funnelDone(resultOK, a.clock.Now().Sub(started))
	httpx.WriteJSON(w, http.StatusOK, view)
}

func (a *API) buildFunnel(ctx context.Context, version int, rule segment.Rule) (funnelView, error) {
	customers, err := a.customers(ctx)
	if err != nil {
		return funnelView{}, fmt.Errorf("count customers: %w", err)
	}
	res, err := computeFunnel(ctx, a.crm, rule, customers)
	if err != nil {
		return funnelView{}, fmt.Errorf("count the funnel: %w", err)
	}
	return newFunnelView(version, customers, rule, res), nil
}

func newFunnelView(version, customers int, rule segment.Rule, res funnelResult) funnelView {
	v := funnelView{RuleVersion: version, Customers: customers, Steps: make([]stepView, len(res.steps)), Without: make([]withoutView, len(res.without))}
	for i, s := range res.steps {
		label := allCustomers
		if i > 0 {
			label = conditionLabel(rule.Conditions[i-1])
		}
		v.Steps[i] = stepView{Label: label, Total: s.total, SMS: s.sms, Email: s.email, Both: s.both}
	}
	for j, s := range res.without {
		v.Without[j] = withoutView{Index: j, Label: conditionLabel(rule.Conditions[j]), Total: s.total, SMS: s.sms, Email: s.email}
	}
	if i := narrowest(res.steps); i >= 0 {
		v.Narrowest = &i
	}
	return v
}

// conditionLabel is the condition's wording as the start of a sentence: the
// same text rule_description is made of, with a capital first letter.
func conditionLabel(c segment.Condition) string {
	text := segment.DescribeCondition(c)
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}
