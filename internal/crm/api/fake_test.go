package api_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/crm/api"
	"github.com/arda-canli/campaign-composer/internal/crm/apitest"
	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crm/segmentsql"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/health"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/metrics"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// fakeStore stands in for the database where a test needs a failure that a
// healthy one never produces, or needs to see which calls were made.
type fakeStore struct {
	mu sync.Mutex
	// err is returned by every query method; setConsentErr only by SetConsent.
	err           error
	setConsentErr error
	cities        []string
	citiesErr     error
	customers     int
	calls         []string
	consented     map[string]bool // "sms", "email" -> the answer ConsentedIDs gives
}

func (f *fakeStore) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeStore) callLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeStore) Count(context.Context, segment.Rule, time.Time) (store.AudienceCount, error) {
	f.record("Count")
	return store.AudienceCount{}, f.err
}

func (f *fakeStore) Sample(context.Context, segment.Rule, time.Time, int, string) ([]store.SampleCustomer, error) {
	f.record("Sample")
	return nil, f.err
}

func (f *fakeStore) FindCustomers(context.Context, string, int) ([]store.SampleCustomer, error) {
	f.record("FindCustomers")
	return nil, f.err
}

func (f *fakeStore) Export(context.Context, segment.Rule, time.Time, string, uuid.UUID, int) ([]store.Recipient, error) {
	f.record("Export")
	return nil, f.err
}

func (f *fakeStore) ConsentedIDs(_ context.Context, channel string, ids []uuid.UUID) ([]uuid.UUID, error) {
	f.record("ConsentedIDs " + channel)
	if f.err != nil {
		return nil, f.err
	}
	if f.consented[channel] {
		return ids, nil
	}
	return nil, nil
}

func (f *fakeStore) SetConsent(_ context.Context, _ uuid.UUID, channel string, granted bool, source string, _ time.Time) error {
	f.record(fmt.Sprintf("SetConsent %s %t %s", channel, granted, source))
	if f.err != nil {
		return f.err
	}
	return f.setConsentErr
}

func (f *fakeStore) Cities(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.cities), f.citiesErr
}

func (f *fakeStore) CustomerCount(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.customers, nil
}

func (f *fakeStore) setCities(cities []string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cities, f.citiesErr = cities, err
}

// newFake starts the API over fs behind the production handler chain.
func newFake(t *testing.T, fs *fakeStore) *apitest.Server {
	t.Helper()
	if fs.cities == nil {
		fs.cities = []string{"Ankara", "İstanbul"}
	}
	logs := &servicetest.Buffer{}
	log := logging.New(logs, logging.Options{Level: slog.LevelDebug, Format: "json", Service: "crm"})
	reg := metrics.NewRegistry()
	clk := clock.NewFake(crmtest.Now())

	a, err := api.New(t.Context(), api.Options{
		Store:   fs,
		Tokens:  []config.Secret{apitest.DefaultToken},
		Clock:   clk,
		Metrics: api.NewMetrics(reg),
		Log:     log,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(service.Handler(service.HandlerOptions{
		Name: "http", Log: log, Registry: reg, Health: health.New(time.Second), Routes: a.Routes,
	}))
	t.Cleanup(srv.Close)
	return &apitest.Server{URL: srv.URL, Token: apitest.DefaultToken, Clock: clk, Registry: reg, Logs: logs, API: a}
}

func TestAuth_RejectedRequestsNeverReachTheStore(t *testing.T) {
	fs := &fakeStore{}
	srv := newFake(t, fs)

	for _, rt := range routes() {
		problem(t, send(t, srv, rt.Method, rt.Path, rt.Body, withoutToken), http.StatusUnauthorized, contract.CodeUnauthorized)
	}

	if calls := fs.callLog(); len(calls) != 0 {
		t.Errorf("the store was called without authentication: %v", calls)
	}
}

func TestStoreFailures_BecomeStatuses(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"timeout", fmt.Errorf("store: count audience: %w", fmt.Errorf("%w: statement timeout", store.ErrTimeout)), 503, contract.CodeUnavailable},
		{"database down", errors.New("dial tcp 10.0.0.9:5432: connect: connection refused"), 503, contract.CodeUnavailable},
		{"the store refuses an argument", fmt.Errorf("%w: sample seed must be text", store.ErrInvalidArgument), 422, contract.CodeInvalidRequest},
		{"a validated rule the compiler refuses is our bug", fmt.Errorf("store: %w: unknown event", segmentsql.ErrInvalidRule), 500, contract.CodeInternal},
		{"unknown customer", fmt.Errorf("store: set consent: %w", store.ErrNotFound), 404, contract.CodeNotFound},
	}
	for _, tc := range tests {
		for _, rt := range routes() {
			if rt.Name == "schema" {
				continue // answered from memory, never from the store
			}
			if tc.status == 404 && rt.Name != "consents update" {
				continue
			}
			t.Run(tc.name+"/"+rt.Name, func(t *testing.T) {
				fs := &fakeStore{}
				srv := newFake(t, fs)
				fs.mu.Lock()
				fs.err = tc.err
				fs.mu.Unlock()

				r := send(t, srv, rt.Method, rt.Path, rt.Body)

				p := problem(t, r, tc.status, tc.code)
				// Internals never reach the caller.
				for _, leak := range []string{"10.0.0.9", "connection refused", "statement timeout", "store:"} {
					if strings.Contains(p.Detail, leak) || strings.Contains(string(r.Body), leak) {
						t.Errorf("the response leaks %q:\n%s", leak, r.Body)
					}
				}
			})
		}
	}
}

