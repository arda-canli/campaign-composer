package sender_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
)

// The outage breaker (D-022). A service that is down does not refuse
// connections on a shared network, it lets them hang; the requests waiting in
// connect arrive together on its return. The client now gives up on a connect
// in 300 ms and says "not sent". The sender answers with a pause of the whole
// channel, escalating, and a single probe after it.

const (
	sms   = domain.ChannelSMS
	email = domain.ChannelEmail
)

// breakerFixture is a fixture whose pacer is fp.
func breakerFixture(t *testing.T, fp *fakePacer) *fixture {
	t.Helper()
	f := newFixture(t)
	f.worker = f.build(func(_ *fixture, o *sender.Options) { o.Pacer = fp })
	return f
}

func asSnooze(t *testing.T, err error) *river.JobSnoozeError {
	t.Helper()
	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) {
		t.Fatalf("Work = %v, want a snooze", err)
	}
	return snooze
}

func (f *fixture) notSentCount(ch domain.Channel) float64 {
	f.t.Helper()
	return metric(f.t, f.reg, "sender_not_sent_total", map[string]string{"channel": string(ch)})
}

// notSents is n failed dials followed by acceptances, then one more failed dial.
func notSents(n int) []step {
	steps := make([]step, 0, n+2)
	for range n {
		steps = append(steps, step{kind: notSent})
	}
	return append(steps, step{kind: accept}, step{kind: notSent})
}

// Acceptance #5 (T18): not-sent results escalate the pause 1 s, 2 s, 4 s, 8 s up
// to 10 s, never fail the job, and never use up one of River's attempts.
func TestWork_NotSentPausesTheChannelWithEscalatingBackoffAndNeverUsesAnAttempt(t *testing.T) {
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	f.sms.plan = newFakeProvider("x", notSents(6)...).plan
	m := f.queued(1, sms)

	wantPauses := []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 10 * time.Second, 10 * time.Second}
	for i, want := range wantPauses {
		// River's last attempt: a failure here would end the job for good.
		snooze := asSnooze(t, f.work(m, 6))

		if snooze.Duration < want || snooze.Duration > 2*want {
			t.Errorf("run %d: snooze = %s, want the pause %s plus up to 50%% jitter", i+1, snooze.Duration, want)
		}
		got := f.get(m.ID)
		if got.State != domain.StateQueued || got.Attempts != i+1 {
			t.Fatalf("run %d: message is %s with %d attempts, want queued with %d: not sent is not a failure", i+1, got.State, got.Attempts, i+1)
		}
	}

	var wantCalls []pause
	for _, d := range wantPauses {
		wantCalls = append(wantCalls, pause{channel: sms, d: d})
	}
	if diff := cmp.Diff(wantCalls, fp.pausesSeen(), cmp.AllowUnexported(pause{})); diff != "" {
		t.Errorf("pauses (-want +got):\n%s", diff)
	}
	if got := f.notSentCount(sms); got != 6 {
		t.Errorf("sender_not_sent_total{sms} = %v, want 6", got)
	}
	if got := f.jobs(sms, "not_sent"); got != 6 {
		t.Errorf(`sender_jobs_total{sms,not_sent} = %v, want 6`, got)
	}
	if got := f.notSentCount(email); got != 0 {
		t.Errorf("sender_not_sent_total{email} = %v, want 0", got)
	}

	// The first success closes the breaker: the next failure starts over.
	if err := f.work(m, 1); err != nil {
		t.Fatalf("Work after the outage: %v", err)
	}
	m2 := f.queued(2, sms)
	_ = asSnooze(t, f.work(m2, 1))
	if got := fp.pausesSeen(); len(got) != 7 || got[6].d != time.Second {
		t.Errorf("pauses = %+v, want the seventh back at 1s: the success reset the escalation", got)
	}
}

// Every call that did not go out is an attempt row: tried, and not sent. The
// row and the counter agree (T16).
func TestWork_ANotSentCallIsRecordedAsAnAttemptThatWasNotSent(t *testing.T) {
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	f.sms.plan = newFakeProvider("x", step{kind: notSent}, step{kind: accept}).plan
	m := f.queued(1, sms)
	f.callTakes(f.sms, 280*time.Millisecond)

	_ = asSnooze(t, f.work(m, 1))
	if err := f.work(m, 1); err != nil {
		t.Fatalf("second Work: %v", err)
	}

	got := f.attempts(m)
	if len(got) != 2 {
		t.Fatalf("attempt rows = %+v, want 2", got)
	}
	want := attemptRecord(1, domain.AttemptNetwork, domain.AttemptCodeNotSent, 280*time.Millisecond)
	if diff := cmp.Diff(want, got[0]); diff != "" {
		t.Errorf("first attempt (-want +got):\n%s", diff)
	}
	if n := f.get(m.ID).Attempts; n != len(got) {
		t.Errorf("messages.attempts = %d, attempt rows = %d: they must agree", n, len(got))
	}
}

