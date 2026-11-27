// Package servicetest starts a service's run function inside a test and finds
// the addresses it bound, so every binary's tests can talk to a real server
// without choosing ports.
package servicetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/service"
)

// stopTimeout bounds how long Stop waits for the service to shut down.
const stopTimeout = 30 * time.Second

// Instance is a running service.
type Instance struct {
	urls   map[string]string
	cancel context.CancelFunc
	done   chan error
	once   sync.Once
	err    error
}

// Start runs run on its own goroutine and returns once every server in names
// has reported its listen address. It fails the test if run returns first.
// The service is stopped when the test ends if the test has not stopped it.
func Start(t testing.TB, names []string, run func(ctx context.Context, onListen service.ListenFunc) error) *Instance {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	listened := make(chan [2]string, len(names)+1)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, func(name string, addr net.Addr) { listened <- [2]string{name, addr.String()} })
	}()

	inst := &Instance{urls: make(map[string]string, len(names)), cancel: cancel, done: done}
	t.Cleanup(func() {
		if err := inst.Stop(); err != nil {
			t.Errorf("servicetest: service stopped with error: %v", err)
		}
	})

	for len(inst.urls) < len(names) {
		select {
		case l := <-listened:
			inst.urls[l[0]] = "http://" + l[1]
		case err := <-done:
			done <- err // leave the result for Stop
			t.Fatalf("servicetest: service exited before listening: %v", err)
		}
	}
	return inst
}

// URL returns the base URL of the named server.
func (i *Instance) URL(name string) string { return i.urls[name] }

// Addr returns the host:port the named server is listening on.
func (i *Instance) Addr(name string) string { return strings.TrimPrefix(i.urls[name], "http://") }

// Stop cancels the service and returns what run returned. It is idempotent.
func (i *Instance) Stop() error {
	i.once.Do(func() {
		i.cancel()
		select {
		case i.err = <-i.done:
		case <-time.After(stopTimeout):
			i.err = errors.New("service did not stop in time")
		}
	})
	return i.err
}

// Get fetches url and returns the status code and body.
func Get(t testing.TB, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatalf("servicetest: build request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("servicetest: GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("servicetest: read %s: %v", url, fmt.Sprint(err))
	}
	return resp.StatusCode, string(body)
}

// Buffer is an io.Writer a logger can write to from several goroutines while
// a test reads what was logged.
type Buffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write implements io.Writer.
func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *Buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Records parses the buffer as JSON log lines. Lines that are not JSON objects
// fail the test, since a service that logs anything else to stdout is broken.
func (b *Buffer) Records(t testing.TB) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if line == "" {
			continue
		}
		rec := map[string]any{}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("servicetest: log line is not JSON: %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}