func TestStoreFailures_AreLoggedForTheOperator(t *testing.T) {
	fs := &fakeStore{err: errors.New("dial tcp 10.0.0.9:5432: connect: connection refused")}
	srv := newFake(t, fs)

	send(t, srv, http.MethodPost, "/v1/audience/count", `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]}}`)

	var found bool
	for _, rec := range srv.Logs.Records(t) {
		if rec["level"] == "ERROR" && rec["op"] == "count" && strings.Contains(fmt.Sprint(rec["error"]), "connection refused") {
			found = true
			if rec["request_id"] == nil || rec["request_id"] == "" {
				t.Errorf("the failure line has no request id: %v", rec)
			}
		}
	}
	if !found {
		t.Errorf("no error line for the failed count:\n%s", srv.Logs.String())
	}
}

// A grant that fails half-way must not leave a withdrawal undone: A2 is about
// not messaging people who said no.
func TestUpdateConsents_WithdrawalsAreAppliedBeforeGrants(t *testing.T) {
	fs := &fakeStore{}
	srv := newFake(t, fs)
	path := "/v1/customers/" + crmtest.ID("ayse").String() + "/consents"

	expect(t, send(t, srv, http.MethodPatch, path, `{"sms":true,"email":false}`), http.StatusOK)
	want := []string{"SetConsent email false api", "SetConsent sms true api"}
	if diff := cmp.Diff(want, fs.callLog()[:2]); diff != "" {
		t.Errorf("order of writes (-want +got):\n%s", diff)
	}

	fs2 := &fakeStore{}
	srv2 := newFake(t, fs2)
	expect(t, send(t, srv2, http.MethodPatch, path, `{"email":true,"sms":false}`), http.StatusOK)
	if diff := cmp.Diff([]string{"SetConsent sms false api", "SetConsent email true api"}, fs2.callLog()[:2]); diff != "" {
		t.Errorf("order of writes (-want +got):\n%s", diff)
	}
}

func TestUpdateConsents_AnswersWithTheStateAfterTheChange(t *testing.T) {
	fs := &fakeStore{consented: map[string]bool{"sms": true, "email": false}}
	srv := newFake(t, fs)
	path := "/v1/customers/" + crmtest.ID("ayse").String() + "/consents"

	r := expect(t, send(t, srv, http.MethodPatch, path, `{"sms":true}`), http.StatusOK)

	if got := decode[contract.ConsentState](t, r); got != (contract.ConsentState{SMS: true, Email: false}) {
		t.Errorf("state = %+v, want what the store reports for each channel", got)
	}
}

func TestMetrics_CountQueriesByOperationAndResult(t *testing.T) {
	fs := &fakeStore{}
	srv := newFake(t, fs)
	count := func() response {
		return send(t, srv, http.MethodPost, "/v1/audience/count", `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]}}`)
	}
	queries := func(op, result string) float64 {
		return metric(t, srv.Registry, "crm_queries_total", map[string]string{"op": op, "result": result})
	}

	expect(t, count(), http.StatusOK)
	expect(t, count(), http.StatusOK)
	fs.mu.Lock()
	fs.err = fmt.Errorf("%w: statement timeout", store.ErrTimeout)
	fs.mu.Unlock()
	expect(t, count(), http.StatusServiceUnavailable)
	fs.mu.Lock()
	fs.err = errors.New("boom")
	fs.mu.Unlock()
	expect(t, count(), http.StatusServiceUnavailable)

	if got := queries("count", "ok"); got != 2 {
		t.Errorf("count ok = %v, want 2", got)
	}
	if got := queries("count", "timeout"); got != 1 {
		t.Errorf("count timeout = %v, want 1", got)
	}
	if got := queries("count", "error"); got != 1 {
		t.Errorf("count error = %v, want 1", got)
	}
	if got := metric(t, srv.Registry, "crm_query_duration_seconds", map[string]string{"op": "count"}); got != 4 {
		t.Errorf("duration observations for count = %v, want 4 (one per query, whatever its result)", got)
	}
	// A request the API rejects before it asks the database is not a query.
	send(t, srv, http.MethodPost, "/v1/audience/count", `{}`)
	if got := metric(t, srv.Registry, "crm_query_duration_seconds", map[string]string{"op": "count"}); got != 4 {
		t.Errorf("a rejected rule was counted as a query: %v observations", got)
	}
}

