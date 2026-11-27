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
	if diff := cmp.Diff(sorted("services", "checked_at"), keysOf(t, rec.Body.Bytes())); diff != "" {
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
