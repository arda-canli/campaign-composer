package service_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
)

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func ok(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) })
}

func TestServe_RunsEveryServerAndStopsOnCancel(t *testing.T) {
	inst := servicetest.Start(t, []string{"a", "b"}, func(ctx context.Context, on service.ListenFunc) error {
		return service.Serve(ctx, quietLog(), on,
			service.Server{Name: "a", Addr: "127.0.0.1:0", Handler: ok("from a")},
			service.Server{Name: "b", Addr: "127.0.0.1:0", Handler: ok("from b")},
		)
	})

	for name, want := range map[string]string{"a": "from a", "b": "from b"} {
		status, body := servicetest.Get(t, inst.URL(name)+"/")
		if status != http.StatusOK || body != want {
			t.Errorf("server %s: %d %q, want 200 %q", name, status, body, want)
		}
	}
	if err := inst.Stop(); err != nil {
		t.Fatalf("clean shutdown should return nil, got %v", err)
	}
}

func TestServe_ListenFailureNamesTheServer(t *testing.T) {
	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = taken.Close() })

	err = service.Serve(t.Context(), quietLog(), nil,
		service.Server{Name: "first", Addr: "127.0.0.1:0", Handler: ok("x")},
		service.Server{Name: "second", Addr: taken.Addr().String(), Handler: ok("y")},
	)

	if err == nil || !strings.Contains(err.Error(), "second") {
		t.Fatalf("err = %v, want it to name the server that could not listen", err)
	}
}

func TestServe_NoServersIsAnError(t *testing.T) {
	if err := service.Serve(t.Context(), quietLog(), nil); err == nil {
		t.Fatal("serving nothing is a wiring bug and must not block forever")
	}
}
