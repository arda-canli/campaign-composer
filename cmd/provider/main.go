// Command provider is the SMS or email messaging service, depending on
// PROVIDER_CHANNEL. In mock mode it imitates the real provider (Twilio for
// SMS, Resend for email); in prod mode it calls it. The app sees the same
// contract either way.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

const defaultHTTPAddr = ":8090"

func main() { service.Main("provider", run) }

type providerConfig struct {
	service.Common
	Channel string
	Mode    string
	// APIToken is the bearer token callers must present. APITokenNext is an
	// optional second one accepted during rotation: deploy it as "next",
	// switch the callers over, then promote it.
	APIToken     config.Secret
	APITokenNext config.Secret
	lifecycleConfig
	mockConfig
}

// serviceName is "sms-service" or "email-service", the name the two
// containers are known by in logs and metrics.
func (c providerConfig) serviceName() string { return c.Channel + "-service" }

func loadConfig(getenv func(string) string) (providerConfig, error) {
	l := config.New(getenv)
	common, commonErr := service.LoadCommon(l, defaultHTTPAddr)
	c := providerConfig{
		Common:  common,
		Channel: l.Required("PROVIDER_CHANNEL"),
		Mode:    l.OneOf("PROVIDER_MODE", "mock", "mock", "prod"),
		// Required, so a deployment without a token fails at startup instead
		// of running with an API that refuses everything.
		APIToken:     l.Secret("PROVIDER_API_TOKEN", true),
		APITokenNext: l.Secret("PROVIDER_API_TOKEN_NEXT", false),
	}
	lc, lifecycleErr := loadLifecycle(l)
	c.lifecycleConfig = lc
	mc, mockErr := loadMock(l, c.Mode)
	c.mockConfig = mc
	var channelErr error
	// An unset channel was already reported by Required.
	if c.Channel != "" && !slices.Contains([]string{"sms", "email"}, c.Channel) {
		channelErr = fmt.Errorf("PROVIDER_CHANNEL: must be one of sms, email (got %q)", c.Channel)
	}
	return c, service.ConfigError(l.Err(), commonErr, channelErr, lifecycleErr, mockErr)
}

// run is the testable entry point; see service.RunFunc.
func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	return runWith(ctx, args, getenv, stdout, nil)
}

// runWith is run plus a hook that reports each bound listen address, which
// lets tests start the service on an ephemeral port.
func runWith(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer, onListen service.ListenFunc) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		return serve(ctx, getenv, stdout, onListen)
	case "healthcheck":
		return healthcheck(ctx, getenv)
	default:
		return fmt.Errorf("unknown command %q (want serve or healthcheck)", cmd)
	}
}

func serve(ctx context.Context, getenv func(string) string, stdout io.Writer, onListen service.ListenFunc) error {
	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	rt, err := service.Start(ctx, stdout, service.Spec{
		Service:       cfg.serviceName(),
		Common:        cfg.Common,
		Migrations:    provider.MigrationsFS,
		MigrationsDir: provider.MigrationsDir,
		Attrs:         []slog.Attr{slog.String("channel", cfg.Channel), slog.String("mode", cfg.Mode)},
	})
	if err != nil {
		return err
	}
	defer rt.Close()

	if cfg.Mode == "prod" {
		// Only the mock behaviour exists so far (T4a); the Twilio and Resend
		// drivers come with T11. Say so loudly rather than let a prod
		// deployment look as if it delivers.
		rt.Log.WarnContext(ctx, "prod mode is not implemented yet: messages are recorded but nothing is sent to a real provider")
	}

	lc, err := newLifecycle(cfg, rt)
	if err != nil {
		return err
	}
	mock, err := newMock(cfg, rt.Registry)
	if err != nil {
		return err
	}
	svc, err := provider.NewService(provider.ServiceOptions{
		Channel: contract.Channel(cfg.Channel),
		Store:   provider.NewPostgresStore(rt.Pool),
		Planner: &lc.planner,
		Mock:    mock,
		Log:     rt.Log,
	})
	if err != nil {
		return err
	}
	api, err := provider.NewAPI(provider.APIOptions{
		Service: svc,
		Tokens:  []config.Secret{cfg.APIToken, cfg.APITokenNext},
		Metrics: provider.NewMetrics(rt.Registry, contract.Channel(cfg.Channel), cfg.Mode),
		Log:     rt.Log,
	})
	if err != nil {
		return err
	}

	// The loops share the server's lifetime: a failed loop stops the server,
	// and the server stopping stops the loops. The pool is closed only after
	// both are done (rt.Close is deferred above), so no loop writes to a
	// closed pool.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	loopsDone := make(chan error, 1)
	go func() {
		err := lc.run(runCtx)
		if err != nil {
			cancel()
		}
		loopsDone <- err
	}()
	serveErr := service.Serve(runCtx, rt.Log, onListen, rt.Server("http", cfg.HTTPAddr, api.Routes))
	cancel()
	return errors.Join(serveErr, <-loopsDone)
}

// healthcheck backs the container's HEALTHCHECK: the distroless image has no
// curl, so the binary probes itself.
func healthcheck(ctx context.Context, getenv func(string) string) error {
	return service.HealthcheckEnv(ctx, getenv, "HTTP_ADDR", defaultHTTPAddr)
}
