package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// Server is one HTTP server of a process.
type Server struct {
	// Name identifies the server in logs, errors and ListenFunc calls.
	Name    string
	Addr    string
	Handler http.Handler
}

// ListenFunc is told the address each server actually bound. Tests use it to
// learn the port of a server started on ":0".
type ListenFunc func(name string, addr net.Addr)

// Serve runs all servers until ctx is done, then shuts them down gracefully
// together. It binds every listener before serving any, so a port clash fails
// the process at startup rather than half-way. If one server stops on its
// own, the rest are stopped too: a process that lost one of its servers is
// better restarted by the orchestrator than left half alive.
//
// It returns nil after a clean shutdown.
func Serve(ctx context.Context, log *slog.Logger, onListen ListenFunc, servers ...Server) error {
	if len(servers) == 0 {
		return errors.New("service: no servers to run")
	}

	lc := &net.ListenConfig{}
	listeners := make([]net.Listener, 0, len(servers))
	closeAll := func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}
	for _, s := range servers {
		ln, err := lc.Listen(ctx, "tcp", s.Addr)
		if err != nil {
			closeAll()
			return fmt.Errorf("service: %s server cannot listen on %q: %w", s.Name, s.Addr, err)
		}
		listeners = append(listeners, ln)
	}
	if onListen != nil {
		for i, s := range servers {
			onListen(s.Name, listeners[i].Addr())
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for i, s := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg := httpx.DefaultServerConfig(s.Addr)
			err := httpx.Serve(runCtx, listeners[i], cfg, s.Handler, log.With(slog.String("server", s.Name)))
			// Whatever the reason, this server is done; take the others
			// down with it.
			cancel()
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s server: %w", s.Name, err))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}
