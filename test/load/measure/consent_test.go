package measure

import (
	"slices"
	"testing"
	"time"
)

// g is the grace the harness uses: the consent batch window (20 ms), the
// pacer's horizon (500 ms) and some tolerance, between a send's consent check
// and the provider stamping it.
const g = 600 * time.Millisecond

func subject(key, state, code string, tRev time.Time, sent ...time.Time) Subject {
	return Subject{Key: key, TRev: tRev, State: state, Code: code, Sent: sent}
}

func TestCheckConsent_Verdicts(t *testing.T) {
	rev := ms(10_000)
	tests := []struct {
		name string
		s    Subject
		want Verdict
		ok   bool // is this verdict acceptable (not a violation)
	}{
		{"skipped for consent, nothing sent", subject("a", "skipped", "consent_revoked", rev), SkippedClean, true},
		{"sent well before the withdrawal", subject("a", "delivered", "", rev, ms(5_000)), SentBefore, true},
		{"sent at the very moment of the withdrawal", subject("a", "accepted", "", rev, rev), SentBefore, true},
		{"sent in flight, 400 ms after", subject("a", "delivered", "", rev, ms(10_400)), SentWithinG, true},
		{"sent exactly G after is still in flight", subject("a", "delivered", "", rev, rev.Add(g)), SentWithinG, true},
		{"sent 1 ms past G is a violation", subject("a", "delivered", "", rev, rev.Add(g+time.Millisecond)), Violation, false},
		{"skipped in the app but the provider has it from before: the known ack-lost edge", subject("a", "skipped", "consent_revoked", rev, ms(9_000)), AckLostEdge, true},
		{"failed in the app but the provider has it from before", subject("a", "failed", "provider_unavailable", rev, ms(9_000)), AckLostEdge, true},
		{"skipped in the app and the provider sent two seconds after", subject("a", "skipped", "consent_revoked", rev, ms(12_000)), Violation, false},
		{"never finished", subject("a", "queued", "", rev), Unfinished, false},
		{"still sending", subject("a", "sending", "", rev), Unfinished, false},
		{"failed for another reason, nothing sent", subject("a", "failed", "too_many_tries", rev), OtherNoRow, true},
		{"the app says delivered but the provider has nothing", subject("a", "delivered", "", rev), AppSentNoRow, false},
		{"the app says accepted but the provider has nothing", subject("a", "accepted", "", rev), AppSentNoRow, false},
		{"two provider rows", subject("a", "delivered", "", rev, ms(1_000), ms(2_000)), DuplicateRow, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := CheckConsent([]Subject{tt.s}, g)
			if rep.Counts[tt.want] != 1 {
				t.Fatalf("verdict counts = %v, want exactly one %q", rep.Counts, tt.want)
			}
			if rep.OK() != tt.ok {
				t.Errorf("OK() = %v, want %v (counts %v)", rep.OK(), tt.ok, rep.Counts)
			}
			if !tt.ok && !slices.Contains(rep.Offenders, "a") {
				t.Errorf("Offenders = %v, want the subject named", rep.Offenders)
			}
			if tt.ok && len(rep.Offenders) != 0 {
				t.Errorf("Offenders = %v, want none", rep.Offenders)
			}
		})
	}
}

func TestCheckConsent_MaxLagIsTheLargestSendAfterTheWithdrawal(t *testing.T) {
	rev := ms(10_000)
	rep := CheckConsent([]Subject{
		subject("a", "delivered", "", rev, ms(10_100)),
		subject("b", "delivered", "", rev, ms(10_450)),
		subject("c", "delivered", "", rev, ms(2_000)), // before: no lag
		subject("d", "skipped", "consent_revoked", rev),
	}, g)
	if rep.MaxLag != 450*time.Millisecond {
		t.Errorf("MaxLag = %v, want 450ms", rep.MaxLag)
	}
	if !rep.OK() {
		t.Errorf("OK() = false for %v", rep.Counts)
	}
}

func TestCheckConsent_MaxLagCountsAViolationToo(t *testing.T) {
	rev := ms(10_000)
	rep := CheckConsent([]Subject{subject("late", "delivered", "", rev, ms(13_000))}, g)
	if rep.MaxLag != 3*time.Second {
		t.Errorf("MaxLag = %v, want 3s: the report must show how bad it was", rep.MaxLag)
	}
}

func TestCheckConsent_EverySubjectGetsOneVerdict(t *testing.T) {
	rev := ms(10_000)
	subs := []Subject{
		subject("a", "skipped", "consent_revoked", rev),
		subject("b", "skipped", "consent_revoked", rev),
		subject("c", "delivered", "", rev, ms(9_000)),
		subject("d", "delivered", "", rev, ms(11_000)),
		subject("e", "queued", "", rev),
	}
	rep := CheckConsent(subs, g)
	total := 0
	for _, n := range rep.Counts {
		total += n
	}
	if total != len(subs) || rep.Total != len(subs) {
		t.Errorf("verdicts sum to %d (Total %d), want %d: %v", total, rep.Total, len(subs), rep.Counts)
	}
	if rep.Counts[SkippedClean] != 2 || rep.Counts[SentBefore] != 1 || rep.Counts[SentWithinG] != 0 || rep.Counts[Unfinished] != 1 {
		t.Errorf("counts = %v", rep.Counts)
	}
}

func TestCheckConsent_NoSubjectsIsNotAPass(t *testing.T) {
	// An empty subject set proves nothing; the harness must not read it as
	// "no violations".
	if CheckConsent(nil, g).OK() {
		t.Error("OK() = true with no subjects: the test would be vacuous")
	}
}

func TestUnconsented(t *testing.T) {
	granted := map[string]bool{"+90500": true, "+90501": true}
	got := Unconsented([]string{"+90500", "+90999", "+90501", "+90888", "+90999"}, func(k string) bool { return granted[k] })
	want := []string{"+90888", "+90999"} // sorted, once each
	if !slices.Equal(got, want) {
		t.Errorf("Unconsented = %v, want %v", got, want)
	}
	if got := Unconsented(nil, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("Unconsented(nil) = %v, want none", got)
	}
}
