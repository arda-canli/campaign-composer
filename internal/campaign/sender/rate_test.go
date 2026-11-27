package sender_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

// widerPool opens a second pool on the database behind pool, with n
// connections, all of them already open.
//
// A cold pool connects lazily, and a connection takes tens of milliseconds
// under the race detector. The first sends of a burst would then be late
// by that much while the rest are on time, and a message that is 100 ms late
// followed by 100 that are not puts 101 inside one second. No pacer headroom
// of a few percent covers a start-up cost, so the measurement starts warm. A
// real deployment gets the same effect from pgxpool's MinConns.
func widerPool(t *testing.T, pool *pgxpool.Pool, n int32) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config().Copy()
	cfg.MaxConns = n
	wide, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open a wider pool: %v", err)
	}
	t.Cleanup(wide.Close)

	conns := make([]*pgxpool.Conn, n)
	var wg sync.WaitGroup
	for i := range conns {
		wg.Go(func() {
			c, err := wide.Acquire(t.Context())
			if err != nil {
				t.Errorf("warm the pool: %v", err)
				return
			}
			conns[i] = c
		})
	}
	wg.Wait()
	for _, c := range conns {
		if c != nil {
			c.Release()
		}
	}
	return wide
}

// maxInSecond is the most arrivals inside any window of one second that opens
// at an arrival. at must be sorted.
func maxInSecond(at []time.Time) int {
	most, lo := 0, 0
	for hi := range at {
		for at[hi].Sub(at[lo]) > time.Second {
			lo++
		}
		most = max(most, hi-lo+1)
	}
	return most
}

// rateRun is what one end-to-end run through River measured.
type rateRun struct {
	f    *fixture
	msgs []domain.Message
}

// runThroughRiver sends perChannel messages on each channel through a real
// River client, the sender, and the pacer newPacer builds, against fake providers that stamp every
// call with the real clock. It returns once River has completed every job.
func runThroughRiver(t *testing.T, newPacer func(pool *pgxpool.Pool, reg prometheus.Registerer) sender.Pacer, perChannel int) rateRun {
	t.Helper()
	f := newFixture(t)
	if err := queue.Migrate(t.Context(), f.pool, discardLog()); err != nil {
		t.Fatalf("river migrations: %v", err)
	}
	// The fixture's pool (8 connections) is for tests that run one job at a
	// time. With 100 workers, a worker that has just woken for its slot would
	// queue for a connection, which is exactly the send delay the pacer's
	// headroom is there to absorb, not to be spent on.
	pool := widerPool(t, f.pool, 48)
	// The worker's clock is the real one: River compares the retry time the
	// worker returns with its own.
	f.worker = f.build(func(_ *fixture, o *sender.Options) {
		o.Clock = clock.Real{}
		o.Store = store.New(pool, clock.Real{})
		o.Pacer = newPacer(pool, prometheus.NewRegistry())
	})
	workers := queue.NewWorkers()
	river.AddWorker(workers, f.worker)
	// 50 workers per queue as in production: about rate x (horizon + a job's
	// own time), so a fetched job nearly always gets a slot.
	client, err := queue.NewClient(pool, queue.Options{Role: queue.RoleWorker, SMSWorkers: 50, EmailWorkers: 50, Workers: workers}, discardLog())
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

	run := rateRun{f: f}
	var params []river.InsertManyParams
	for i := range perChannel {
		for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
			m := f.message(i+1, ch, domain.StateQueued, map[string]string{"first_name": "Elif"})
			run.msgs = append(run.msgs, m)
			params = append(params, river.InsertManyParams{Args: queue.SendArgs{MessageID: m.ID, Channel: ch}})
		}
	}
	err = f.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if _, err := f.store.InsertMessages(t.Context(), tx, run.msgs); err != nil {
			return err
		}
		_, err := client.InsertManyTx(t.Context(), tx, params)
		return err
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	// No sleeping: River says when each job is done.
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	for completed := 0; completed < len(run.msgs); {
		select {
		case ev := <-events:
			switch ev.Kind {
			case river.EventKindJobCompleted:
				completed++
			case river.EventKindJobFailed:
				if ev.Job.State == rivertype.JobStateDiscarded {
					t.Fatalf("job %d was discarded: %+v", ev.Job.ID, ev.Job.Errors)
				}
			case river.EventKindJobCancelled:
				t.Fatalf("job %d was cancelled: %+v", ev.Job.ID, ev.Job.Errors)
			}
		case <-ctx.Done():
			t.Fatalf("only %d of %d jobs completed", completed, len(run.msgs))
		}
	}
	return run
}

