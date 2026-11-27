package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

type appJSON struct {
	Environment string `json:"environment"`
	LLM         struct {
		Mode  string `json:"mode"`
		Model string `json:"model"`
	} `json:"llm"`
	User struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
	} `json:"user"`
	Version string `json:"version"`
	Pacing  struct {
		SMSPerSec         int     `json:"sms_per_sec"`
		EmailPerSec       int     `json:"email_per_sec"`
		Headroom          float64 `json:"headroom"`
		TargetSMSPerSec   float64 `json:"target_sms_per_sec"`
		TargetEmailPerSec float64 `json:"target_email_per_sec"`
	} `json:"pacing"`
	Customers *int `json:"customers"`
}

func withApp(a api.AppInfo) func(*fixtureOptions) { return func(o *fixtureOptions) { o.app = a } }

// The UI draws the DEMO/UAT badge, the "Mock LLM" banner and the avatar from
// this one answer.
func TestApp_ReportsTheEnvironmentTheLLMTheUserAndTheVersion(t *testing.T) {
	f := newFixture(t, withApp(api.AppInfo{Environment: "uat", LLMMode: "anthropic", LLMModel: "claude-opus-5-5", Version: "v1.2.3"}))

	rec := f.do(http.MethodGet, "/v1/app", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if diff := cmp.Diff(sorted("environment", "llm", "user", "version", "pacing", "customers"), keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	got := decode[appJSON](t, rec)
	if got.Environment != "uat" || got.LLM.Mode != "anthropic" || got.LLM.Model != "claude-opus-5-5" || got.Version != "v1.2.3" {
		t.Errorf("app = %+v, want what the options say", got)
	}
	// The user is the one signed in, not something the options carry.
	if got.User.Username != demoUser || got.User.DisplayName != demoName {
		t.Errorf("user = %+v, want the signed-in %q (%q)", got.User, demoUser, demoName)
	}
}

// The approve screen estimates how long a send takes from the rates the worker
// is paced at. The target is what the pacer aims at: the cap minus its headroom.
func TestApp_ReportsTheSendPacingAndTheRateTheWorkerAimsAt(t *testing.T) {
	f := newFixture(t, withApp(api.AppInfo{Pacing: api.Pacing{SMSPerSec: 100, EmailPerSec: 25, Headroom: 0.10}}))

	rec := f.do(http.MethodGet, "/v1/app", nil)

	var raw struct {
		Pacing map[string]json.RawMessage `json:"pacing"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	keys := make([]string, 0, len(raw.Pacing))
	for k := range raw.Pacing {
		keys = append(keys, k)
	}
	if diff := cmp.Diff(sorted("sms_per_sec", "email_per_sec", "headroom", "target_sms_per_sec", "target_email_per_sec"), sorted(keys...)); diff != "" {
		t.Errorf("keys of pacing (-want +got):\n%s", diff)
	}
	got := decode[appJSON](t, rec).Pacing
	if got.SMSPerSec != 100 || got.EmailPerSec != 25 || got.Headroom != 0.10 {
		t.Errorf("pacing = %+v, want 100 and 25 a second at headroom 0.1", got)
	}
	if got.TargetSMSPerSec != 90 || got.TargetEmailPerSec != 22.5 {
		t.Errorf("targets = %v and %v, want 90 and 22.5 (rate x (1 - headroom))", got.TargetSMSPerSec, got.TargetEmailPerSec)
	}
}

func TestApp_PacingTargetsAreRoundedSoFloatingPointNoiseNeverShows(t *testing.T) {
	// 0.35 * (1 - 0.35) style products are not exact in binary.
	f := newFixture(t, withApp(api.AppInfo{Pacing: api.Pacing{SMSPerSec: 7, EmailPerSec: 3, Headroom: 0.35}}))

	got := decode[appJSON](t, f.do(http.MethodGet, "/v1/app", nil)).Pacing

	if got.TargetSMSPerSec != 4.55 || got.TargetEmailPerSec != 1.95 {
		t.Errorf("targets = %v and %v, want 4.55 and 1.95", got.TargetSMSPerSec, got.TargetEmailPerSec)
	}
}

// T14 row 4: the compose screen's constellation needs the population before
// any rule is saved, and the funnel exists only after one.
func TestApp_ReportsTheCustomerCountFromTheCatalogCache(t *testing.T) {
	f := newFixture(t, withCustomers(5000))

	rec := f.do(http.MethodGet, "/v1/app", nil)

	got := decode[appJSON](t, rec)
	if got.Customers == nil || *got.Customers != 5000 {
		t.Errorf("customers = %v, want 5000: %s", got.Customers, rec.Body)
	}
}

// Before the catalog cache has read the CRM there is no figure: null, never a
// zero that would draw an empty constellation, and never an error.
func TestApp_CustomersIsNullUntilTheCatalogIsLoadedOrWhenThereIsNoSource(t *testing.T) {
	notLoaded := func(o *fixtureOptions) {
		o.customers = func(context.Context) (int, error) { return 0, errors.New("the crm's catalog has not been read yet") }
	}
	for name, mod := range map[string]func(*fixtureOptions){
		"before the first load":  notLoaded,
		"without a count source": func(*fixtureOptions) {},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, mod)

			rec := f.do(http.MethodGet, "/v1/app", nil)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), `"customers":null`) {
				t.Errorf("body = %s, want customers null", rec.Body)
			}
		})
	}
}

// A loaded catalog with no customers is a real zero, not a missing figure.
func TestApp_AnEmptyCrmIsAZeroNotNull(t *testing.T) {
	f := newFixture(t, withCustomers(0))

	got := decode[appJSON](t, f.do(http.MethodGet, "/v1/app", nil))

	if got.Customers == nil || *got.Customers != 0 {
		t.Errorf("customers = %v, want 0", got.Customers)
	}
}

func TestApp_ADeploymentThatSaysNothingIsTheDemo(t *testing.T) {
	f := newFixture(t)

	got := decode[appJSON](t, f.do(http.MethodGet, "/v1/app", nil))

	if got.Environment != "demo" || got.LLM.Mode != "demo" || got.Version != "dev" {
		t.Errorf("app = %+v, want the demo environment, the demo LLM and version dev", got)
	}
}

func TestApp_NeedsASessionAndIsNeverCached(t *testing.T) {
	f := newFixture(t)

	wantProblem(t, f.anonymous(http.MethodGet, "/v1/app", nil), http.StatusUnauthorized, "unauthenticated")
	if got := f.do(http.MethodGet, "/v1/app", nil).Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestNew_RejectsAnImpossiblePacing(t *testing.T) {
	for name, p := range map[string]api.Pacing{
		"a negative sms rate":      {SMSPerSec: -1},
		"a negative email rate":    {EmailPerSec: -1},
		"a negative headroom":      {Headroom: -0.1},
		"half the rate given away": {Headroom: 0.5},
	} {
		t.Run(name, func(t *testing.T) {
			o := validOptions(t)
			o.App.Pacing = p

			_, err := api.New(o)

			if err == nil || !strings.Contains(err.Error(), "Pacing") {
				t.Errorf("err = %v, want one that names Pacing", err)
			}
		})
	}
}

func TestNew_RejectsAnUnknownEnvironmentOrLLMMode(t *testing.T) {
	for name, info := range map[string]api.AppInfo{
		"environment": {Environment: "production"},
		"llm mode":    {LLMMode: "gpt"},
	} {
		t.Run(name, func(t *testing.T) {
			o := validOptions(t)
			o.App = info

			_, err := api.New(o)

			if err == nil || !strings.Contains(err.Error(), "App") {
				t.Errorf("err = %v, want one that names App", err)
			}
		})
	}
}

func TestNew_RefusesBadStatsSettings(t *testing.T) {
	tests := map[string]func(*api.Options){
		"a negative timeout": func(o *api.Options) { o.StatsTimeout = -1 },
		"a nil source":       func(o *api.Options) { o.Stats = map[domain.Channel]api.StatsSource{domain.ChannelSMS: nil} },
		"an unknown channel": func(o *api.Options) { o.Stats = map[domain.Channel]api.StatsSource{"fax": &fakeStats{}} },
	}
	for name, mod := range tests {
		t.Run(name, func(t *testing.T) {
			o := validOptions(t)
			mod(&o)

			_, err := api.New(o)

			if err == nil || !strings.Contains(err.Error(), "Stats") {
				t.Errorf("err = %v, want one that names Stats", err)
			}
		})
	}
}
