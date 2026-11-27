package sender_test

import (
	"context"
	"hash/fnv"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
)

// seededRand is a goroutine-safe, seeded source for retry.Policy.Rand.
type seededRand struct {
	mu sync.Mutex
	r  *rand.Rand
}

func newSeededRand(seed uint64) *seededRand {
	return &seededRand{r: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

func (s *seededRand) Float64() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.r.Float64()
}

// flaky returns a provider plan that fails the first call for about one key in
// ten, and accepts everything else. Half of those failures are lost acks: the
// provider accepts the message and still answers 503. It is called under the
// provider's lock, so it needs none of its own.
func flaky() (plan func(int, string) step, flakyKeys *[]string) {
	seen := map[string]bool{}
	var keys []string
	return func(_ int, key string) step {
		h := fnv.New32a()
		_, _ = h.Write([]byte(key))
		sum := h.Sum32()
		if sum%10 != 0 || seen[key] {
			return step{kind: accept}
		}
		seen[key] = true
		keys = append(keys, key)
		if (sum/10)%2 == 0 {
			return step{kind: acceptThenUnavailable}
		}
		return step{kind: unavailable}
	}, &keys
}

// Acceptance #14: the worker under a real River client, with a provider that
// fails one first call in ten.
func TestWorker_EndToEndThroughRiver(t *testing.T) {
	const perChannel = 100
	f := newFixture(t)
	if err := queue.Migrate(t.Context(), f.pool, discardLog()); err != nil {
		t.Fatalf("river migrations: %v", err)
	}
	smsPlan, smsFlaky := flaky()
	emailPlan, emailFlaky := flaky()
	f.sms.plan, f.email.plan = smsPlan, emailPlan
	// The worker's clock is the real one here: River compares the retry time
	// the worker returns with its own, and a fake clock in the past would be
	// ignored in favour of River's default (seconds). A 1 to 5 ms policy keeps
	// the retries quick without waiting on anything.
	f.worker = f.build(func(_ *fixture, o *sender.Options) {
		o.Clock = clock.Real{}
		o.Retry = retry.Policy{Base: time.Millisecond, Multiplier: 2, Max: 5 * time.Millisecond, Jitter: retry.FullJitter, Rand: newSeededRand(7).Float64}
	})

	workers := queue.NewWorkers()
	river.AddWorker(workers, f.worker)
	client, err := queue.NewClient(f.pool, queue.Options{Role: queue.RoleWorker, SMSWorkers: 10, EmailWorkers: 10, Workers: workers}, discardLog())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	events, cancelSub := client.Subscribe(river.EventKindJobCompleted, river.EventKindJobFailed, river.EventKindJobCancelled)
	defer cancelSub()
	if err := client.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 15*time.Second)
		defer cancel()
		if err := client.StopAndCancel(ctx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})

	var msgs []domain.Message
	var params []river.InsertManyParams
	for i := range perChannel {
		for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
			m := f.message(i+1, ch, domain.StateQueued, map[string]string{"first_name": "Elif"})
			msgs = append(msgs, m)
			params = append(params, river.InsertManyParams{Args: queue.SendArgs{MessageID: m.ID, Channel: ch}})
		}
	}
	err = f.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if _, err := f.store.InsertMessages(t.Context(), tx, msgs); err != nil {
			return err
		}
		_, err := client.InsertManyTx(t.Context(), tx, params)
		return err
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	// No sleeping: River tells us when each job is done.
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	completed, failedRuns := 0, 0
	for completed < len(msgs) {
		select {
		case ev := <-events:
			switch ev.Kind {
			case river.EventKindJobCompleted:
				completed++
			case river.EventKindJobFailed:
				if ev.Job.State == rivertype.JobStateDiscarded {
					t.Fatalf("job %d was discarded: %+v", ev.Job.ID, ev.Job.Errors)
				}
				failedRuns++
			case river.EventKindJobCancelled:
				t.Fatalf("job %d was cancelled: %+v", ev.Job.ID, ev.Job.Errors)
			}
		case <-ctx.Done():
			t.Fatalf("only %d of %d jobs completed (%d failed runs)", completed, len(msgs), failedRuns)
		}
	}

	counts, err := f.store.CountsByState(t.Context(), f.campaign.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		if got := counts[ch][domain.StateAccepted]; got != perChannel {
			t.Errorf("%s: accepted = %d, want %d (counts %v)", ch, got, perChannel, counts[ch])
		}
	}
	for _, m := range msgs {
		if n := f.provider(m.Channel).acceptancesOf(m.ID.String()); n != 1 {
			t.Errorf("message %s was accepted %d times by the provider, want exactly 1", m.ID, n)
		}
	}
	if len(*smsFlaky)+len(*emailFlaky) == 0 {
		t.Fatal("the fault injection never fired; the test proves nothing")
	}
	if failedRuns != len(*smsFlaky)+len(*emailFlaky) {
		t.Errorf("failed runs = %d, want one per flaky message (%d)", failedRuns, len(*smsFlaky)+len(*emailFlaky))
	}
	if got, want := f.sms.callCount()+f.email.callCount(), len(msgs)+failedRuns; got != want {
		t.Errorf("provider calls = %d, want %d: one per message plus one retry per failure", got, want)
	}
	t.Logf("%d messages, %d flaky first calls, %d provider calls", len(msgs), failedRuns, f.sms.callCount()+f.email.callCount())
}
