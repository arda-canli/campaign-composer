package api

import (
	"net/http"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

type reasonView struct {
	State domain.MessageState `json:"state"`
	Code  string              `json:"code"`
	Label string              `json:"label"`
	Count int                 `json:"count"`
}

type attemptView struct {
	Attempts int `json:"attempts"`
	Count    int `json:"count"`
}

// latencyStatView is one interval's distribution in milliseconds; the
// percentiles are null when no message has the interval yet.
type latencyStatView struct {
	N   int    `json:"n"`
	P50 *int64 `json:"p50"`
	P95 *int64 `json:"p95"`
	Max *int64 `json:"max"`
}

type latencyView struct {
	QueueToAccept     latencyStatView `json:"queue_to_accept"`
	AcceptToDelivered latencyStatView `json:"accept_to_delivered"`
}

type ratePointView struct {
	T time.Time `json:"t"`
	N int       `json:"n"`
}

type rateView struct {
	BucketSeconds int `json:"bucket_seconds"`
	// PeakPerSecond is at one-second resolution whatever the buckets are, so
	// it can be set against the per-second cap.
	PeakPerSecond int             `json:"peak_per_second"`
	Series        []ratePointView `json:"series"`
}

// retriesByCauseView counts the attempts that did not settle their message
// because another one followed, by what went wrong, and the replays of lost
// acknowledgements.
type retriesByCauseView struct {
	RateLimited int `json:"rate_limited"`
	Unavailable int `json:"unavailable"`
	Timeout     int `json:"timeout"`
	Network     int `json:"network"`
	Replays     int `json:"replays"`
}

type reportsView struct {
	Applied int `json:"applied"`
	Stale   int `json:"stale"`
}

// timingView is when the channel's run started and ended, so the screen can say
// how long the drain took without guessing. A moment that has not happened is
// null.
type timingView struct {
	FirstQueued   *time.Time `json:"first_queued"`
	FirstAccepted *time.Time `json:"first_accepted"`
	LastAccepted  *time.Time `json:"last_accepted"`
	LastFinished  *time.Time `json:"last_finished"`
}

// languageRunView is one language's share of a channel's messages; a null
// language is the messages with none recorded.
type languageRunView struct {
	Language *string                     `json:"language"`
	Total    int                         `json:"total"`
	States   map[domain.MessageState]int `json:"states"`
}

type channelRunView struct {
	Total          int                         `json:"total"`
	States         map[domain.MessageState]int `json:"states"`
	Reasons        []reasonView                `json:"reasons"`
	Attempts       []attemptView               `json:"attempts"`
	Retries        int                         `json:"retries"`
	RetriesByCause retriesByCauseView          `json:"retries_by_cause"`
	Reports        reportsView                 `json:"reports"`
	Timing         timingView                  `json:"timing"`
	Latency        latencyView                 `json:"latency_ms"`
	Rate           rateView                    `json:"rate"`
	// Languages is the channel split by recipient language (D-024); it adds up
	// to Total and States.
	Languages []languageRunView `json:"languages"`
}

type channelsRunView struct {
	SMS   *channelRunView `json:"sms"`
	Email *channelRunView `json:"email"`
}

// peopleView counts customers, not messages (store.People): always present,
// zeros for a campaign with no messages.
type peopleView struct {
	Targeted  int `json:"targeted"`
	Sent      int `json:"sent"`
	Delivered int `json:"delivered"`
}

type runStatsView struct {
	GeneratedAt time.Time       `json:"generated_at"`
	Channels    channelsRunView `json:"channels"`
	People      peopleView      `json:"people"`
}

func newLatencyStatView(l store.Latency) latencyStatView {
	return latencyStatView{N: l.N, P50: l.P50, P95: l.P95, Max: l.Max}
}

// newChannelRunView maps the store's numbers to the UI's. The lists are never
// null: a consumer would otherwise have to guard every one of them.
func newChannelRunView(s store.ChannelStats) channelRunView {
	v := channelRunView{
		Total: s.Total, States: s.States, Retries: s.Retries,
		Reasons: make([]reasonView, len(s.Reasons)), Attempts: make([]attemptView, len(s.Attempts)),
		RetriesByCause: retriesByCauseView(s.RetriesByCause), Reports: reportsView(s.Reports), Timing: timingView(s.Timing),
		Latency: latencyView{QueueToAccept: newLatencyStatView(s.QueueToAccept), AcceptToDelivered: newLatencyStatView(s.AcceptToDelivered)},
		Rate:    rateView{BucketSeconds: s.Rate.BucketSeconds, PeakPerSecond: s.Rate.PeakPerSecond, Series: make([]ratePointView, len(s.Rate.Series))},
	}
	v.Languages = make([]languageRunView, len(s.Languages))
	for i, l := range s.Languages {
		v.Languages[i] = languageRunView{Language: textPtr(l.Language), Total: l.Total, States: l.States}
	}
	for i, r := range s.Reasons {
		v.Reasons[i] = reasonView{State: r.State, Code: r.Code, Label: ReasonLabel(r.Code), Count: r.Count}
	}
	for i, at := range s.Attempts {
		v.Attempts[i] = attemptView{Attempts: at.Attempts, Count: at.Count}
	}
	for i, p := range s.Rate.Series {
		v.Rate.Series[i] = ratePointView{T: p.T, N: p.N}
	}
	return v
}

// campaignStats says how a campaign's run went, from our own database: the
// states, the reasons things did not arrive, the retries, how long messages
// took and how fast they were accepted. It works at any status; a campaign that
// has sent nothing has null channels.
func (a *API) campaignStats(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	if _, err := a.store.GetCampaign(r.Context(), id); err != nil {
		a.storeFailure(w, r, "stats", "campaign", err)
		return
	}
	if a.runStats == nil {
		problem(w, r, http.StatusServiceUnavailable, CodeUnavailable, "the numbers of this campaign could not be read; try again in a moment")
		return
	}
	got, err := a.runStats.CampaignStats(r.Context(), id)
	if err != nil {
		a.storeFailure(w, r, "stats", "campaign", err)
		return
	}
	view := runStatsView{GeneratedAt: a.clock.Now(), People: peopleView(got.People)}
	if s := got.Channels[domain.ChannelSMS]; s != nil {
		v := newChannelRunView(*s)
		view.Channels.SMS = &v
	}
	if s := got.Channels[domain.ChannelEmail]; s != nil {
		v := newChannelRunView(*s)
		view.Channels.Email = &v
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}
