// Package api is the campaign HTTP API the browser is built against: creating,
// listing and reading campaigns, editing a draft with server-side validation
// (F3), a dry-run check that drives the review screen's live counters,
// approval, the message lists and one message's timeline, and the status of
// the system's services.
//
// Composing (Claude proposing the audience and the copy) and the live stream
// are other packages; this one is everything the marketer does with a campaign
// once it exists.
//
// Every route is registered behind the caller's authentication middleware
// (D-017), and none of them takes the approver from the request: the approver
// is always the signed-in user. The JSON shapes are the contract of the UI, so
// they live in one place (shapes.go) and are tested key by key.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	// DefaultProbeTimeout is how long /v1/system waits for a service before
	// it reports it down.
	DefaultProbeTimeout = time.Second

	// maxBodyBytes bounds a request body. The largest legal one is an email
	// body of 5,000 characters plus a rule of ten conditions; 128 KiB leaves
	// room for the multi-byte text of any of our languages.
	maxBodyBytes = 128 << 10
)

// Store is what the API reads and writes of the campaign database.
// *store.Store implements it; tests wrap it to count queries and to produce
// failures a healthy database never does.
type Store interface {
	CreateCampaign(ctx context.Context, c domain.Campaign) error
	GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error)
	ListCampaigns(ctx context.Context, limit int, before *uuid.UUID) ([]domain.CampaignSummary, error)
	UpdateDraft(ctx context.Context, id uuid.UUID, version int, d domain.Draft) (domain.Campaign, error)
	Unschedule(ctx context.Context, id uuid.UUID, version int) (domain.Campaign, error)
	CountsByState(ctx context.Context, campaignID uuid.UUID) (domain.Counts, error)
	TotalsForCampaigns(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]domain.Counts, error)
	GetMessage(ctx context.Context, id uuid.UUID) (domain.Message, error)
	ListMessages(ctx context.Context, campaignID uuid.UUID, channel domain.Channel, state domain.MessageState, limit int, before *uuid.UUID) ([]domain.Message, error)
	DeliveryEventsFor(ctx context.Context, messageID uuid.UUID) ([]store.DeliveryEventRecord, error)
	AttemptsFor(ctx context.Context, messageID uuid.UUID) ([]domain.Attempt, error)
}

// Approver approves a draft campaign, for now or, with a send time, for later.
// *approval.Service implements it. Its errors are the approval package's typed
// ones (ValidationError, DependencyError) and the store's ErrNotFound,
// ErrConflict and ErrScheduled.
type Approver interface {
	Approve(ctx context.Context, id uuid.UUID, approver string, version int, sendAt *time.Time) (domain.Campaign, error)
}

// Counter sizes an audience rule. *crmclient.Client implements it.
type Counter interface {
	Count(ctx context.Context, r segment.Rule) (crmclient.Count, error)
}

// Probe checks one service for /v1/system.
type Probe struct {
	// Name is what the status screen calls the service, e.g. "crm".
	Name string
	// Mode says how the service runs, e.g. "mock" or "prod"; it may be empty.
	Mode string
	// Check returns nil when the service answers. It must honour ctx: the
	// API gives up on it when ctx ends.
	Check func(ctx context.Context) error
}

// Sampler draws a few customers of an audience, masked. *crmclient.Client
// implements it. The same seed gives the same customers.
type Sampler interface {
	Sample(ctx context.Context, r segment.Rule, limit int, seed string) ([]crmclient.Customer, error)
}

// QueueDepth reports how many jobs each queue holds. *queue.DepthReader
// implements it.
type QueueDepth interface {
	Depths(ctx context.Context) ([]queue.Depth, error)
}

// PacerState reports each channel's throttle: whether a 429 has paused it and
// how far ahead its slots are booked. *pacer.StateReader implements it.
type PacerState interface {
	States(ctx context.Context) ([]pacer.State, error)
}

// CampaignStatsReader reads how a campaign's run went from our own database.
// *store.Store implements it.
type CampaignStatsReader interface {
	CampaignStats(ctx context.Context, id uuid.UUID) (store.CampaignStats, error)
}

// StatsSource reads what one messaging service counted of a campaign.
// *providerclient.Client implements it.
type StatsSource interface {
	Stats(ctx context.Context, campaignID string) (contract.Stats, error)
}

// DefaultStatsTimeout is how long provider-stats waits for the two services
// together.
const DefaultStatsTimeout = 2 * time.Second

