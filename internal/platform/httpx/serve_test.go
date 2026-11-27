package httpx_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"runtime"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

func TestDefaultServerConfig(t *testing.T) {
	cfg := httpx.DefaultServerConfig(":8080")
	want := httpx.ServerConfig{
		Addr:              ":8080",
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ShutdownTimeout:   20 * time.Second,
	}
	if cfg != want {
		t.Errorf("DefaultServerConfig = %+v, want %+v", cfg, want)
	}
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// waitUntilRefusing blocks until the listener at addr stops accepting, which
// is the first thing http.Server.Shutdown does. It spins on Gosched instead
// of sleeping so the test stays deterministic and free of time.Sleep.
func waitUntilRefusing(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", addr)
		if err != nil {
			return
		}
		_ = conn.Close()
		runtime.Gosched()
	}
	t.Fatal("server kept accepting connections after shutdown was requested")
}

func TestServeShutsDownCleanlyAndDrainsInFlightRequest(t *testing.T) {
	ln := listen(t)
	buf, _ := newLogger(t)

	started := make(chan struct{})
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		// Shutdown must not cancel the contexts of requests it is draining.
		if err := r.Context().Err(); err != nil {
			_, _ = io.WriteString(w, "request context was canceled: "+err.Error())
			return
		}
		_, _ = io.WriteString(w, "finished")
	})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	served := make(chan error, 1)
	go func() {
		served <- httpx.Serve(ctx, ln, httpx.DefaultServerConfig(ln.Addr().String()), h, jsonLogger(buf))
	}()

	type result struct {
		body string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), nil)
		if err != nil {
			got <- result{err: err}
			return
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			got <- result{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		got <- result{body: string(b), err: err}
	}()

	<-started
	cancel()
	waitUntilRefusing(t, ln.Addr().String()) // shutdown has begun; the request is still in flight
	close(release)

	if r := <-got; r.err != nil || r.body != "finished" {
		t.Fatalf("in-flight request = %q, %v; want it to complete during shutdown", r.body, r.err)
	}
	if err := <-served; err != nil {
		t.Fatalf("Serve = %v, want nil on clean shutdown", err)
	}
}

func TestServeReturnsErrorWhenShutdownTimeoutExpires(t *testing.T) {
	ln := listen(t)
	buf, _ := newLogger(t)

	started := make(chan struct{})
	stuck := make(chan struct{})
	defer close(stuck)
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-stuck
	})

	cfg := httpx.DefaultServerConfig(ln.Addr().String())
	cfg.ShutdownTimeout = 50 * time.Millisecond

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- httpx.Serve(ctx, ln, cfg, h, jsonLogger(buf)) }()

	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), nil)
		if err != nil {
			return
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()

	<-started
	cancel()
	err := <-served
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Serve = %v, want an error wrapping context.DeadlineExceeded", err)
	}
}

func TestServeReturnsListenerErrors(t *testing.T) {
	ln := listen(t)
	_ = ln.Close()
	buf, _ := newLogger(t)

	err := httpx.Serve(t.Context(), ln, httpx.DefaultServerConfig(""), http.NotFoundHandler(), jsonLogger(buf))
	if err == nil {
		t.Fatal("Serve on a closed listener returned nil")
	}
}

func TestServeAppliesTimeoutsFromConfig(t *testing.T) {
	// A client that never finishes its headers must be cut off by
	// ReadHeaderTimeout instead of holding a connection forever.
	ln := listen(t)
	buf, _ := newLogger(t)
	cfg := httpx.DefaultServerConfig(ln.Addr().String())
	cfg.ReadHeaderTimeout = 50 * time.Millisecond

	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- httpx.Serve(ctx, ln, cfg, http.NotFoundHandler(), jsonLogger(buf)) }()

	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n")); err != nil { // headers never terminated
		t.Fatal(err)
	}
	if _, err := io.ReadAll(conn); err != nil {
		t.Fatalf("server did not close the stalled connection cleanly: %v", err)
	}

	cancel()
	if err := <-served; err != nil {
		t.Fatalf("Serve = %v", err)
	}
}
