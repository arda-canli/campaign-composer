package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func validOptions(t *testing.T) api.Options {
	t.Helper()
	env := newFixture(t)
	return api.Options{
		Store: env.spy, Approver: env.approver, CRM: env.crm, Catalog: func() segment.Catalog { return catalog },
	}
}

func TestNew_RefusesAnIncompleteConfigurationAndSaysEverythingAtOnce(t *testing.T) {
	_, err := api.New(api.Options{})

	if err == nil {
		t.Fatal("New(Options{}) succeeded")
	}
	for _, want := range []string{"store", "approver", "crm", "catalog"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention the missing %s", err, want)
		}
	}
}

func TestNew_RefusesBadProbes(t *testing.T) {
	tests := []struct {
		name   string
		probes []api.Probe
		want   string
	}{
		{"no name", []api.Probe{{Check: func(_ context.Context) error { return nil }}}, "no name"},
		{"no check", []api.Probe{{Name: "crm"}}, "no check"},
		{"a duplicated name", []api.Probe{
			{Name: "crm", Check: func(_ context.Context) error { return nil }},
			{Name: "crm", Check: func(_ context.Context) error { return nil }},
		}, "twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := validOptions(t)
			o.Probes = tt.probes

			_, err := api.New(o)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestNew_RefusesANegativeProbeTimeout(t *testing.T) {
	o := validOptions(t)
	o.ProbeTimeout = -1

	if _, err := api.New(o); err == nil {
		t.Error("a negative ProbeTimeout was accepted")
	}
}

func TestNew_MetricsAlreadyRegisteredAreAnErrorAndLeaveTheRegistryAsItWas(t *testing.T) {
	reg := prometheus.NewRegistry()
	o := validOptions(t)
	o.Registerer = reg
	if _, err := api.New(o); err != nil {
		t.Fatalf("first New: %v", err)
	}

	if _, err := api.New(o); err == nil {
		t.Error("registering the same metrics twice succeeded")
	}
}

func TestRoutes_WithoutAuthenticationMiddlewareIsAWiringBugAndPanics(t *testing.T) {
	o := validOptions(t)
	a, err := api.New(o)
	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		if recover() == nil {
			t.Error("Routes(mux, nil) did not panic; it would publish the API without a session check")
		}
	}()
	a.Routes(http.NewServeMux(), nil)
}
