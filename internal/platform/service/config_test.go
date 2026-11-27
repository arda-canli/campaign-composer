package service_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadCommon_Defaults(t *testing.T) {
	l := config.New(env(map[string]string{"DATABASE_URL": "postgres://u:p@db:5432/x"}))

	c, cerr := service.LoadCommon(l, ":8090")

	if err := service.ConfigError(l.Err(), cerr); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.HTTPAddr != ":8090" {
		t.Errorf("HTTPAddr = %q, want the default", c.HTTPAddr)
	}
	if c.LogLevel != slog.LevelInfo || c.LogFormat != "json" {
		t.Errorf("log settings = %v/%q, want info/json", c.LogLevel, c.LogFormat)
	}
	if c.DatabaseURL.Value() != "postgres://u:p@db:5432/x" {
		t.Error("DatabaseURL not loaded")
	}
}

func TestLoadCommon_Overrides(t *testing.T) {
	l := config.New(env(map[string]string{
		"DATABASE_URL": "postgres://u:p@db:5432/x",
		"HTTP_ADDR":    "127.0.0.1:9000",
		"LOG_LEVEL":    "DEBUG",
		"LOG_FORMAT":   "text",
	}))

	c, cerr := service.LoadCommon(l, ":8090")

	if err := service.ConfigError(l.Err(), cerr); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.HTTPAddr != "127.0.0.1:9000" || c.LogLevel != slog.LevelDebug || c.LogFormat != "text" {
		t.Errorf("got %+v", c)
	}
}

func TestLoadCommon_DBMaxConns(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgres://u:p@db:5432/x"}
	with := func(v string) map[string]string {
		m := map[string]string{"DB_MAX_CONNS": v}
		for k, val := range base {
			m[k] = val
		}
		return m
	}
	tests := []struct {
		name    string
		env     map[string]string
		want    int
		wantErr bool
	}{
		{"default", base, 10, false},
		{"lowest allowed", with("2"), 2, false},
		{"highest allowed", with("500"), 500, false},
		{"the send workers' size", with("150"), 150, false},
		{"one is too few for River and the app together", with("1"), 0, true},
		{"zero", with("0"), 0, true},
		{"negative", with("-5"), 0, true},
		{"over the cap", with("501"), 0, true},
		{"not a number", with("lots"), 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := config.New(env(tc.env))

			c, cerr := service.LoadCommon(l, ":8090")

			err := service.ConfigError(l.Err(), cerr)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "DB_MAX_CONNS") {
					t.Fatalf("want an error naming DB_MAX_CONNS, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.DBMaxConns != tc.want {
				t.Errorf("DBMaxConns = %d, want %d", c.DBMaxConns, tc.want)
			}
		})
	}
}

func TestLoadCommon_DBMinConns(t *testing.T) {
	db := map[string]string{"DATABASE_URL": "postgres://u:p@db:5432/x"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range db {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	tests := []struct {
		name    string
		env     map[string]string
		want    int
		wantErr bool
	}{
		{"default: the postgres package's", db, 0, false},
		{"the send workers' warm pool", with("DB_MAX_CONNS", "160", "DB_MIN_CONNS", "64"), 64, false},
		{"equal to the maximum", with("DB_MAX_CONNS", "20", "DB_MIN_CONNS", "20"), 20, false},
		{"within the default maximum", with("DB_MIN_CONNS", "10"), 10, false},
		{"above the maximum", with("DB_MAX_CONNS", "20", "DB_MIN_CONNS", "21"), 0, true},
		{"above the default maximum", with("DB_MIN_CONNS", "11"), 0, true},
		{"negative", with("DB_MIN_CONNS", "-1"), 0, true},
		{"not a number", with("DB_MIN_CONNS", "warm"), 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := config.New(env(tc.env))

			c, cerr := service.LoadCommon(l, ":8090")

			err := service.ConfigError(l.Err(), cerr)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "DB_MIN_CONNS") {
					t.Fatalf("want an error naming DB_MIN_CONNS, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.DBMinConns != tc.want {
				t.Errorf("DBMinConns = %d, want %d", c.DBMinConns, tc.want)
			}
		})
	}
}

func TestLoadCommon_ReportsEveryProblem(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"nothing set", map[string]string{}, []string{"DATABASE_URL"}},
		{
			"everything bad",
			map[string]string{"DATABASE_URL": "postgres://u:hunter2@h:badport/db", "HTTP_ADDR": "no-port", "LOG_LEVEL": "loud", "LOG_FORMAT": "xml", "DB_MAX_CONNS": "0", "DB_MIN_CONNS": "-1"},
			[]string{"DATABASE_URL", "HTTP_ADDR", "LOG_LEVEL", "LOG_FORMAT", "DB_MAX_CONNS", "DB_MIN_CONNS"},
		},
		{"port out of range", map[string]string{"DATABASE_URL": "postgres://h/db", "HTTP_ADDR": ":99999"}, []string{"HTTP_ADDR"}},
		{"non numeric port", map[string]string{"DATABASE_URL": "postgres://h/db", "HTTP_ADDR": "host:http"}, []string{"HTTP_ADDR"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := config.New(env(tc.env))
			_, cerr := service.LoadCommon(l, ":8090")

			err := service.ConfigError(l.Err(), cerr)

			if err == nil {
				t.Fatal("expected an error")
			}
			for _, name := range tc.want {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error should name %s:\n%v", name, err)
				}
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("password leaked into the error:\n%v", err)
			}
		})
	}
}

func TestConfigError(t *testing.T) {
	if err := service.ConfigError(nil, nil); err != nil {
		t.Errorf("no problems should give nil, got %v", err)
	}
	e := service.ConfigError(nil, errString("A is bad"), errString("B is bad"))
	if e == nil || !strings.Contains(e.Error(), "A is bad") || !strings.Contains(e.Error(), "B is bad") {
		t.Fatalf("error should list both problems, got %v", e)
	}
	if !strings.Contains(e.Error(), "invalid configuration") {
		t.Errorf("error should say what failed, got %v", e)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
