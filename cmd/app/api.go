package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	// The container image has no time zone database; the marketer's "today"
	// needs Europe/Istanbul.
	_ "time/tzdata"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/callbacks"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/live"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/demo"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

const (
	// minSecretBytes is the shortest HMAC key accepted for a session or a
	// callback: the size of the SHA-256 output, below which the key is the
	// weakest part of the signature.
	minSecretBytes = 32

	defaultSessionTTL = 12 * time.Hour
	defaultLLMModel   = "claude-opus-5-5"
	defaultLLMEffort  = "medium"

	llmAuto      = "auto"
	llmDemo      = "demo"
	llmAnthropic = "anthropic"

	// runnerGrace is how long shutdown lets compose runs in flight finish
	// before it cancels them. A cancelled run is still persisted.
	runnerGrace = 10 * time.Second
	// istanbul is the marketer's time zone, which decides what "today" is for
	// the composer.
	istanbul = "Europe/Istanbul"
)

// apiConfig is what the api role reads on top of the settings every role
// shares.
type apiConfig struct {
	// AppEnv is "demo" or "uat".
	AppEnv string

	// DemoUsername, DemoPassword and DemoDisplayName are the one demo user
	// (D-017). SessionSecret signs the cookie, SessionSecretNext is the secret
	// being rotated in or out.
	DemoUsername, DemoDisplayName    string
	DemoPassword                     config.Secret
	SessionSecret, SessionSecretNext config.Secret
	SessionTTL                       time.Duration
	CookieSecure                     bool
	// TrustedProxies are the reverse proxies whose X-Real-IP names the client
	// (D-019).
	TrustedProxies []netip.Prefix

	// The secrets the messaging services sign their callbacks with, and the
	// ones being rotated in or out.
	SMSCallbackSecret, SMSCallbackSecretNext     config.Secret
	EmailCallbackSecret, EmailCallbackSecretNext config.Secret

	// SMSServiceMode and EmailServiceMode are how the services run ("mock" or
	// "prod"); the app only reports them.
	SMSServiceMode, EmailServiceMode string

	// WorkerURL is where the worker role serves its /readyz, which the status
	// screen probes (compose sets it). Empty means there is no worker to
	// report, as in a process that runs both roles.
	WorkerURL string

	// LLMMode is auto, demo or anthropic; LLMModel and LLMEffort feed the
	// engine and its fingerprint. AnthropicAPIKey is read only to say that it
	// is ignored.
	LLMMode, LLMModel, LLMEffort string
	AnthropicAPIKey              config.Secret
}

// loadAPI reads the api role's own settings through l. Problems the loader
// detects are recorded on l; the rest (lengths, ranges, CIDRs) are returned.
// Pass both to service.ConfigError so one startup failure lists everything
// wrong. No secret is ever put in an error.
func (c *appConfig) loadAPI(l *config.Loader) error {
	c.AppEnv = l.OneOf("APP_ENV", "demo", "demo", "uat")
	c.DemoUsername = l.Required("DEMO_USERNAME")
	c.DemoPassword = l.Secret("DEMO_PASSWORD", true)
	c.DemoDisplayName = l.String("DEMO_DISPLAY_NAME", "")
	c.SessionSecret = l.Secret("SESSION_SECRET", true)
	c.SessionSecretNext = l.Secret("SESSION_SECRET_NEXT", false)
	c.SessionTTL = l.Duration("SESSION_TTL", defaultSessionTTL)
	c.CookieSecure = l.Bool("COOKIE_SECURE", false)
	proxies := l.String("TRUSTED_PROXIES", "")

	c.SMSCallbackSecret = l.Secret("SMS_CALLBACK_SECRET", true)
	c.SMSCallbackSecretNext = l.Secret("SMS_CALLBACK_SECRET_NEXT", false)
	c.EmailCallbackSecret = l.Secret("EMAIL_CALLBACK_SECRET", true)
	c.EmailCallbackSecretNext = l.Secret("EMAIL_CALLBACK_SECRET_NEXT", false)

	c.SMSServiceMode = l.OneOf("SMS_SERVICE_MODE", "mock", "mock", "prod")
	c.EmailServiceMode = l.OneOf("EMAIL_SERVICE_MODE", "mock", "mock", "prod")
	c.WorkerURL = l.String("WORKER_URL", "")

	c.LLMMode = l.OneOf("LLM_MODE", llmAuto, llmAuto, llmDemo, llmAnthropic)
	c.LLMModel = l.String("LLM_MODEL", defaultLLMModel)
	c.LLMEffort = l.String("LLM_EFFORT", defaultLLMEffort)
	c.AnthropicAPIKey = l.Secret("ANTHROPIC_API_KEY", false)

	var errs []error
	secret := func(name string, s config.Secret) {
		// An unset one is either optional or was already reported as missing.
		if v := s.Value(); v != "" && len(v) < minSecretBytes {
			errs = append(errs, fmt.Errorf("%s: must be at least %d bytes", name, minSecretBytes))
		}
	}
	secret("SESSION_SECRET", c.SessionSecret)
	secret("SESSION_SECRET_NEXT", c.SessionSecretNext)
	secret("SMS_CALLBACK_SECRET", c.SMSCallbackSecret)
	secret("SMS_CALLBACK_SECRET_NEXT", c.SMSCallbackSecretNext)
	secret("EMAIL_CALLBACK_SECRET", c.EmailCallbackSecret)
	secret("EMAIL_CALLBACK_SECRET_NEXT", c.EmailCallbackSecretNext)

	if c.SessionTTL < time.Second {
		errs = append(errs, fmt.Errorf("SESSION_TTL: must be at least 1s (got %s)", c.SessionTTL))
	}
	// Not echoed: a URL can carry credentials.
	if c.WorkerURL != "" {
		if err := checkHTTPURL(c.WorkerURL); err != nil {
			errs = append(errs, fmt.Errorf("WORKER_URL: %w", err))
		}
	}
	prefixes, err := parseProxies(proxies)
	if err != nil {
		errs = append(errs, fmt.Errorf("TRUSTED_PROXIES: %w", err))
	}
	c.TrustedProxies = prefixes
	if c.LLMMode == llmAnthropic {
		errs = append(errs, errors.New("LLM_MODE: the Anthropic client is not built yet (T9b); use auto or demo"))
	}
	return errors.Join(errs...)
}

