package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

type systemJSON struct {
	Services []struct {
		Name      string `json:"name"`
		Mode      string `json:"mode"`
		Status    string `json:"status"`
		LatencyMS int    `json:"latency_ms"`
	} `json:"services"`
	CheckedAt string `json:"checked_at"`
}

// probeTimeout is short on purpose: a probe that outlasts it is the case under
// test, and the wait is a real ctx deadline, not a sleep.
const probeTimeout = 20 * time.Millisecond

func withProbes(probes ...api.Probe) func(*fixtureOptions) {
	return func(o *fixtureOptions) { o.probes, o.probeTimeout = probes, probeTimeout }
}

// Row 9: the system status.
func TestSystem_ReportsEachServiceUpOrDownInTheOrderGiven(t *testing.T) {
	f := newFixture(t, withProbes(
		api.Probe{Name: "crm", Mode: "live", Check: func(context.Context) error { return nil }},
		api.Probe{Name: "sms-service", Mode: "mock", Check: func(context.Context) error { return errors.New("dial tcp 10.9.8.7:8080: connection refused") }},
		api.Probe{Name: "email-service", Mode: "mock", Check: func(context.Context) error { return nil }},
	))

	rec := f.do(http.MethodGet, "/v1/system", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[systemJSON](t, rec)
	type service = struct {
		Name      string `json:"name"`
		Mode      string `json:"mode"`
		Status    string `json:"status"`
		LatencyMS int    `json:"latency_ms"`
	}
	want := []service{{"crm", "live", "up", 0}, {"sms-service", "mock", "down", 0}, {"email-service", "mock", "up", 0}}
	if diff := cmp.Diff(want, got.Services); diff != "" {
		t.Errorf("services (-want +got):\n%s", diff)
	}
	if got.CheckedAt != rfc3339(epoch) {
		t.Errorf("checked_at = %q, want the clock's %q", got.CheckedAt, rfc3339(epoch))
	}
	if strings.Contains(rec.Body.String(), "10.9.8.7") || strings.Contains(rec.Body.String(), "refused") {
		t.Errorf("the response carries a probe's error text: %s", rec.Body)
	}
	if diff := cmp.Diff(sorted("services", "queues", "pacer", "checked_at"), keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys of the system status (-want +got):\n%s", diff)
	}
}

func TestSystem_LatencyIsMeasuredWithTheClockPerProbe(t *testing.T) {
	// One probe per request: the clock is shared, so a second probe advancing
	// it at the same time would blur the measurement.
	for _, tt := range []struct {
		name   string
		err    error
		status string
	}{{"an answer", nil, "up"}, {"a failure", errors.New("boom"), "down"}} {
		t.Run(tt.name, func(t *testing.T) {
			var f *fixture
			f = newFixture(t, withProbes(api.Probe{Name: "crm", Mode: "live", Check: func(context.Context) error {
				f.env.Clock.Advance(42 * time.Millisecond)
				return tt.err
			}}))

			got := decode[systemJSON](t, f.do(http.MethodGet, "/v1/system", nil))

			if len(got.Services) != 1 || got.Services[0].Status != tt.status || got.Services[0].LatencyMS != 42 {
				t.Errorf("services = %+v, want one %s with latency_ms 42", got.Services, tt.status)
			}
		})
	}
}

func TestSystem_AProbeThatHangsIsReportedDownOnTime(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f := newFixture(t, withProbes(
		api.Probe{Name: "cooperative", Mode: "mock", Check: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }},
		// A service that ignores its context is the worse case: the response
		// must not wait for it.
		api.Probe{Name: "deaf", Mode: "mock", Check: func(context.Context) error { <-release; return nil }},
		api.Probe{Name: "fine", Mode: "mock", Check: func(context.Context) error { return nil }},
	))

	rec := f.do(http.MethodGet, "/v1/system", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[systemJSON](t, rec)
	var statuses []string
	for _, s := range got.Services {
		statuses = append(statuses, s.Name+"="+s.Status)
	}
	if diff := cmp.Diff([]string{"cooperative=down", "deaf=down", "fine=up"}, statuses); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
}

func TestSystem_ProbesRunConcurrently(t *testing.T) {
	// Each probe waits for the other to have started: run one after the other,
	// the first would wait out its timeout and be reported down.
	aStarted, bStarted := make(chan struct{}), make(chan struct{})
	rendezvous := func(mine, other chan struct{}) func(context.Context) error {
		return func(ctx context.Context) error {
			close(mine)
			select {
			case <-other:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	f := newFixture(t, func(o *fixtureOptions) {
		o.probeTimeout = 10 * time.Second
		o.probes = []api.Probe{
			{Name: "a", Check: rendezvous(aStarted, bStarted)},
			{Name: "b", Check: rendezvous(bStarted, aStarted)},
		}
	})

	got := decode[systemJSON](t, f.do(http.MethodGet, "/v1/system", nil))

	if len(got.Services) != 2 || got.Services[0].Status != "up" || got.Services[1].Status != "up" {
		t.Errorf("services = %+v, want both up (they only meet if they run together)", got.Services)
	}
}

func TestSystem_AProbeIsGivenAOneSecondDeadlineByDefault(t *testing.T) {
	var remaining time.Duration
	f := newFixture(t, func(o *fixtureOptions) {
		o.probes = []api.Probe{{Name: "crm", Check: func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if !ok {
				return errors.New("no deadline")
			}
			remaining = time.Until(deadline)
			return nil
		}}}
	})

	got := decode[systemJSON](t, f.do(http.MethodGet, "/v1/system", nil))

	if got.Services[0].Status != "up" {
		t.Fatalf("the probe had no deadline: %+v", got.Services)
	}
	if api.DefaultProbeTimeout != time.Second || remaining <= 0 || remaining > time.Second {
		t.Errorf("default timeout %s and %s left on the probe's context; want a deadline at most 1s away", api.DefaultProbeTimeout, remaining)
	}
}

func TestSystem_NoProbesIsAnEmptyList(t *testing.T) {
	f := newFixture(t)

	rec := f.do(http.MethodGet, "/v1/system", nil)

	if !strings.Contains(rec.Body.String(), `"services":[]`) {
		t.Errorf("body = %s, want an empty services array", rec.Body)
	}
}

// fakeQueues and fakePacer answer the two database-backed parts of the status.
type fakeQueues struct {
	answer func(ctx context.Context) ([]queue.Depth, error)
}

func (f fakeQueues) Depths(ctx context.Context) ([]queue.Depth, error) { return f.answer(ctx) }

type fakePacer struct {
	answer func(ctx context.Context) ([]pacer.State, error)
}

func (f fakePacer) States(ctx context.Context) ([]pacer.State, error) { return f.answer(ctx) }

func queuesOf(d ...queue.Depth) fakeQueues {
	return fakeQueues{answer: func(context.Context) ([]queue.Depth, error) { return d, nil }}
}

func pacerOf(s ...pacer.State) fakePacer {
	return fakePacer{answer: func(context.Context) ([]pacer.State, error) { return s, nil }}
}

func withSystemParts(q api.QueueDepth, p api.PacerState) func(*fixtureOptions) {
	return func(o *fixtureOptions) { o.queues, o.pacer, o.probeTimeout = q, p, probeTimeout }
}

// systemPartsJSON is what the status says beyond the services.
type systemPartsJSON struct {
	Queues []struct {
		Name      string `json:"name"`
		Available int    `json:"available"`
		Running   int    `json:"running"`
		Retryable int    `json:"retryable"`
		Scheduled int    `json:"scheduled"`
	} `json:"queues"`
	Pacer []struct {
		Channel         string  `json:"channel"`
		TargetPerSec    float64 `json:"target_per_sec"`
		Paused          bool    `json:"paused"`
		PausedUntil     *string `json:"paused_until"`
		ReservedAheadMS int64   `json:"reserved_ahead_ms"`
	} `json:"pacer"`
}

// Row 6: the queues and the pacer are reported as the packages that own them
// counted, with the pacer's target from the app's own pacing settings.
func TestSystem_ReportsTheQueuesAndThePacer(t *testing.T) {
	until := time.Date(2026, 11, 26, 12, 0, 7, 0, time.UTC)
	f := newFixture(t, withSystemParts(
		queuesOf(
			queue.Depth{Name: "send_sms", Available: 3, Running: 64, Retryable: 2, Scheduled: 1},
			queue.Depth{Name: "send_email"},
			queue.Depth{Name: "default", Available: 1},
		),
		pacerOf(
			pacer.State{Channel: domain.ChannelSMS, Paused: true, PausedUntil: &until, ReservedAhead: 480*time.Millisecond + 600*time.Microsecond},
			pacer.State{Channel: domain.ChannelEmail},
		),
	), func(o *fixtureOptions) {
		o.app = api.AppInfo{Pacing: api.Pacing{SMSPerSec: 100, EmailPerSec: 50, Headroom: 0.1}}
	})

	rec := f.do(http.MethodGet, "/v1/system", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[systemPartsJSON](t, rec)
	type queueRow = struct {
		Name      string `json:"name"`
		Available int    `json:"available"`
		Running   int    `json:"running"`
		Retryable int    `json:"retryable"`
		Scheduled int    `json:"scheduled"`
	}
	wantQueues := []queueRow{{"send_sms", 3, 64, 2, 1}, {"send_email", 0, 0, 0, 0}, {"default", 1, 0, 0, 0}}
	if diff := cmp.Diff(wantQueues, got.Queues); diff != "" {
		t.Errorf("queues (-want +got):\n%s", diff)
	}
	if len(got.Pacer) != 2 {
		t.Fatalf("pacer = %+v, want two channels", got.Pacer)
	}
	sms, email := got.Pacer[0], got.Pacer[1]
	if sms.Channel != "sms" || sms.TargetPerSec != 90 || !sms.Paused || sms.PausedUntil == nil || *sms.PausedUntil != "2026-11-26T12:00:07Z" || sms.ReservedAheadMS != 480 {
		t.Errorf("sms pacer = %+v, want target 90, paused until 12:00:07 and 480 ms reserved", sms)
	}
	if email.Channel != "email" || email.TargetPerSec != 45 || email.Paused || email.PausedUntil != nil || email.ReservedAheadMS != 0 {
		t.Errorf("email pacer = %+v, want target 45 and nothing paused or reserved", email)
	}
	if !strings.Contains(rec.Body.String(), `"paused_until":null`) {
		t.Errorf("a channel that is not paused must say paused_until: null: %s", rec.Body)
	}
}

func TestSystem_WithoutQueuesAndPacerSourcesTheirPartsAreNull(t *testing.T) {
	f := newFixture(t)

	rec := f.do(http.MethodGet, "/v1/system", nil)

	if !strings.Contains(rec.Body.String(), `"queues":null`) || !strings.Contains(rec.Body.String(), `"pacer":null`) {
		t.Errorf("body = %s, want null queues and pacer", rec.Body)
	}
}

// A part that fails is null and the rest of the status stands: the screen that
// shows what is wrong must work while something is.
func TestSystem_AFailingPartIsNullAndTheOthersAreIntact(t *testing.T) {
	f := newFixture(t, withSystemParts(
		fakeQueues{answer: func(context.Context) ([]queue.Depth, error) {
			return nil, errors.New("dial tcp 10.9.8.7:5432: connection refused")
		}},
		pacerOf(pacer.State{Channel: domain.ChannelSMS}, pacer.State{Channel: domain.ChannelEmail}),
	), withProbes(api.Probe{Name: "crm", Mode: "mock", Check: func(context.Context) error { return nil }}))

	rec := f.do(http.MethodGet, "/v1/system", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[systemPartsJSON](t, rec)
	if got.Queues != nil || !strings.Contains(rec.Body.String(), `"queues":null`) {
		t.Errorf("queues = %+v, want null for the part that failed", got.Queues)
	}
	if len(got.Pacer) != 2 {
		t.Errorf("pacer = %+v, want the part that worked", got.Pacer)
	}
	if services := decode[systemJSON](t, rec).Services; len(services) != 1 || services[0].Status != "up" {
		t.Errorf("services = %+v, want the probes intact", services)
	}
	if strings.Contains(rec.Body.String(), "10.9.8.7") || strings.Contains(rec.Body.String(), "refused") {
		t.Errorf("the cause reached the response: %s", rec.Body)
	}
	if !strings.Contains(f.logs.String(), "queues") {
		t.Errorf("the failure was not logged:\n%s", f.logs)
	}
}

// A part that never answers, and ignores its context, is cut off at the same
// deadline as the probes.
func TestSystem_APartThatHangsIsNullAtTheDeadline(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f := newFixture(t, withSystemParts(
		fakeQueues{answer: func(context.Context) ([]queue.Depth, error) { <-release; return nil, nil }},
		pacerOf(pacer.State{Channel: domain.ChannelSMS}),
	))

	rec := f.do(http.MethodGet, "/v1/system", nil)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queues":null`) {
		t.Errorf("status = %d, body = %s; want 200 with the hung part null", rec.Code, rec.Body)
	}
	if got := decode[systemPartsJSON](t, rec); len(got.Pacer) != 1 {
		t.Errorf("pacer = %+v, want the part that answered", got.Pacer)
	}
}

// The parts are fetched at the same time as each other and as the probes: each
// waits for the others to have started, so one after another they would wait
// out the deadline and come back null.
func TestSystem_ThePartsAndTheProbesRunConcurrently(t *testing.T) {
	var starts [3]chan struct{}
	for i := range starts {
		starts[i] = make(chan struct{})
	}
	meet := func(i int) func(context.Context) error {
		return func(ctx context.Context) error {
			close(starts[i])
			for j := range starts {
				select {
				case <-starts[j]:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
	}
	f := newFixture(t, func(o *fixtureOptions) {
		o.probeTimeout = 10 * time.Second
		o.probes = []api.Probe{{Name: "crm", Check: meet(0)}}
		o.queues = fakeQueues{answer: func(ctx context.Context) ([]queue.Depth, error) {
			return []queue.Depth{{Name: "send_sms"}}, meet(1)(ctx)
		}}
		o.pacer = fakePacer{answer: func(ctx context.Context) ([]pacer.State, error) {
			return []pacer.State{{Channel: domain.ChannelSMS}}, meet(2)(ctx)
		}}
	})

	rec := f.do(http.MethodGet, "/v1/system", nil)

	// One that failed to meet the others would be down, or null.
	got := decode[systemPartsJSON](t, rec)
	if services := decode[systemJSON](t, rec).Services; services[0].Status != "up" || len(got.Queues) != 1 || len(got.Pacer) != 1 {
		t.Errorf("body = %s, want the probe up and both parts present: they did not run at the same time", rec.Body)
	}
}

// With the database down the status still answers: the readers fail, the
// postgres probe says so, and the rest is as usual. This is the real readers on
// a pool that is closed.
func TestSystem_WithTheDatabaseDownItStillAnswers(t *testing.T) {
	_, pool := pgtest.New(t)
	pool.Close()
	f := newFixture(t, withSystemParts(queue.NewDepthReader(pool), pacer.NewStateReader(pool)),
		withProbes(
			api.Probe{Name: "postgres", Check: pool.Ping},
			api.Probe{Name: "crm", Mode: "mock", Check: func(context.Context) error { return nil }},
		))

	rec := f.do(http.MethodGet, "/v1/system", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"queues":null`) || !strings.Contains(body, `"pacer":null`) {
		t.Errorf("body = %s, want null queues and pacer", body)
	}
	var names []string
	for _, s := range decode[systemJSON](t, rec).Services {
		names = append(names, s.Name+"="+s.Status)
	}
	if diff := cmp.Diff([]string{"postgres=down", "crm=up"}, names); diff != "" {
		t.Errorf("services (-want +got):\n%s", diff)
	}
}