func TestMetrics_EveryOperationHasItsLabel(t *testing.T) {
	fs := &fakeStore{}
	srv := newFake(t, fs)

	for _, rt := range routes() {
		send(t, srv, rt.Method, rt.Path, rt.Body)
	}

	for _, op := range []string{"count", "sample", "find", "export", "consent_check", "consent_update"} {
		if got := metric(t, srv.Registry, "crm_queries_total", map[string]string{"op": op, "result": "ok"}); got != 1 {
			t.Errorf("crm_queries_total{op=%q,result=ok} = %v, want 1", op, got)
		}
	}
}

func TestCatalogRefresh_AFailureKeepsTheLastGoodCatalog(t *testing.T) {
	fs := &fakeStore{cities: []string{"Ankara", "İstanbul"}, customers: 7}
	srv := newFake(t, fs)
	schema := func() contract.Schema {
		return decode[contract.Schema](t, expect(t, send(t, srv, http.MethodGet, "/v1/audience/schema", ""), http.StatusOK))
	}
	refreshes := func(result string) float64 {
		return metric(t, srv.Registry, "crm_catalog_refresh_total", map[string]string{"result": result})
	}
	if got := refreshes("ok"); got != 1 {
		t.Fatalf("the startup load was not counted: ok = %v", got)
	}

	fs.setCities(nil, errors.New("connection reset"))
	err := srv.API.RefreshCatalog(t.Context())

	if err == nil {
		t.Fatal("RefreshCatalog reported success although the database failed")
	}
	if diff := cmp.Diff([]string{"Ankara", "İstanbul"}, schema().Catalog.Attributes[0].Values); diff != "" {
		t.Errorf("the catalog changed after a failed refresh (-want +got):\n%s", diff)
	}
	if got := refreshes("error"); got != 1 {
		t.Errorf("refresh error = %v, want 1", got)
	}
	var warned bool
	for _, rec := range srv.Logs.Records(t) {
		if rec["level"] == "WARN" && strings.Contains(fmt.Sprint(rec["msg"]), "catalog") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("a failed refresh must log a warning:\n%s", srv.Logs.String())
	}

	// And the next success replaces it.
	fs.setCities([]string{"Ankara", "Eskişehir", "İstanbul"}, nil)
	if err := srv.API.RefreshCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"Ankara", "Eskişehir", "İstanbul"}, schema().Catalog.Attributes[0].Values); diff != "" {
		t.Errorf("catalog after a good refresh (-want +got):\n%s", diff)
	}
}

func TestCatalogRefresh_RunsOnEveryTick(t *testing.T) {
	fs := &fakeStore{cities: []string{"Ankara"}}
	srv := newFake(t, fs)
	ticks := make(chan time.Time)
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.API.RunCatalogRefresh(t.Context(), ticks)
	}()

	fs.setCities([]string{"Ankara", "Bursa"}, nil)
	ticks <- time.Time{}
	// The loop takes the next tick only after it finished the refresh the
	// first one started, so once this send returns that refresh is done.
	ticks <- time.Time{}

	schema := decode[contract.Schema](t, expect(t, send(t, srv, http.MethodGet, "/v1/audience/schema", ""), http.StatusOK))
	if diff := cmp.Diff([]string{"Ankara", "Bursa"}, schema.Catalog.Attributes[0].Values); diff != "" {
		t.Errorf("catalog after a tick (-want +got):\n%s", diff)
	}
	if got := metric(t, srv.Registry, "crm_catalog_refresh_total", map[string]string{"result": "ok"}); got < 2 {
		t.Errorf("refresh ok = %v, want the startup load plus at least one tick", got)
	}
}

func TestCatalogRefresh_StopsWithItsContext(t *testing.T) {
	srv := newFake(t, &fakeStore{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.API.RunCatalogRefresh(ctx, make(chan time.Time))
	}()

	cancel()

	<-done // fails by timing out if the loop ignores its context
}

func TestNew_RefusesAnUnusableSetup(t *testing.T) {
	good := func() api.Options {
		return api.Options{Store: &fakeStore{cities: []string{"Ankara"}}, Tokens: []config.Secret{"tok"}, Metrics: api.NewMetrics(metrics.NewRegistry())}
	}

	tests := []struct {
		name   string
		mutate func(*api.Options)
		want   string
	}{
		{"no store", func(o *api.Options) { o.Store = nil }, "store"},
		{"no metrics", func(o *api.Options) { o.Metrics = nil }, "metrics"},
		{"no tokens", func(o *api.Options) { o.Tokens = nil }, "token"},
		{"only empty tokens", func(o *api.Options) { o.Tokens = []config.Secret{"", ""} }, "token"},
		{"the first catalog cannot be loaded", func(o *api.Options) { o.Store = &fakeStore{cities: []string{"x"}, citiesErr: errors.New("db down")} }, "catalog"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := good()
			tc.mutate(&o)

			_, err := api.New(t.Context(), o)

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
	t.Run("defaults: a real clock and a silent logger", func(t *testing.T) {
		if _, err := api.New(t.Context(), good()); err != nil {
			t.Fatal(err)
		}
	})
}