// parseProxies reads comma-separated CIDRs. Blanks around an entry, and an
// empty entry, are ignored; anything else must be a prefix such as
// 172.18.0.0/16. A bare address is refused: it would be easy to trust one
// host when a whole network was meant, or the reverse.
func parseProxies(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("%q is not a CIDR such as 172.18.0.0/16", part)
		}
		out = append(out, p)
	}
	return out, nil
}

// overrides are the parts of the api role a test replaces.
type overrides struct {
	// LLM is used instead of the one LLM_MODE selects.
	LLM llm.LLM
	// Catalog changes the catalog cache's options (its Source is already set),
	// to inject the clock-free seams it has.
	Catalog func(*catalogOptions)
}

// apiRole is the api role's parts that outlive their construction: what has
// to be started, stopped and mounted.
type apiRole struct {
	log     *slog.Logger
	auth    *auth.Auth
	api     *api.API
	runner  *runner.Runner
	hub     *live.Hub
	hooks   *callbacks.Handler
	catalog *catalogCache
	// http is the one client the role's calls to the crm and the two services
	// go through, so its idle connections are closed in one place.
	http *http.Client

	hubCancel context.CancelFunc
	hubDone   chan struct{}
	stopOnce  sync.Once
}

// buildAPI builds and starts the api role: the session, the campaign API, the
// compose runner, the live hub and the callback intake. It waits for the
// crm's catalog first, since the crm may still be starting. On an error
// whatever was started is stopped again.
func (c appConfig) buildAPI(ctx context.Context, rt *service.Runtime, insert approval.Inserter, ov overrides) (_ *apiRole, err error) {
	role := &apiRole{log: rt.Log, http: newInternalHTTPClient()}
	defer func() {
		if err != nil {
			role.shutdown(ctx)
		}
	}()

	crm, err := crmclient.New(crmclient.Options{BaseURL: c.CRMURL, Token: c.CRMToken, HTTPClient: role.http})
	if err != nil {
		return nil, fmt.Errorf("crm client: %w", err)
	}
	co := catalogOptions{Source: crm, Log: rt.Log}
	if ov.Catalog != nil {
		ov.Catalog(&co)
	}
	role.catalog = newCatalogCache(co)
	if err := role.catalog.Start(ctx); err != nil {
		return nil, err
	}

	role.auth, err = auth.New(auth.Options{
		Username: c.DemoUsername, Password: c.DemoPassword, DisplayName: c.DemoDisplayName,
		Secret: c.SessionSecret, SecretNext: c.SessionSecretNext, TTL: c.SessionTTL, Secure: c.CookieSecure,
		TrustedProxies: c.TrustedProxies, Log: rt.Log, Registerer: rt.Registry,
	})
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}

	st := store.New(rt.Pool, clock.Real{})
	approver, err := approval.NewService(approval.Options{Store: st, Jobs: insert, CRM: crm, Log: rt.Log})
	if err != nil {
		return nil, fmt.Errorf("approval: %w", err)
	}

	sms, err := providerclient.New(providerclient.Options{BaseURL: c.SMSServiceURL, Token: c.SMSServiceToken, HTTPClient: role.http})
	if err != nil {
		return nil, fmt.Errorf("sms service client: %w", err)
	}
	email, err := providerclient.New(providerclient.Options{BaseURL: c.EmailServiceURL, Token: c.EmailServiceToken, HTTPClient: role.http})
	if err != nil {
		return nil, fmt.Errorf("email service client: %w", err)
	}
	role.api, err = api.New(api.Options{
		Store: st, Approver: approver, CRM: crm, Catalog: role.catalog.Catalog,
		Probes: c.probes(rt.Pool, role.http),
		// The insight panels: the audience funnel and the sample use the crm
		// and the customer count the catalog cache already holds; the stats,
		// the queue depth and the pacer state are read from our own database
		// through the packages that own those tables.
		CustomerCount: role.catalog.CustomerCount, Sampler: crm, CampaignStats: st,
		Queues: queue.NewDepthReader(rt.Pool), Pacer: pacer.NewStateReader(rt.Pool),
		App: api.AppInfo{
			Environment: c.AppEnv, LLMMode: c.effectiveLLMMode(), LLMModel: c.LLMModel, Version: buildVersion(),
			Pacing: api.Pacing{SMSPerSec: c.SMSRatePerSec, EmailPerSec: c.EmailRatePerSec, Headroom: c.effectiveHeadroom()},
		},
		Stats: map[domain.Channel]api.StatsSource{domain.ChannelSMS: sms, domain.ChannelEmail: email},
		Log:   rt.Log, Registerer: rt.Registry,
	})
	if err != nil {
		return nil, err
	}

	model := ov.LLM
	if model == nil {
		if model, err = c.newLLM(ctx, rt.Log); err != nil {
			return nil, err
		}
	}
	engine, err := composer.NewEngine(composer.Options{
		LLM: model, CRM: crm, Catalog: role.catalog.Catalog(), Model: c.LLMModel, Effort: c.LLMEffort,
		Log: rt.Log, Registerer: rt.Registry,
	})
	if err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(istanbul)
	if err != nil {
		return nil, fmt.Errorf("time zone: %w", err)
	}
	role.runner, err = runner.New(runner.Options{
		Engine: engine, Store: st, Model: c.LLMModel, Location: loc,
		CustomerCount: role.catalog.CustomerCount, Log: rt.Log, Registerer: rt.Registry,
	})
	if err != nil {
		return nil, err
	}

	role.hub, err = live.NewHub(live.Options{Pool: rt.Pool, Store: st, Log: rt.Log, Registerer: rt.Registry})
	if err != nil {
		return nil, err
	}
	role.hooks, err = callbacks.New(callbacks.Options{
		Applier: st,
		Verifiers: map[domain.Channel]signing.Verifier{
			domain.ChannelSMS:   {Secrets: secretsOf(c.SMSCallbackSecret, c.SMSCallbackSecretNext)},
			domain.ChannelEmail: {Secrets: secretsOf(c.EmailCallbackSecret, c.EmailCallbackSecretNext)},
		},
		Log: rt.Log, Registerer: rt.Registry,
	})
	if err != nil {
		return nil, err
	}

	// Last, so that nothing above can fail with the hub already running.
	hubCtx, cancel := context.WithCancel(ctx)
	role.hubCancel, role.hubDone = cancel, make(chan struct{})
	go func() {
		defer close(role.hubDone)
		if err := role.hub.Run(hubCtx); err != nil {
			rt.Log.ErrorContext(hubCtx, "live hub stopped", slog.Any("error", err))
		}
	}()
	return role, nil
}

