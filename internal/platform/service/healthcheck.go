package service

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// healthcheckTimeout keeps a hung server from hanging the container runtime's
// probe.
const healthcheckTimeout = 3 * time.Second

// Healthcheck GETs /healthz on the server listening at listenAddr and returns
// an error unless it answers 200. It is the body of each binary's
// `healthcheck` subcommand: the distroless runtime image has no shell or curl,
// so the container probes itself with its own binary.
//
// listenAddr is the address the server was told to bind, so wildcard hosts
// (":8080", "0.0.0.0:8080", "[::]:8080") are probed over loopback.
func Healthcheck(ctx context.Context, listenAddr string) error {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("healthcheck: bad address %q: %w", listenAddr, err)
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	url := "http://" + net.JoinHostPort(host, port) + "/healthz"

	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	client := &http.Client{
		// A redirect would mean something other than our health handler
		// answered; do not chase it.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: %s answered %s", url, resp.Status)
	}
	return nil
}

// HealthcheckEnv probes the address in the environment variable key (or def
// when it is unset): the form every binary's `healthcheck` subcommand takes.
// It reads only that one variable, so the probe works however much of the rest
// of the configuration the probing process lacks.
func HealthcheckEnv(ctx context.Context, getenv func(string) string, key, def string) error {
	addr := strings.TrimSpace(getenv(key))
	if addr == "" {
		addr = def
	}
	if err := CheckAddr(addr); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return Healthcheck(ctx, addr)
}
