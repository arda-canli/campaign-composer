package sender_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/provider"
	"github.com/arda-canli/campaign-composer/internal/provider/providertest"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

const e2eToken = "attempts-e2e-token-0123456789"

// scriptedMockFaults plays a fixed pattern over the mock's calls, so a run has
// 503s, lost acknowledgements and a 429 without depending on a random seed:
// call n is a 503 when n%9 == 3, a lost ack when n%13 == 5, and the 40th call
// is a 429. A retry is a new call, so it draws a new fault from the pattern.
type scriptedMockFaults struct {
	mu sync.Mutex
	n  int
}

func (s *scriptedMockFaults) Next() provider.Fault {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	switch {
	case s.n == 40:
		return provider.Fault429
	case s.n%9 == 3:
		return provider.Fault5xx
	case s.n%13 == 5:
		return provider.FaultAckLost
	}
	return provider.FaultNone
}

// attemptRow is one row of message_attempts, read with SQL.
type attemptRow struct {
	message uuid.UUID
	channel domain.Channel
	number  int
	outcome domain.AttemptOutcome
	status  *int
}

// e2eRun is a finished run of the worker under a real River client against
// the real mock providers, with faults.
type e2eRun struct {
	f       *fixture
	msgs    []domain.Message
	servers map[domain.Channel]*providertest.Server
	clients map[domain.Channel]*providerclient.Client
}

// runAgainstTheMock sends perChannel messages on each channel through River and
// the sender to the real mock provider services (the production handler chain
// over a database, with scripted faults), using the real client between them.
// It returns once River has completed every job.
func runAgainstTheMock(t *testing.T, perChannel int) e2eRun {
	t.Helper()
	return runAgainstTheMockWith(t, perChannel, e2eOptions{faults: true})
}

// e2eOptions say what is wrong with the world in an end-to-end run.
type e2eOptions struct {
	// faults plays scriptedMockFaults on both mock services.
	faults bool
	// smsDialFails makes the n-th connection the sms client tries to open (n
	// counts from 1) fail as a refused dial, like a service that is down.
	smsDialFails func(n int) bool
}

