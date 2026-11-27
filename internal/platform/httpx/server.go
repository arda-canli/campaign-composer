package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// ServerConfig holds the listen address and the timeouts of an HTTP server.
type ServerConfig struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	// ShutdownTimeout bounds how long Serve waits for in-flight requests
	// after its context is cancelled.
	ShutdownTimeout time.Duration
}

// DefaultServerConfig returns conservative timeouts for a JSON API. They are
// what stops slow or stalled clients from holding connections open forever.
// Streaming handlers (SSE) outlive WriteTimeout and must extend their own
// deadline with http.ResponseController.SetWriteDeadline.
func DefaultServerConfig(addr string) ServerConfig {
	return ServerConfig{
		Addr:              addr,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ShutdownTimeout:   20 * time.Second,
	}
}

// Serve serves h on ln until ctx is done, then shuts down gracefully: the
// listener closes at once and in-flight requests get up to
// cfg.ShutdownTimeout to finish. It returns nil after a clean shutdown, and an
// error if the server fails or the shutdown timeout expires.
func Serve(ctx context.Context, ln net.Listener, cfg ServerConfig, h http.Handler, log *slog.Logger) error {
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           h,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		// Request contexts keep ctx's values but not its cancellation: if
		// they were cancelled with ctx, shutdown would abort the very
		// requests it is supposed to drain.
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	log.InfoContext(ctx, "http server listening", slog.String("addr", ln.Addr().String()))

	select {
	case err := <-serveErr:
		// Serve only returns on its own when something went wrong.
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	log.Info("http server shutting down", slog.Duration("timeout", cfg.ShutdownTimeout))
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Requests outlived the grace period: cut them off rather than leak.
		_ = srv.Close()
		return fmt.Errorf("http server shutdown: %w", err)
	}
	// After Shutdown, Serve returns http.ErrServerClosed; anything else
	// would be a real failure worth reporting.
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}
