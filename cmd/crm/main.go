// Command crm is the CRM service: the customer database the campaign app
// queries like any external system. It has two subcommands: serve (the
// default) runs the HTTP service, seed fills the database with fake users.
package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/arda-canli/campaign-composer/internal/crm"
	"github.com/arda-canli/campaign-composer/internal/crm/api"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
)

const defaultHTTPAddr = ":8070"

func main() { service.Main("crm", run) }

// loadConfig reads the settings every subcommand needs.
func loadConfig(getenv func(string) string) (service.Common, error) {
	l := config.New(getenv)
	common, commonErr := service.LoadCommon(l, defaultHTTPAddr)
	return common, service.ConfigError(l.Err(), commonErr)
}

// serveConfig is what "serve" reads: the common settings plus the API tokens.
type serveConfig struct {
	service.Common
	// APIToken is the bearer token callers must present. APITokenNext is an
	// optional second one accepted during rotation: deploy it as "next",
	// switch the callers over, then promote it.
	APIToken     config.Secret
	APITokenNext config.Secret
}

// loadServeConfig is loadConfig plus the token. Only serving needs it, so
// seeding a database does not have to be given a secret it never uses.
func loadServeConfig(getenv func(string) string) (serveConfig, error) {
	l := config.New(getenv)
	common, commonErr := service.LoadCommon(l, defaultHTTPAddr)
	c := serveConfig{
		Common: common,
		// Required, so a deployment without a token fails at startup instead
		// of running with an API that refuses everything.
		APIToken:     l.Secret("CRM_API_TOKEN", true),
		APITokenNext: l.Secret("CRM_API_TOKEN_NEXT", false),
	}
	return c, service.ConfigError(l.Err(), commonErr)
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
	case "seed":
		return seedCmd(ctx, args[1:], getenv, stdout, clock.Real{})
	case "healthcheck":
		return healthcheck(ctx, getenv)
	default:
		return fmt.Errorf("unknown command %q (want serve, seed or healthcheck)", cmd)
	}
}

func serve(ctx context.Context, getenv func(string) string, stdout io.Writer, onListen service.ListenFunc) error {
	cfg, err := loadServeConfig(getenv)
	if err != nil {
		return err
	}
	rt, err := service.Start(ctx, stdout, service.Spec{
		Service:       "crm",
		Common:        cfg.Common,
		Migrations:    crm.MigrationsFS,
		MigrationsDir: crm.MigrationsDir,
	})
	if err != nil {
		return err
	}
	defer rt.Close()

	a, err := api.New(ctx, api.Options{
		Store:   store.New(rt.Pool),
		Tokens:  []config.Secret{cfg.APIToken, cfg.APITokenNext},
		Clock:   clock.Real{},
		Metrics: api.NewMetrics(rt.Registry),
		Log:     rt.Log,
	})
	if err != nil {
		return err
	}

	// The refresh loop shares the server's lifetime. The pool is closed only
	// after the loop is done (rt.Close is deferred above), so a refresh never
	// runs on a closed pool.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ticker := time.NewTicker(api.DefaultRefreshInterval)
	defer ticker.Stop()
	refreshDone := make(chan struct{})
	go func() {
		defer close(refreshDone)
		a.RunCatalogRefresh(runCtx, ticker.C)
	}()

	serveErr := service.Serve(runCtx, rt.Log, onListen, rt.Server("http", cfg.HTTPAddr, a.Routes))
	cancel()
	<-refreshDone
	return serveErr
}

// healthcheck backs the container's HEALTHCHECK: the distroless image has no
// curl, so the binary probes itself.
func healthcheck(ctx context.Context, getenv func(string) string) error {
	return service.HealthcheckEnv(ctx, getenv, "HTTP_ADDR", defaultHTTPAddr)
}
