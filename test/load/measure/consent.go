package measure

import (
	"slices"
	"time"
)

// Verdict is what became of one customer whose consent was withdrawn while
// their message was still waiting to be sent.
type Verdict string

const (
	// SkippedClean means the app skipped the message for consent and the provider
	// never saw it. The goal.
	SkippedClean Verdict = "skipped_clean"
	// SentBefore means the provider stamped the message at or before the
	// withdrawal. Legitimate: consent held when it was sent.
	SentBefore Verdict = "sent_before_withdrawal"
	// SentWithinG means the provider stamped it after the withdrawal but within the grace G, the
	// time a message can legitimately be in flight between its consent check
	// and the provider stamping it.
	SentWithinG Verdict = "sent_within_g_after_withdrawal"
	// AckLostEdge means the provider has the message from before the withdrawal,
	// but the app says skipped or failed: an attempt whose acknowledgement was
	// lost, followed by the withdrawal, then a retry that saw no consent. Known
	// and documented (sender/run.go); nobody is messaged twice and the send was
	// legitimate. Counted, not failed.
	AckLostEdge Verdict = "ack_lost_edge"
	// Violation means the provider stamped the message later than the withdrawal
	// plus G. The one outcome that means A2 was broken.
	Violation Verdict = "violation"
	// Unfinished means the message has no final state.
	Unfinished Verdict = "unfinished"
	// OtherNoRow means nothing was sent and the app failed or skipped it for a
	// reason that is not consent. Not a consent breach, but listed.
	OtherNoRow Verdict = "other_no_row"
	// AppSentNoRow means the app says the message was sent, the provider has no row.
	AppSentNoRow Verdict = "app_sent_no_row"
	// DuplicateRow means more than one provider row for the recipient (S2).
	DuplicateRow Verdict = "duplicate_row"
)

// Subject is one customer on one channel whose consent was withdrawn at TRev.
type Subject struct {
	Key  string    // identifies the subject in a report
	TRev time.Time // when the CRM recorded the withdrawal
	// State and Code are the app's final state and error code of the message.
	State, Code string
	// Sent holds the provider's acceptance times for the recipient: none when
	// the provider never saw it.
	Sent []time.Time
}

// ConsentReport is the outcome of CheckConsent.
type ConsentReport struct {
	Total  int             `json:"total"`
	Counts map[Verdict]int `json:"counts"`
	// MaxLag is the longest a message was stamped after the withdrawal,
	// violations included, so a failing report shows how bad it was.
	MaxLag time.Duration `json:"max_lag_ns"`
	// Offenders are the keys of the subjects whose verdict fails the check.
	Offenders []string `json:"offenders,omitempty"`
}

// OK is true when every subject has an acceptable verdict. A report over no
// subjects is not OK: it would prove nothing.
func (r ConsentReport) OK() bool { return r.Total > 0 && len(r.Offenders) == 0 }

func sentState(state string) bool {
	return state == "accepted" || state == "delivered" || state == "undelivered"
}

// CheckConsent gives every subject one verdict. g is how long after the
// withdrawal a send may still legitimately reach the provider.
func CheckConsent(subjects []Subject, g time.Duration) ConsentReport {
	r := ConsentReport{Total: len(subjects), Counts: map[Verdict]int{}}
	for _, s := range subjects {
		v := verdictOf(s, g)
		r.Counts[v]++
		switch v {
		case Violation, Unfinished, AppSentNoRow, DuplicateRow:
			r.Offenders = append(r.Offenders, s.Key)
		}
		for _, at := range s.Sent {
			r.MaxLag = max(r.MaxLag, at.Sub(s.TRev))
		}
	}
	return r
}

func verdictOf(s Subject, g time.Duration) Verdict {
	if s.State == "queued" || s.State == "sending" {
		return Unfinished
	}
	switch len(s.Sent) {
	case 0:
		switch {
		case s.State == "skipped" && s.Code == "consent_revoked":
			return SkippedClean
		case sentState(s.State):
			return AppSentNoRow
		default:
			return OtherNoRow
		}
	case 1:
		lag := s.Sent[0].Sub(s.TRev)
		switch {
		case lag > g:
			return Violation
		case !sentState(s.State):
			// The provider has it but the app does not say sent.
			return AckLostEdge
		case lag <= 0:
			return SentBefore
		default:
			return SentWithinG
		}
	default:
		return DuplicateRow
	}
}

// Unconsented returns, sorted and once each, the keys for which granted says
// no. It is how every provider row is joined to the consent state the audience
// was filtered by.
func Unconsented(keys []string, granted func(string) bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		if !seen[k] && !granted(k) {
			out = append(out, k)
		}
		seen[k] = true
	}
	slices.Sort(out)
	return out
}