// probes are what /v1/system checks, in the order the status screen lists them:
// the api itself (it answered, so it is up; its mode is the environment), the
// database, the worker where the deployment says where it is, and then the crm
// and the two messaging services. The worker is optional because a process
// that runs both roles has no separate one to ask.
func (c appConfig) probes(pool interface{ Ping(context.Context) error }, hc *http.Client) []api.Probe {
	probes := []api.Probe{
		{Name: "api", Mode: c.AppEnv, Check: func(context.Context) error { return nil }},
		{Name: "postgres", Check: pool.Ping},
	}
	if c.WorkerURL != "" {
		probes = append(probes, api.Probe{Name: "worker", Check: readyProbe(hc, c.WorkerURL)})
	}
	return append(probes,
		// The crm is ours and runs as a mock in every environment: it is the
		// stand-in for a customer's own CRM.
		api.Probe{Name: "crm", Mode: "mock", Check: readyProbe(hc, c.CRMURL)},
		api.Probe{Name: "sms-service", Mode: c.SMSServiceMode, Check: readyProbe(hc, c.SMSServiceURL)},
		api.Probe{Name: "email-service", Mode: c.EmailServiceMode, Check: readyProbe(hc, c.EmailServiceURL)},
	)
}

// effectiveLLMMode is the mode the app really runs in: auto is the demo until
// the Anthropic client exists (T9b).
func (c appConfig) effectiveLLMMode() string {
	if c.LLMMode == llmAnthropic {
		return api.LLMAnthropic
	}
	return api.LLMDemo
}