// perChannelStats checks what reached the providers and returns each
// channel's arrival times.
func (r rateRun) arrivals(ch domain.Channel) []time.Time { return r.f.provider(ch).arrivals() }

// throughput is the arrivals per second between the first and the last.
func throughput(at []time.Time) float64 {
	return float64(len(at)) / at[len(at)-1].Sub(at[0]).Seconds()
}

func (r rateRun) assertEveryMessageAcceptedOnce(t *testing.T, perChannel int) {
	t.Helper()
	counts, err := r.f.store.CountsByState(t.Context(), r.f.campaign.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		if got := counts[ch][domain.StateAccepted]; got != perChannel {
			t.Errorf("%s: accepted = %d, want %d (counts %v)", ch, got, perChannel, counts[ch])
		}
	}
	for _, m := range r.msgs {
		if n := r.f.provider(m.Channel).acceptancesOf(m.ID.String()); n != 1 {
			t.Errorf("message %s was accepted %d times by the provider, want exactly 1", m.ID, n)
		}
	}
}

// Acceptance #9, the slow one (about 7 s of real time): with the real pacer at
// a cap of 100 per second, 600 messages on each channel reach the provider
// with no sliding second over 100, at a throughput close to the target, and
// each is accepted once.
//
// The default headroom is 10% (a target of 90 per second) because of what this
// test measured. A send happens at its slot plus a delay, and the only delays
// that matter are the ones that differ between sends 100 slots apart. At
// steady state they differ by about 3 ms, but the first sends of a burst are
// 25 to 45 ms late on a quiet machine (100 jobs start at once and queue for
// the database), and over 100 ms when the rest of `go test ./...` is using the
// CPU. A 5% headroom (52 ms of slack) let 101 to 103 through in a second under
// that load; 10% (111 ms) held at 92 to 95. See the package doc of pacer.
func TestRate_TheCapHoldsEndToEndThroughRiver(t *testing.T) {
	const (
		perChannel = 600
		rateCap    = 100
		// A floor, not a target: it only proves the pacer does not over-throttle.
		// The cap is the requirement. Under CPU starvation the late-slot guard
		// (T7c) gives up slots rather than send late, so throughput drops while
		// the cap holds: 83-90/s on a normal machine, down to about 64/s with
		// three test suites running beside it (load 15-28). 70/s keeps the
		// check meaningful without failing on a starved machine.
		minThroughput = 70.0
	)
	run := runThroughRiver(t, func(pool *pgxpool.Pool, reg prometheus.Registerer) sender.Pacer {
		p, err := pacer.New(pacer.Options{
			Pool:       pool,
			RatePerSec: map[domain.Channel]int{domain.ChannelSMS: rateCap, domain.ChannelEmail: rateCap},
			Log:        discardLog(),
			Registerer: reg,
		})
		if err != nil {
			t.Fatalf("pacer.New: %v", err)
		}
		return p
	}, perChannel)

	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		at := run.arrivals(ch)
		if len(at) != perChannel {
			t.Errorf("%s: %d arrivals, want %d: nothing is sent twice and nothing is lost", ch, len(at), perChannel)
			continue
		}
		most, tput := maxInSecond(at), throughput(at)
		t.Logf("%s: %d messages in %s, %.1f/s, busiest second %d", ch, len(at), at[len(at)-1].Sub(at[0]).Round(time.Millisecond), tput, most)
		if most > rateCap {
			t.Errorf("%s: %d arrivals within one second, over the cap of %d", ch, most, rateCap)
		}
		if tput < minThroughput {
			t.Errorf("%s: throughput = %.1f/s, want at least %.0f/s", ch, tput, minThroughput)
		}
	}
	run.assertEveryMessageAcceptedOnce(t, perChannel)
}

// The check above must be able to fail: without a pacer the same run sends
// far faster than the cap, and maxInSecond sees it.
func TestRate_WithoutAPacerTheCapIsExceeded(t *testing.T) {
	run := runThroughRiver(t, func(*pgxpool.Pool, prometheus.Registerer) sender.Pacer { return sender.NoPacer{} }, 300)

	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		at := run.arrivals(ch)
		most := maxInSecond(at)
		t.Logf("%s: %d messages, busiest second %d with no pacer", ch, len(at), most)
		if most <= 100 {
			t.Errorf("%s: busiest second = %d with no pacer, want over 100; the rate check proves nothing", ch, most)
		}
	}
}
