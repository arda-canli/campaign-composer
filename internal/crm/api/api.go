// Package api is the HTTP face of the CRM service: the audience, customer and
// consent queries the campaign app calls like any external system (U4).
//
// Every route sits behind a bearer token. Rules that arrive are validated
// against the audience catalog before they reach the store, so model output
// never reaches a query unchecked (A1); the store then compiles only that
// validated, normalised rule to parameterised SQL.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	// maxBodyBytes bounds a request body. The largest legal one is a rule of
	// ten conditions or a hundred customer IDs, a few kilobytes at most.
	maxBodyBytes = 256 << 10

	// DefaultRefreshInterval is how often the catalog is rebuilt from the
	// database; see [API.RunCatalogRefresh].
	DefaultRefreshInterval = 5 * time.Minute

	// consentSource is what a consent change made through this API is
	// recorded as.
	consentSource = "api"
)

// Store is what the API needs of the CRM's database. *store.Store implements
// it; tests substitute a fake to produce failures a healthy database never
// does.
type Store interface {
	Count(ctx context.Context, r segment.Rule, now time.Time) (store.AudienceCount, error)
	Sample(ctx context.Context, r segment.Rule, now time.Time, limit int, seed string) ([]store.SampleCustomer, error)
	FindCustomers(ctx context.Context, query string, limit int) ([]store.SampleCustomer, error)
	Export(ctx context.Context, r segment.Rule, now time.Time, channel string, after uuid.UUID, limit int) ([]store.Recipient, error)
	ConsentedIDs(ctx context.Context, channel string, ids []uuid.UUID) ([]uuid.UUID, error)
	SetConsent(ctx context.Context, id uuid.UUID, channel string, granted bool, source string, now time.Time) error
	Cities(ctx context.Context) ([]string, error)
	CustomerCount(ctx context.Context) (int, error)
}

// Options configures New.
type Options struct {
	Store Store
	// Tokens are the accepted bearer tokens: the current one and, during a
	// rotation, the next one. At least one must be non-empty.
	Tokens []config.Secret
	// Clock supplies "now" for relative windows and "today" for the schema.
	// It defaults to the real clock.
	Clock   clock.Clock
	Metrics *Metrics
	// Log defaults to a logger that discards everything.
	Log *slog.Logger
}

// API is the CRM's HTTP handler set.
type API struct {
	store   Store
	tokens  []config.Secret
	clock   clock.Clock
	metrics *Metrics
	log     *slog.Logger
	snap    atomic.Pointer[snapshot]
}

// snapshot is what the schema route serves and what every rule is validated
// against. It is replaced as a whole, so a request sees one consistent version.
type snapshot struct {
	catalog    segment.Catalog
	toolSchema map[string]any
	customers  int
}

// New returns the API and loads its first catalog, so a database that cannot
// be read fails startup instead of the first request.
func New(ctx context.Context, o Options) (*API, error) {
	switch {
	case o.Store == nil:
		return nil, errors.New("api: a store is required")
	case o.Metrics == nil:
		return nil, errors.New("api: metrics are required")
	}
	// Refusing to start is better than serving an API that rejects every
	// request: BearerAuth would fail closed anyway, silently.
	var haveToken bool
	for _, t := range o.Tokens {
		haveToken = haveToken || t != ""
	}
	if !haveToken {
		return nil, errors.New("api: at least one non-empty API token is required")
	}

	a := &API{store: o.Store, tokens: o.Tokens, clock: o.Clock, metrics: o.Metrics, log: o.Log}
	if a.clock == nil {
		a.clock = clock.Real{}
	}
	if a.log == nil {
		a.log = slog.New(slog.DiscardHandler)
	}
	if err := a.refresh(ctx); err != nil {
		return nil, fmt.Errorf("api: load the audience catalog: %w", err)
	}
	return a, nil
}

// Routes registers the API on mux. It is meant for service.HandlerOptions.Routes,
// so the routes sit behind the standard chain (request id, recovery, access
// log, HTTP metrics). Authentication is applied here, per route, so the
// health and metrics endpoints stay open for probes and scrapers.
func (a *API) Routes(mux *http.ServeMux) {
	protect := func(h http.HandlerFunc) http.Handler {
		return httpx.Chain(h,
			noStore, // outside auth: a rejection is not cacheable either
			httpx.BearerAuth(a.tokens...),
			httpx.BodyLimit(maxBodyBytes),
		)
	}
	mux.Handle("GET /v1/audience/schema", protect(a.schema))
	mux.Handle("POST /v1/audience/count", protect(a.count))
	mux.Handle("POST /v1/audience/sample", protect(a.sample))
	mux.Handle("GET /v1/customers", protect(a.findCustomers))
	mux.Handle("POST /v1/audience/export", protect(a.export))
	mux.Handle("POST /v1/consents/check", protect(a.checkConsents))
	mux.Handle("PATCH /v1/customers/{id}/consents", protect(a.updateConsents))
}

// noStore keeps answers, which carry customer data, out of any cache.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// RefreshCatalog rebuilds the catalog from the database. A failure keeps the
// catalog in use, logs a warning and is returned: a stale list of cities is
// better than an API that stops validating.
func (a *API) RefreshCatalog(ctx context.Context) error {
	err := a.refresh(ctx)
	if err != nil {
		a.log.WarnContext(ctx, "catalog refresh failed; keeping the previous catalog", slog.Any("error", err))
	}
	return err
}

// RunCatalogRefresh refreshes the catalog on every tick until ctx is done. A
// ticker with [DefaultRefreshInterval] is the usual source; tests send their
// own ticks.
func (a *API) RunCatalogRefresh(ctx context.Context, ticks <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			_ = a.RefreshCatalog(ctx) // already logged and counted
		}
	}
}

func (a *API) refresh(ctx context.Context) error {
	snap, err := a.loadSnapshot(ctx)
	a.metrics.refreshed(err)
	if err != nil {
		return err
	}
	a.snap.Store(snap)
	return nil
}

func (a *API) loadSnapshot(ctx context.Context) (*snapshot, error) {
	cities, err := a.store.Cities(ctx)
	if err != nil {
		return nil, err
	}
	customers, err := a.store.CustomerCount(ctx)
	if err != nil {
		return nil, err
	}
	cat := segment.DefaultCatalog(cities)
	return &snapshot{catalog: cat, toolSchema: segment.ToolSchema(cat), customers: customers}, nil
}

// today is the date the schema reports: UTC, like the seed's reference day.
func (a *API) today() string { return a.clock.Now().UTC().Format(time.DateOnly) }

// problemRule rejects a rule that failed validation: 422 with one field error
// per problem, the path pointing into the rule, ready for Claude to repair.
func problemRule(w http.ResponseWriter, r *http.Request, errs []segment.FieldError) {
	fields := make([]httpx.FieldError, 0, len(errs))
	for _, e := range errs {
		fields = append(fields, httpx.FieldError{Field: e.Path, Code: e.Code, Message: e.Message})
	}
	httpx.WriteProblem(w, r, httpx.Problem{
		Status: http.StatusUnprocessableEntity,
		Detail: fmt.Sprintf("the audience rule has %d problem(s); see errors", len(errs)),
		Code:   contract.CodeInvalidRule,
		Errors: fields,
	})
}