// DefaultFunnelTimeout is how long the audience funnel waits for all of its
// counts together.
const DefaultFunnelTimeout = 3 * time.Second

// Options configures New.
type Options struct {
	Store    Store
	Approver Approver
	CRM      Counter
	// Catalog returns the current audience catalog, from the CRM's schema;
	// the caller refreshes it. Rules are validated against it before the CRM
	// is asked to count them.
	Catalog func() segment.Catalog
	// Probes are the services /v1/system reports, in the order given.
	Probes []Probe
	// ProbeTimeout is how long a probe may take; zero means DefaultProbeTimeout.
	ProbeTimeout time.Duration
	// App describes the deployment for GET /v1/app.
	App AppInfo
	// Stats are the services provider-stats asks, per channel; a channel
	// without one is reported as null.
	Stats map[domain.Channel]StatsSource
	// StatsTimeout bounds the stats calls together; zero means
	// DefaultStatsTimeout.
	StatsTimeout time.Duration
	// CustomerCount is how many customers there are, the first step of the
	// audience funnel. Nil answers the funnel with 503.
	CustomerCount func(ctx context.Context) (int, error)
	// FunnelTimeout bounds all the counts of one funnel together; zero means
	// DefaultFunnelTimeout.
	FunnelTimeout time.Duration
	// Sampler draws the sample customers of an audience. Nil answers the
	// sample route with 503.
	Sampler Sampler
	// CampaignStats reads the numbers of a campaign's run (the stats route).
	// Nil answers the route with 503.
	CampaignStats CampaignStatsReader
	// ComposeRecords reads Claude's last proposal and the compose run records
	// (the proposal and runs routes). Nil answers both routes with 503.
	ComposeRecords ComposeRecords
	// Queues and Pacer are the two parts of /v1/system beyond the services:
	// the depth of the job queues and the state of the send pacer. A nil one
	// leaves its part null.
	Queues QueueDepth
	Pacer  PacerState
	// Clock supplies "now" for /v1/system; nil means the system clock.
	Clock clock.Clock
	// Log receives failures, never a request body: nothing logged here can
	// contain a brief, a message text or an address. Nil discards.
	Log *slog.Logger
	// Registerer receives the metrics; nil leaves them unexposed.
	Registerer prometheus.Registerer
}

// API is the campaign API. It is safe for concurrent use.
type API struct {
	store        Store
	approver     Approver
	crm          Counter
	catalog      func() segment.Catalog
	probes       []Probe
	probeTimeout time.Duration
	app          AppInfo
	stats        map[domain.Channel]StatsSource
	statsTimeout time.Duration
	customers    func(ctx context.Context) (int, error)
	funnelTime   time.Duration
	sampler      Sampler
	runStats     CampaignStatsReader
	records      ComposeRecords
	queues       QueueDepth
	pacer        PacerState
	clock        clock.Clock
	log          *slog.Logger
	metrics      *metrics
	vars         map[string]content.Var
	limits       content.Limits
}