// newLLM picks the model by LLM_MODE. Only the demo exists yet; the key is
// never logged, only its presence.
func (c appConfig) newLLM(ctx context.Context, log *slog.Logger) (llm.LLM, error) {
	switch c.LLMMode {
	case llmAuto, llmDemo:
		if c.AnthropicAPIKey.Value() != "" {
			log.WarnContext(ctx, "ANTHROPIC_API_KEY is set but ignored: the Anthropic client is not built yet (T9b), so the demo LLM is used")
		}
		return demo.New(demo.Options{}), nil
	default:
		// Config loading refuses LLM_MODE=anthropic; this is the backstop.
		return nil, fmt.Errorf("LLM_MODE %q: the Anthropic client is not built yet (T9b)", c.LLMMode)
	}
}

// secretsOf lists the secrets in force: the current one and, while rotating,
// the next. An empty one is left out, which signing would ignore anyway.
func secretsOf(current, next config.Secret) [][]byte {
	out := [][]byte{[]byte(current.Value())}
	if next != "" {
		out = append(out, []byte(next.Value()))
	}
	return out
}

// mountRoutes registers everything the api role serves on mux. The callback
// intake is the one business route outside the session: the messaging
// services have no cookie, and each event carries an HMAC instead.
func (r *apiRole) mountRoutes(mux *http.ServeMux) {
	r.auth.Routes(mux)
	r.api.Routes(mux, r.auth.Require)
	mux.Handle(runner.RoutePattern, r.auth.Require(r.runner.Handler()))
	mux.Handle(live.RoutePattern, r.auth.Require(r.hub.Handler()))
	r.hooks.Routes(mux)
}

// shutdown stops what buildAPI started, in the order the pieces depend on each
// other: compose runs in flight finish and persist first (they use the pool and
// the catalog), then the hub, whose LISTEN connection must be back in the pool
// before it can close. It is safe to call more than once.
func (r *apiRole) shutdown(ctx context.Context) {
	r.stopOnce.Do(func() {
		if r.runner != nil {
			graceCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runnerGrace)
			if err := r.runner.Close(graceCtx); err != nil {
				r.log.ErrorContext(ctx, "closing the compose runner failed", slog.Any("error", err))
			}
			cancel()
			r.log.InfoContext(ctx, "compose runner closed")
		}
		if r.hubDone != nil {
			r.hub.Close()
			r.hubCancel()
			<-r.hubDone
			r.log.InfoContext(ctx, "live hub closed")
		}
		if r.catalog != nil {
			r.catalog.Stop()
		}
		r.http.CloseIdleConnections()
	})
}

// newInternalHTTPClient is the client for the crm and the two services, which
// are on the internal network: no proxy picked up from the environment, and a
// redirect is a misconfiguration that must not carry a bearer token anywhere
// else. It has no timeout of its own: every call has a context deadline.
func newInternalHTTPClient() *http.Client {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{}
	}
	t := base.Clone()
	t.Proxy = nil
	t.MaxIdleConnsPerHost = 32
	return &http.Client{
		Transport:     t,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// readyProbe checks a service by its /readyz, which answers 200 only when the
// service can do its work. The API gives each probe its own deadline.
func readyProbe(hc *http.Client, base string) func(context.Context) error {
	target := strings.TrimRight(base, "/") + "/readyz"
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
		if err != nil {
			return err
		}
		resp, err := hc.Do(req)
		if err != nil {
			return err
		}
		// Read to the end and close, so the connection goes back to the pool.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("readyz answered %d", resp.StatusCode)
		}
		return nil
	}
}

// buildVersion is the module version the binary was built with, or "dev" for
// a build that has none (go run, go test, an untagged Docker build).
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	return versionOf(info, ok)
}

func versionOf(info *debug.BuildInfo, ok bool) string {
	if !ok || info == nil || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	return info.Main.Version
}

// effectiveHeadroom is the headroom the worker's pacer really uses: unset (0)
// means the pacer's default. The api does not run the pacer; it reports the
// worker's numbers, read from the same variables, for the approve screen.
func (c appConfig) effectiveHeadroom() float64 {
	if c.PacerHeadroom == 0 {
		return pacer.DefaultHeadroom
	}
	return c.PacerHeadroom
}