func attemptRecord(n int, out domain.AttemptOutcome, code string, took time.Duration) domain.Attempt {
	return domain.Attempt{Number: n, Outcome: out, ErrorCode: code, StartedAt: epoch, Duration: took}
}

// The other channel has its own breaker and its own pause.
func TestWork_ANotSentOnOneChannelLeavesTheOtherAlone(t *testing.T) {
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	f.sms.plan = newFakeProvider("x", step{kind: notSent}).plan
	_ = asSnooze(t, f.work(f.queued(1, sms), 1))

	em := f.queued(1, email)
	if err := f.work(em, 1); err != nil {
		t.Fatalf("email Work: %v", err)
	}

	if f.email.callCount() != 1 {
		t.Errorf("email calls = %d, want 1: an sms outage does not stop email", f.email.callCount())
	}
	for _, p := range fp.pausesSeen() {
		if p.channel != sms {
			t.Errorf("pause on %s, want only sms", p.channel)
		}
	}
	if got := f.get(em.ID).State; got != domain.StateAccepted {
		t.Errorf("email message state = %s, want accepted", got)
	}
}

// The half-open probe: while the channel is in breaker state, one request per
// process may try; the others snooze without calling the service or taking a slot.
func TestWork_AfterANotSentExactlyOneRequestProbesAndTheOthersWait(t *testing.T) {
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	f.sms.plan = newFakeProvider("x", step{kind: notSent}).plan
	m1, m2, m3 := f.queued(1, sms), f.queued(2, sms), f.queued(3, sms)
	_ = asSnooze(t, f.work(m1, 1)) // opens the breaker

	entered, release := make(chan struct{}), make(chan struct{})
	f.sms.onSend = func(_ context.Context, key string) {
		if key == m2.ID.String() {
			close(entered)
			<-release
		}
	}
	probe := make(chan error, 1)
	go func() { probe <- f.work(m2, 1) }()
	<-entered

	waitsBefore := fp.calls()
	denied := asSnooze(t, f.work(m3, 1))

	if denied.Duration < time.Second {
		t.Errorf("a denied request snoozes %s, want at least 1s", denied.Duration)
	}
	if got := f.sms.callCount(); got != 2 {
		t.Errorf("service calls = %d, want 2 (the first failure and the probe): the third request must not try", got)
	}
	if got := fp.calls(); got != waitsBefore {
		t.Errorf("a denied request asked the pacer for a slot (%d -> %d waits): that slot would be burned", waitsBefore, got)
	}
	if got := f.get(m3.ID); got.State != domain.StateQueued || got.Attempts != 0 {
		t.Errorf("denied message is %s with %d attempts, want untouched", got.State, got.Attempts)
	}
	if got := f.jobs(sms, "snoozed_breaker"); got != 1 {
		t.Errorf("sender_jobs_total{sms,snoozed_breaker} = %v, want 1", got)
	}

	close(release)
	if err := <-probe; err != nil {
		t.Fatalf("probe Work: %v", err)
	}
	// The probe's success closed the breaker: the request that was held back
	// goes through now, without waiting to be a probe.
	if err := f.work(m3, 1); err != nil {
		t.Fatalf("Work after the probe succeeded: %v", err)
	}
	if got := f.get(m3.ID).State; got != domain.StateAccepted {
		t.Errorf("state = %s, want accepted", got)
	}
}

// A probe that fails again keeps the channel closed, doubling the pause, and
// frees the probe slot for the next try.
func TestWork_AProbeThatFailsAgainDoublesThePauseAndFreesTheProbe(t *testing.T) {
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	f.sms.plan = newFakeProvider("x", step{kind: notSent}, step{kind: notSent}, step{kind: accept}).plan
	m1, m2 := f.queued(1, sms), f.queued(2, sms)

	_ = asSnooze(t, f.work(m1, 1))
	_ = asSnooze(t, f.work(m2, 1)) // the probe fails
	if err := f.work(m1, 1); err != nil {
		t.Fatalf("next probe: %v", err)
	}

	got := fp.pausesSeen()
	if len(got) != 2 || got[0].d != time.Second || got[1].d != 2*time.Second {
		t.Errorf("pauses = %+v, want 1s then 2s", got)
	}
}

