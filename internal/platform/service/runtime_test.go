package service_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
)

func spec(url string, migrations fstest.MapFS) service.Spec {
	return service.Spec{
		Service:       "testsvc",
		Common:        service.Common{DatabaseURL: config.Secret(url), LogFormat: "json"},
		Migrations:    migrations,
		MigrationsDir: "sql",
		Attrs:         nil,
	}
}

var createT = fstest.MapFS{"sql/00001_t.sql": {Data: []byte("-- +goose Up\nCREATE TABLE t (id int);\n")}}

func TestStart_ConnectsMigratesAndLogsStarting(t *testing.T) {
	url, _ := pgtest.New(t)
	logs := &servicetest.Buffer{}
	s := spec(url, createT)
	s.Attrs = nil

	rt, err := service.Start(t.Context(), logs, s)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(rt.Close)

	var exists bool
	if err := rt.Pool.QueryRow(t.Context(), "SELECT to_regclass('t') IS NOT NULL").Scan(&exists); err != nil || !exists {
		t.Fatalf("table t should exist after migrating (exists=%v, err=%v)", exists, err)
	}

	var starting map[string]any
	for _, rec := range logs.Records(t) {
		if rec["service"] != "testsvc" {
			t.Errorf("record %q lacks service=testsvc: %v", rec["msg"], rec)
		}
		if rec["msg"] == "starting" {
			starting = rec
		}
	}
	if starting == nil || starting["version"] == nil {
		t.Fatalf("starting line missing or without version info:\n%s", logs)
	}
	if strings.Contains(logs.String(), url) {
		t.Errorf("the connection string reached the logs:\n%s", logs)
	}
}

func TestStart_SizesThePoolFromDBMaxConns(t *testing.T) {
	url, _ := pgtest.New(t)
	tests := []struct {
		name  string
		conns int
		want  int32
	}{
		{"the configured size", 37, 37},
		{"unset keeps the postgres package's default", 0, 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := spec(url, createT)
			s.DBMaxConns = tc.conns

			rt, err := service.Start(t.Context(), &servicetest.Buffer{}, s)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(rt.Close)

			if got := rt.Pool.Config().MaxConns; got != tc.want {
				t.Errorf("pool MaxConns = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestStart_PassesDBMinConnsToThePool(t *testing.T) {
	url, _ := pgtest.New(t)
	tests := []struct {
		name     string
		min, max int
		want     int32
	}{
		{"a warm pool", 5, 20, 5},
		{"unset keeps the postgres package's default", 0, 20, 0},
		{"a negative value is no minimum", -3, 20, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := spec(url, createT)
			s.DBMaxConns, s.DBMinConns = tc.max, tc.min

			rt, err := service.Start(t.Context(), &servicetest.Buffer{}, s)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(rt.Close)

			if got := rt.Pool.Config().MinConns; got != tc.want {
				t.Errorf("pool MinConns = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestStart_AMinimumAboveTheMaximumFailsStartup(t *testing.T) {
	url, _ := pgtest.New(t)
	s := spec(url, createT)
	s.DBMaxConns, s.DBMinConns = 5, 6

	rt, err := service.Start(t.Context(), &servicetest.Buffer{}, s)

	if err == nil {
		rt.Close()
		t.Fatal("a pool whose minimum exceeds its maximum must fail startup")
	}
}

func TestStart_MigrationFailureFailsStartup(t *testing.T) {
	url, _ := pgtest.New(t)
	bad := fstest.MapFS{"sql/00001_bad.sql": {Data: []byte("-- +goose Up\nSELECT * FROM missing;\n")}}

	rt, err := service.Start(t.Context(), &servicetest.Buffer{}, spec(url, bad))

	if err == nil {
		rt.Close()
		t.Fatal("a failing migration must fail startup")
	}
	if rt != nil {
		t.Error("no runtime should be returned alongside an error")
	}
}

func TestRuntime_ServerHasOperationalEndpointsWithDatabaseReadiness(t *testing.T) {
	url, _ := pgtest.New(t)
	rt, err := service.Start(t.Context(), &servicetest.Buffer{}, spec(url, createT))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)

	srv := rt.Server("http", "127.0.0.1:0", func(mux *http.ServeMux) {
		mux.HandleFunc("GET /extra", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	})
	if srv.Name != "http" || srv.Addr != "127.0.0.1:0" {
		t.Fatalf("server = %+v", srv)
	}

	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))
		return rec
	}
	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		if rec := get(path); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d", path, rec.Code)
		}
	}
	if body := get("/readyz").Body.String(); !strings.Contains(body, `"postgres":"ok"`) {
		t.Errorf("/readyz should include the postgres check: %s", body)
	}
	if rec := get("/extra"); rec.Code != http.StatusTeapot {
		t.Errorf("extra route = %d", rec.Code)
	}
}

func TestRuntime_SeveralServersShareOneRegistry(t *testing.T) {
	url, _ := pgtest.New(t)
	rt, err := service.Start(t.Context(), &servicetest.Buffer{}, spec(url, createT))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)

	// The app's api and worker roles both run in one process; building two
	// handlers must not panic on duplicate metric registration.
	_ = rt.Server("api", "127.0.0.1:0", nil)
	_ = rt.Server("worker", "127.0.0.1:0", nil)
}
