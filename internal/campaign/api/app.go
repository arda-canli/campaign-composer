package api

import (
	"context"
	"math"
	"net/http"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// The values of AppInfo.Environment and AppInfo.LLMMode.
const (
	EnvDemo = "demo"
	EnvUAT  = "uat"

	LLMDemo      = "demo"
	LLMAnthropic = "anthropic"

	devVersion = "dev"
)

// AppInfo is what GET /v1/app reports about this deployment.
type AppInfo struct {
	// Environment is EnvDemo or EnvUAT; empty means EnvDemo.
	Environment string
	// LLMMode is LLMDemo (the scripted mock) or LLMAnthropic; empty means
	// LLMDemo.
	LLMMode string
	// LLMModel is the model's id, shown next to the mode.
	LLMModel string
	// Version is the build's version; empty means "dev".
	Version string
	// Pacing is how fast the worker sends, which the approve screen turns into
	// an estimate of how long a send takes.
	Pacing Pacing
}

// Pacing is the worker's send pacing: each channel's cap in messages a second
// and the share of it left unused (the pacer's headroom), so that late sends
// cannot push a second over the cap.
type Pacing struct {
	SMSPerSec, EmailPerSec int
	Headroom               float64
}

// withDefaults fills what a deployment that says nothing means: the demo.
func (i AppInfo) withDefaults() AppInfo {
	if i.Environment == "" {
		i.Environment = EnvDemo
	}
	if i.LLMMode == "" {
		i.LLMMode = LLMDemo
	}
	if i.Version == "" {
		i.Version = devVersion
	}
	return i
}

type appView struct {
	Environment string     `json:"environment"`
	LLM         llmView    `json:"llm"`
	User        userView   `json:"user"`
	Version     string     `json:"version"`
	Pacing      pacingView `json:"pacing"`
	// Customers is the size of the CRM as the catalog cache last read it, so
	// the compose screen can draw the population before any rule is saved. Null
	// until the first reading.
	Customers *int `json:"customers"`
}

// pacingView is the send pacing with the rate the pacer actually aims at, so
// the screen does not have to know how headroom works.
type pacingView struct {
	SMSPerSec         int     `json:"sms_per_sec"`
	EmailPerSec       int     `json:"email_per_sec"`
	Headroom          float64 `json:"headroom"`
	TargetSMSPerSec   float64 `json:"target_sms_per_sec"`
	TargetEmailPerSec float64 `json:"target_email_per_sec"`
}

func newPacingView(p Pacing) pacingView {
	return pacingView{
		SMSPerSec: p.SMSPerSec, EmailPerSec: p.EmailPerSec, Headroom: p.Headroom,
		TargetSMSPerSec: target(p.SMSPerSec, p.Headroom), TargetEmailPerSec: target(p.EmailPerSec, p.Headroom),
	}
}

// target is rate x (1 - headroom), rounded to three places: the product of two
// binary fractions is not exact, and 4.550000000000001 on a screen is noise.
func target(rate int, headroom float64) float64 {
	return math.Round(float64(rate)*(1-headroom)*1000) / 1000
}

type llmView struct {
	Mode  string `json:"mode"`
	Model string `json:"model"`
}

type userView struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

// appInfo answers what the UI needs once, on load: the DEMO/UAT badge, the
// "Mock LLM" banner and the avatar. It carries nothing a signed-out visitor
// should not see, but it names the signed-in user, so it sits behind the
// session like every other route.
func (a *API) appInfo(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		// require guarantees a user; refusing here keeps the answer from ever
		// being built without one if the wiring is wrong.
		problem(w, r, http.StatusUnauthorized, CodeUnauthorized, "sign in to continue")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, appView{
		Environment: a.app.Environment,
		LLM:         llmView{Mode: a.app.LLMMode, Model: a.app.LLMModel},
		User:        userView{Username: user.Username, DisplayName: user.DisplayName},
		Version:     a.app.Version,
		Pacing:      newPacingView(a.app.Pacing),
		Customers:   a.customerCount(r.Context()),
	})
}

// customerCount is the CRM's size from the same source as the funnel's first
// step, or nil when there is none yet. An error is not this route's failure: the
// page works without the figure, and the cache that answers fails only before
// its first reading.
func (a *API) customerCount(ctx context.Context) *int {
	if a.customers == nil {
		return nil
	}
	n, err := a.customers(ctx)
	if err != nil {
		return nil
	}
	return &n
}
