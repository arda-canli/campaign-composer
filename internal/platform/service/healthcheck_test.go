package service_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/service"
)

func healthServer(t *testing.T, status int) (addr string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func TestHealthcheck_HealthyServer(t *testing.T) {
	addr := healthServer(t, http.StatusOK)
	if err := service.Healthcheck(t.Context(), addr); err != nil {
		t.Fatalf("Healthcheck: %v", err)
	}
}

func TestHealthcheck_AcceptsListenAddressForms(t *testing.T) {
	// A service configured with ":8080" or "0.0.0.0:8080" is reached over
	// loopback by its own healthcheck.
	_, port, _ := net.SplitHostPort(healthServer(t, http.StatusOK))
	for _, addr := range []string{":" + port, "0.0.0.0:" + port, "[::]:" + port} {
		if err := service.Healthcheck(t.Context(), addr); err != nil {
			t.Errorf("Healthcheck(%q): %v", addr, err)
		}
	}
}

func TestHealthcheck_UnhealthyStatusFails(t *testing.T) {
	addr := healthServer(t, http.StatusServiceUnavailable)
	if err := service.Healthcheck(t.Context(), addr); err == nil {
		t.Fatal("a 503 must fail the check")
	}
}

func TestHealthcheck_ClosedPortFails(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	if err := service.Healthcheck(t.Context(), addr); err == nil {
		t.Fatal("a closed port must fail the check")
	}
}

func TestHealthcheck_BadAddress(t *testing.T) {
	if err := service.Healthcheck(t.Context(), "not-an-address"); err == nil {
		t.Fatal("expected an error for an address without a port")
	}
}