// A request that claimed the probe and then did not send (the pacer said wait)
// must give the probe back, or the channel would never recover.
func TestWork_AProbeThatIsHeldByThePacerGivesTheProbeBack(t *testing.T) {
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	f.sms.plan = newFakeProvider("x", step{kind: notSent}).plan
	m1, m2, m3 := f.queued(1, sms), f.queued(2, sms), f.queued(3, sms)
	_ = asSnooze(t, f.work(m1, 1))

	fp.script = []waitAnswer{{snooze: 500 * time.Millisecond}}
	_ = asSnooze(t, f.work(m2, 1)) // claims the probe, then the pacer says wait
	if got := f.sms.callCount(); got != 1 {
		t.Fatalf("service calls = %d, want 1", got)
	}

	if err := f.work(m3, 1); err != nil {
		t.Fatalf("Work: %v: the probe was not given back", err)
	}
	if got := f.sms.callCount(); got != 2 {
		t.Errorf("service calls = %d, want 2", got)
	}
}

// When the channel is healthy, a burst of requests that all fail at once is one
// outage, not many: the pause escalates once, not once per request.
func TestWork_RequestsThatFailTogetherAreOneOutage(t *testing.T) {
	const n = 4
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	f.sms.plan = func(int, string) step { return step{kind: notSent} }

	var inside atomic.Int32
	all := make(chan struct{})
	f.sms.onSend = func(context.Context, string) {
		if inside.Add(1) == n {
			close(all)
		}
		<-all
	}
	msgs := make([]domain.Message, n)
	for i := range msgs {
		msgs[i] = f.queued(i+1, sms)
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range msgs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f.work(msgs[i], 1)
		}()
	}
	wg.Wait()

	for i, err := range errs {
		_ = asSnooze(t, err)
		if got := f.get(msgs[i].ID).State; got != domain.StateQueued {
			t.Errorf("message %d is %s, want queued", i, got)
		}
	}
	pauses := fp.pausesSeen()
	if len(pauses) != n {
		t.Fatalf("pauses = %+v, want %d", pauses, n)
	}
	for _, p := range pauses {
		if p.d != time.Second {
			t.Errorf("pause of %s: %d requests that failed in the same instant escalated the pause as if they were consecutive probes, want 1s", p.d, n)
		}
	}
}

// A shutdown mid-dial is not an outage.
func TestWork_ACancelledSendDoesNotOpenTheBreaker(t *testing.T) {
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	m := f.queued(1, sms)
	f.worker = f.build(func(_ *fixture, o *sender.Options) {
		o.Pacer = fp
		o.Senders[domain.ChannelSMS] = &errSender{err: context.Canceled}
	})

	if err := f.work(m, 1); err == nil {
		t.Fatal("Work = nil, want the error River retries")
	}

	if got := len(fp.pausesSeen()); got != 0 {
		t.Errorf("pauses = %d, want 0", got)
	}
}

func (f *fixture) breakerPauses(ch domain.Channel) float64 {
	f.t.Helper()
	return metric(f.t, f.reg, "sender_breaker_pauses_total", map[string]string{"channel": string(ch)})
}

// F4 of the load proof: the breaker's pause is not a 429 pause, so
// sender_channel_paused_total never moved during an outage. Its own counter
// moves once per pause the breaker records, on the channel it paused only.
func TestWork_TheBreakerCountsEveryPauseItRecords(t *testing.T) {
	fp := &fakePacer{}
	f := breakerFixture(t, fp)
	f.sms.plan = newFakeProvider("x", notSents(3)...).plan
	m := f.queued(1, sms)

	for i := range 3 {
		_ = asSnooze(t, f.work(m, 6))
		if got := f.breakerPauses(sms); got != float64(i+1) {
			t.Errorf("after %d not-sent calls sender_breaker_pauses_total{sms} = %v, want %d", i+1, got, i+1)
		}
	}
	if got := f.breakerPauses(email); got != 0 {
		t.Errorf("sender_breaker_pauses_total{email} = %v, want 0", got)
	}
	if got := metric(t, f.reg, "sender_channel_paused_total", map[string]string{"channel": "sms"}); got != 0 {
		t.Errorf("sender_channel_paused_total{sms} = %v, want 0: it counts 429 pauses only", got)
	}
}

// A pause the pacer could not record is not counted, as for the 429 counter:
// the number is what was actually in force.
func TestWork_AnUnrecordedBreakerPauseIsNotCounted(t *testing.T) {
	fp := &fakePacer{pauseErr: errors.New("throttle table unreachable")}
	f := breakerFixture(t, fp)
	f.sms.plan = newFakeProvider("x", notSents(1)...).plan
	m := f.queued(1, sms)

	_ = asSnooze(t, f.work(m, 6))

	if got := f.notSentCount(sms); got != 1 {
		t.Fatalf("sender_not_sent_total{sms} = %v, want 1", got)
	}
	if got := f.breakerPauses(sms); got != 0 {
		t.Errorf("sender_breaker_pauses_total{sms} = %v, want 0: the pause was not recorded", got)
	}
}