// New validates o, reporting every problem at once, and returns the API.
func New(o Options) (*API, error) {
	var problems []error
	bad := func(msg string) { problems = append(problems, errors.New("api: "+msg)) }
	if o.Store == nil {
		bad("a store is required")
	}
	if o.Approver == nil {
		bad("an approver is required")
	}
	if o.CRM == nil {
		bad("a crm client is required")
	}
	if o.Catalog == nil {
		bad("a catalog source is required")
	}
	if o.ProbeTimeout < 0 {
		bad("ProbeTimeout must not be negative (zero means " + DefaultProbeTimeout.String() + ")")
	}
	if o.StatsTimeout < 0 {
		bad("StatsTimeout must not be negative (zero means " + DefaultStatsTimeout.String() + ")")
	}
	if o.FunnelTimeout < 0 {
		bad("FunnelTimeout must not be negative (zero means " + DefaultFunnelTimeout.String() + ")")
	}
	for ch, src := range o.Stats {
		if !ch.Valid() {
			bad(fmt.Sprintf("Stats has a source for %q, which is not a channel", ch))
		}
		if src == nil {
			bad(fmt.Sprintf("Stats has no source for %s: leave the channel out instead", ch))
		}
	}
	if !slices.Contains([]string{"", EnvDemo, EnvUAT}, o.App.Environment) {
		bad(fmt.Sprintf("App.Environment must be %q or %q (got %q)", EnvDemo, EnvUAT, o.App.Environment))
	}
	if p := o.App.Pacing; p.SMSPerSec < 0 || p.EmailPerSec < 0 || !(p.Headroom >= 0 && p.Headroom < 0.5) {
		bad(fmt.Sprintf("App.Pacing must have rates of at least 0 and a headroom from 0 up to but not including 0.5 (got %d, %d, %v)",
			p.SMSPerSec, p.EmailPerSec, p.Headroom))
	}
	if !slices.Contains([]string{"", LLMDemo, LLMAnthropic}, o.App.LLMMode) {
		bad(fmt.Sprintf("App.LLMMode must be %q or %q (got %q)", LLMDemo, LLMAnthropic, o.App.LLMMode))
	}
	seen := make(map[string]bool, len(o.Probes))
	for i, p := range o.Probes {
		switch {
		case p.Name == "":
			bad(fmt.Sprintf("probe %d has no name", i))
		case seen[p.Name]:
			bad(fmt.Sprintf("probe name %q is used twice", p.Name))
		case p.Check == nil:
			bad(fmt.Sprintf("probe %q has no check", p.Name))
		}
		seen[p.Name] = true
	}
	m, err := newMetrics(o.Registerer)
	if err != nil {
		problems = append(problems, fmt.Errorf("api: %w", err))
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}

	a := &API{
		store: o.Store, approver: o.Approver, crm: o.CRM, catalog: o.Catalog,
		probes: o.Probes, probeTimeout: o.ProbeTimeout, app: o.App, stats: maps.Clone(o.Stats), statsTimeout: o.StatsTimeout,
		customers: o.CustomerCount, funnelTime: o.FunnelTimeout, sampler: o.Sampler, runStats: o.CampaignStats, records: o.ComposeRecords, queues: o.Queues, pacer: o.Pacer,
		clock: o.Clock, log: o.Log, metrics: m,
		vars: content.DefaultVars(), limits: content.DefaultLimits(),
	}
	if a.probeTimeout == 0 {
		a.probeTimeout = DefaultProbeTimeout
	}
	if a.statsTimeout == 0 {
		a.statsTimeout = DefaultStatsTimeout
	}
	if a.funnelTime == 0 {
		a.funnelTime = DefaultFunnelTimeout
	}
	a.app = a.app.withDefaults()
	if a.clock == nil {
		a.clock = clock.Real{}
	}
	if a.log == nil {
		a.log = slog.New(slog.DiscardHandler)
	}
	return a, nil
}

// route is one registered pattern and its handler.
type route struct {
	pattern string
	handler http.HandlerFunc
}

// routes is the single list of the API's routes: Routes registers it and
// Patterns reports it, so a test that walks every route cannot miss one.
func (a *API) routes() []route {
	return []route{
		{"POST /v1/campaigns", a.create},
		{"GET /v1/campaigns", a.list},
		{"GET /v1/campaigns/{id}", a.get},
		{"PATCH /v1/campaigns/{id}", a.patch},
		{"POST /v1/campaigns/{id}/check", a.check},
		{"POST /v1/campaigns/{id}/approve", a.approve},
		{"POST /v1/campaigns/{id}/unschedule", a.unschedule},
		{"GET /v1/campaigns/{id}/messages", a.listMessages},
		{"GET /v1/campaigns/{id}/messages/{mid}", a.getMessage},
		{"GET /v1/system", a.system},
		{"GET /v1/app", a.appInfo},
		{"GET /v1/campaigns/{id}/provider-stats", a.providerStats},
		{"GET /v1/campaigns/{id}/funnel", a.funnel},
		{"GET /v1/campaigns/{id}/sample", a.sample},
		{"GET /v1/campaigns/{id}/stats", a.campaignStats},
		{"GET /v1/campaigns/{id}/proposal", a.proposal},
		{"GET /v1/campaigns/{id}/runs", a.composeRuns},
	}
}

// Patterns lists the ServeMux patterns Routes registers.
func (a *API) Patterns() []string {
	routes := a.routes()
	out := make([]string, len(routes))
	for i, r := range routes {
		out[i] = r.pattern
	}
	return out
}

// Routes registers the API on mux, every route wrapped with require, the
// session check. A nil require is a wiring bug that would publish the API
// without authentication, so it panics at startup instead.
func (a *API) Routes(mux *http.ServeMux, require func(http.Handler) http.Handler) {
	if require == nil {
		panic("api: Routes needs the authentication middleware")
	}
	for _, r := range a.routes() {
		mux.Handle(r.pattern, require(noStore(r.handler)))
	}
}

// noStore keeps browsers and proxies from caching an answer: they carry
// personal data and live numbers.
func noStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}
