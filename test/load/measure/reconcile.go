package measure

import (
	"slices"
	"sort"
)

// AppMessage is a message as the campaign database ended up with it, keyed by
// its recipient address.
type AppMessage struct{ Key, State, Code string }

// ProviderRow is a message as the messaging service stored it, keyed by its
// recipient.
type ProviderRow struct{ Key string }

// ReconcileReport compares the two records of one campaign on one channel.
type ReconcileReport struct {
	// Matched is the messages both sides agree were sent.
	Matched int `json:"matched"`
	// Orphans are recipients the provider has and the campaign never queued.
	Orphans []string `json:"orphans,omitempty"`
	// Phantoms are messages the app calls sent (accepted, delivered or
	// undelivered) that the provider has no record of.
	Phantoms []string `json:"phantoms,omitempty"`
	// Duplicates are recipients with more than one provider row: S2 broken.
	Duplicates []string `json:"duplicates,omitempty"`
	// RowButNotSent counts messages the provider has but the app does not say
	// were sent, by "state/code": the ack-lost edges.
	RowButNotSent map[string]int `json:"row_but_not_sent"`
}

// OK is true when the two records agree. RowButNotSent is deliberately not a
// failure: it is the documented ack-lost edge, reported by its count. An empty
// comparison is not OK.
func (r ReconcileReport) OK() bool {
	return r.Matched+len(r.RowButNotSent) > 0 && len(r.Orphans) == 0 && len(r.Phantoms) == 0 && len(r.Duplicates) == 0
}

// Reconcile checks that every provider row belongs to a message of the
// campaign, that every message the app calls sent has a provider row, and that
// no recipient has two rows. It makes "the provider's number equals the app's"
// an exact statement about each recipient instead of two totals that could
// agree by accident, and it cannot pass on the wrong campaign id.
func Reconcile(app []AppMessage, rows []ProviderRow) ReconcileReport {
	r := ReconcileReport{RowButNotSent: map[string]int{}}
	perKey := map[string]int{}
	for _, row := range rows {
		perKey[row.Key]++
	}
	inApp := make(map[string]bool, len(app))
	for _, m := range app {
		inApp[m.Key] = true
		n := perKey[m.Key]
		switch {
		case n == 0 && sentState(m.State):
			r.Phantoms = append(r.Phantoms, m.Key)
		case n == 0:
			// Not sent, not recorded: nothing to compare.
		case n > 1:
			r.Duplicates = append(r.Duplicates, m.Key)
		case sentState(m.State):
			r.Matched++
		default:
			label := m.State
			if m.Code != "" {
				label += "/" + m.Code
			}
			r.RowButNotSent[label]++
		}
	}
	for key, n := range perKey {
		if !inApp[key] {
			r.Orphans = append(r.Orphans, key)
		} else if n > 1 && !slices.Contains(r.Duplicates, key) {
			r.Duplicates = append(r.Duplicates, key)
		}
	}
	sort.Strings(r.Orphans)
	sort.Strings(r.Phantoms)
	sort.Strings(r.Duplicates)
	return r
}