// dialingClient is a client whose connections fail when fails(n) says so.
func dialingClient(t *testing.T, baseURL string, fails func(n int) bool) *providerclient.Client {
	t.Helper()
	var n atomic.Int64
	dialer := &net.Dialer{}
	c, err := providerclient.New(providerclient.Options{
		BaseURL: baseURL, Token: config.Secret(e2eToken),
		HTTPClient: &http.Client{Transport: &http.Transport{
			MaxIdleConnsPerHost: 128,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if fails(int(n.Add(1))) {
					return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
				}
				return dialer.DialContext(ctx, network, addr)
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func runAgainstTheMockWith(t *testing.T, perChannel int, opts e2eOptions) e2eRun {
	t.Helper()
	f := newFixture(t)
	if err := queue.Migrate(t.Context(), f.pool, discardLog()); err != nil {
		t.Fatalf("river migrations: %v", err)
	}

	run := e2eRun{
		f:       f,
		servers: map[domain.Channel]*providertest.Server{},
		clients: map[domain.Channel]*providerclient.Client{},
	}
	senders := map[domain.Channel]sender.Sender{}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		mock := &provider.MockOptions{
			RateLimit: 100000,
			Sleep:     func(context.Context, time.Duration) error { return nil },
		}
		if opts.faults {
			mock.Faults = &scriptedMockFaults{}
		}
		srv := providertest.Start(t, providertest.Options{Channel: contract.Channel(ch), Token: e2eToken, Mock: mock})
		var c *providerclient.Client
		if ch == domain.ChannelSMS && opts.smsDialFails != nil {
			c = dialingClient(t, srv.URL, opts.smsDialFails)
		} else {
			var err error
			c, err = providerclient.New(providerclient.Options{BaseURL: srv.URL, Token: config.Secret(e2eToken)})
			if err != nil {
				t.Fatal(err)
			}
		}
		run.servers[ch], run.clients[ch], senders[ch] = srv, c, c
	}

	// The worker's clock is the real one: River compares the retry time the
	// worker returns with its own.
	f.worker = f.build(func(_ *fixture, o *sender.Options) {
		o.Clock = clock.Real{}
		o.Senders = senders
		o.Retry = retry.Policy{Base: time.Millisecond, Multiplier: 2, Max: 5 * time.Millisecond, Jitter: retry.FullJitter, Rand: newSeededRand(11).Float64}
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

	var params []river.InsertManyParams
	for i := range perChannel {
		for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
			m := f.message(i+1, ch, domain.StateQueued, map[string]string{"first_name": "Elif"})
			// A distinct recipient each, so the mock's duplicate counter means
			// something.
			if ch == domain.ChannelSMS {
				m.Address = fmt.Sprintf("+90555%07d", 1000+i)
			} else {
				m.Address = fmt.Sprintf("user%d@example.com", i)
			}
			run.msgs = append(run.msgs, m)
			// Production tries a job six times. This test is about what is
			// recorded, not about when a job is given up, so no run of bad luck
			// in the fault pattern may discard one.
			params = append(params, river.InsertManyParams{
				Args: queue.SendArgs{MessageID: m.ID, Channel: ch}, InsertOpts: &river.InsertOpts{MaxAttempts: 25},
			})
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

	// No sleeping: River tells us when each job is done.
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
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

// rows reads every attempt row of the campaign, oldest attempt first per message.
func (r e2eRun) rows(t *testing.T) []attemptRow {
	t.Helper()
	rs, err := r.f.pool.Query(t.Context(), `SELECT message_id, channel, attempt, outcome, http_status
		FROM message_attempts WHERE campaign_id = $1 ORDER BY message_id, attempt`, r.f.campaign.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []attemptRow
	for rs.Next() {
		var a attemptRow
		var ch, outcome string
		if err := rs.Scan(&a.message, &ch, &a.number, &outcome, &a.status); err != nil {
			t.Fatal(err)
		}
		a.channel, a.outcome = domain.Channel(ch), domain.AttemptOutcome(outcome)
		out = append(out, a)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Acceptance #4: through a real River client, against the real mock with 503s,
// lost acks and a 429, the record of attempts is exactly what happened.
func TestAttempts_EndToEndThroughRiverAgainstTheMockWithFaults(t *testing.T) {
	const perChannel = 100
	run := runAgainstTheMock(t, perChannel)
	rows := run.rows(t)

	byMessage := map[uuid.UUID][]attemptRow{}
	for _, a := range rows {
		byMessage[a.message] = append(byMessage[a.message], a)
	}
	count := map[domain.Channel]map[domain.AttemptOutcome]int{domain.ChannelSMS: {}, domain.ChannelEmail: {}}
	for _, m := range run.msgs {
		got := run.f.get(m.ID)
		atts := byMessage[m.ID]
		// The sum of the attempts of a message is the counter the worker keeps.
		if len(atts) != got.Attempts {
			t.Errorf("message %s: %d attempt rows, messages.attempts = %d", m.ID, len(atts), got.Attempts)
		}
		for i, a := range atts {
			if a.number != i+1 {
				t.Errorf("message %s: attempt %d is numbered %d, want %d (no gaps without a crash)", m.ID, i, a.number, i+1)
			}
			count[m.Channel][a.outcome]++
			// Only the last attempt of a message succeeds: once a message is
			// accepted nothing is sent for it again.
			isLast := i == len(atts)-1
			success := a.outcome == domain.AttemptAccepted || a.outcome == domain.AttemptReplayed
			if success != isLast {
				t.Errorf("message %s: attempt %d (%s) of %d: a success must be last, and the last must be a success", m.ID, a.number, a.outcome, len(atts))
			}
		}
		if got.State != domain.StateAccepted {
			t.Errorf("message %s ended %s, want accepted", m.ID, got.State)
		}
	}

	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		st, err := run.clients[ch].Stats(t.Context(), run.f.campaign.ID.String())
		if err != nil {
			t.Fatalf("%s: provider stats: %v", ch, err)
		}
		c := count[ch]
		// The mock counted what it did; the record must say the same.
		if want := int(st.Faults.FiveXX + st.Faults.AckLost); c[domain.AttemptUnavailable] != want {
			t.Errorf("%s: %d unavailable attempts, the mock answered 503 %d times", ch, c[domain.AttemptUnavailable], want)
		}
		if want := int(st.RateLimited.Limiter + st.RateLimited.Random); c[domain.AttemptRateLimited] != want {
			t.Errorf("%s: %d rate-limited attempts, the mock answered 429 %d times", ch, c[domain.AttemptRateLimited], want)
		}
		// Every lost acknowledgement is answered by a replay, and every replay is on record.
		if want := int(st.Replays.AfterAckLost + st.Replays.Idempotent); c[domain.AttemptReplayed] != want {
			t.Errorf("%s: %d replayed attempts, the mock replayed %d times", ch, c[domain.AttemptReplayed], want)
		}
		if int64(c[domain.AttemptReplayed]) < st.Faults.AckLost {
			t.Errorf("%s: %d replays for %d lost acknowledgements", ch, c[domain.AttemptReplayed], st.Faults.AckLost)
		}
		if got := c[domain.AttemptAccepted] + c[domain.AttemptReplayed]; got != perChannel {
			t.Errorf("%s: %d successful attempts, want one per message (%d)", ch, got, perChannel)
		}
		// And nothing reached a recipient twice.
		if st.Accepted != perChannel || st.DuplicateRecipients != 0 {
			t.Errorf("%s: provider accepted %d messages with %d duplicate recipients, want %d and 0", ch, st.Accepted, st.DuplicateRecipients, perChannel)
		}
		if c[domain.AttemptUnavailable] == 0 || c[domain.AttemptReplayed] == 0 {
			t.Errorf("%s: %v: the fault injection did not produce 503s and replays; the test proves nothing", ch, c)
		}
		t.Logf("%s: %v", ch, c)
	}
	if n := count[domain.ChannelSMS][domain.AttemptRateLimited] + count[domain.ChannelEmail][domain.AttemptRateLimited]; n == 0 {
		t.Error("no 429 was recorded; the scripted fault never fired")
	}

	// The campaign stats say what a hand count of the rows says: a retry is an
	// attempt that another one followed, and the causes add up to the attempts
	// the messages used beyond their first.
	stats, err := run.f.store.CampaignStats(t.Context(), run.f.campaign.ID)
	if err != nil {
		t.Fatal(err)
	}
	hand := map[domain.Channel]*store.RetriesByCause{domain.ChannelSMS: {}, domain.ChannelEmail: {}}
	for _, m := range run.msgs {
		atts := byMessage[m.ID]
		for i, a := range atts {
			h := hand[m.Channel]
			switch {
			case a.outcome == domain.AttemptReplayed:
				h.Replays++
			case i == len(atts)-1:
			case a.outcome == domain.AttemptRateLimited:
				h.RateLimited++
			case a.outcome == domain.AttemptUnavailable:
				h.Unavailable++
			case a.outcome == domain.AttemptTimeout:
				h.Timeout++
			case a.outcome == domain.AttemptNetwork:
				h.Network++
			}
		}
	}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		got := stats.Channels[ch]
		if got == nil {
			t.Fatalf("%s: no stats", ch)
		}
		if diff := cmp.Diff(*hand[ch], got.RetriesByCause); diff != "" {
			t.Errorf("%s: retries_by_cause differs from a hand count of the rows (-hand +stats):\n%s", ch, diff)
		}
		h := got.RetriesByCause
		if sum := h.RateLimited + h.Unavailable + h.Timeout + h.Network; sum != got.Retries {
			t.Errorf("%s: the causes add up to %d, the messages used %d attempts beyond their first", ch, sum, got.Retries)
		}
		if got.Timing.FirstQueued == nil || got.Timing.LastAccepted == nil {
			t.Errorf("%s: timing = %+v, want the run's start and its last acceptance", ch, got.Timing)
		}
	}
}

// Acceptance #6 (T18): through a real River client, when the sms service cannot
// be reached for its first connections, every message still ends accepted, the
// attempt rows still equal messages.attempts, the failed connects are on record
// as not sent, and none of it used up one of River's attempts.
func TestAttempts_EndToEndThroughRiverWhileTheServiceCannotBeReached(t *testing.T) {
	const perChannel = 40
	run := runAgainstTheMockWith(t, perChannel, e2eOptions{smsDialFails: func(n int) bool { return n <= 3 }})

	byMessage := map[uuid.UUID][]attemptRow{}
	for _, a := range run.rows(t) {
		byMessage[a.message] = append(byMessage[a.message], a)
	}
	notSent := 0
	for _, m := range run.msgs {
		got := run.f.get(m.ID)
		atts := byMessage[m.ID]
		if len(atts) != got.Attempts {
			t.Errorf("message %s: %d attempt rows, messages.attempts = %d", m.ID, len(atts), got.Attempts)
		}
		if got.State != domain.StateAccepted {
			t.Errorf("message %s ended %s, want accepted", m.ID, got.State)
		}
		for i, a := range atts {
			if a.number != i+1 {
				t.Errorf("message %s: attempt %d is numbered %d", m.ID, i, a.number)
			}
			if a.outcome == domain.AttemptNetwork {
				notSent++
				if m.Channel != domain.ChannelSMS || i != 0 {
					t.Errorf("message %s: a network attempt on %s as attempt %d, want only first attempts on sms", m.ID, m.Channel, a.number)
				}
			}
		}
	}
	// One per refused connection that a request was still waiting for: the
	// transport drops a dial error when another connection reached the request
	// first, so the count may be below the three refusals.
	if notSent < 1 || notSent > 3 {
		t.Errorf("%d not-sent attempts, want 1 to 3 (the refused connections)", notSent)
	}
	var withCode int
	err := run.f.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM message_attempts WHERE campaign_id = $1 AND outcome = 'network' AND error_code = 'not_sent'`,
		run.f.campaign.ID).Scan(&withCode)
	if err != nil || withCode != notSent {
		t.Errorf("attempts coded not_sent = %d (%v), want %d: every network attempt here is a failed connect", withCode, err, notSent)
	}

	// A snooze is not an attempt of River's: no job has an error on record or a
	// second attempt, although three of them were put off.
	var used int
	err = run.f.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM river_job WHERE kind = $1 AND (attempt > 1 OR coalesce(cardinality(errors), 0) > 0)`,
		queue.SendArgs{}.Kind()).Scan(&used)
	if err != nil || used != 0 {
		t.Errorf("%d jobs used a River attempt (%v), want 0", used, err)
	}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		st, err := run.clients[ch].Stats(t.Context(), run.f.campaign.ID.String())
		if err != nil {
			t.Fatalf("%s: provider stats: %v", ch, err)
		}
		if st.Accepted != perChannel || st.DuplicateRecipients != 0 {
			t.Errorf("%s: provider accepted %d with %d duplicate recipients, want %d and 0", ch, st.Accepted, st.DuplicateRecipients, perChannel)
		}
	}
}
