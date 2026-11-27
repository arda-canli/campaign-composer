package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

type providerStatsView struct {
	SMS       *contract.Stats `json:"sms"`
	Email     *contract.Stats `json:"email"`
	CheckedAt time.Time       `json:"checked_at"`
}

// statsResult is what one service's goroutine reports.
type statsResult struct {
	channel domain.Channel
	stats   contract.Stats
	ok      bool
}

// providerStats reports, for one campaign, what each messaging service itself
// counted: the report screen shows "duplicates: 0, measured at the provider"
// from it (S2). The two services are asked at the same time under one
// deadline, and a service that fails or is too slow is null, never an error:
// the report is a measurement, and a missing one is a fact about the service,
// not a reason to fail the page. The cause is logged and never returned, since
// it can name hosts.
func (a *API) providerStats(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	// An unknown campaign is a 404, not two services asked about nothing.
	if _, err := a.store.GetCampaign(r.Context(), id); err != nil {
		a.storeFailure(w, r, "provider-stats", "campaign", err)
		return
	}

	checked := a.clock.Now()
	ctx, cancel := context.WithTimeout(r.Context(), a.statsTimeout)
	defer cancel()

	// Buffered so a service that answers after the deadline ends its goroutine
	// instead of blocking on a channel nobody reads.
	results := make(chan statsResult, len(a.stats))
	for ch, src := range a.stats {
		go func() {
			st, err := src.Stats(ctx, id.String())
			if err != nil {
				a.log.WarnContext(ctx, "provider stats failed", slog.String("channel", string(ch)),
					slog.String("campaign_id", id.String()), slog.Any("error", err))
			}
			results <- statsResult{channel: ch, stats: st, ok: err == nil}
		}()
	}

	view := providerStatsView{CheckedAt: checked}
	record := func(res statsResult) {
		if !res.ok {
			return
		}
		st := res.stats
		if res.channel == domain.ChannelSMS {
			view.SMS = &st
		} else {
			view.Email = &st
		}
	}
	pending := len(a.stats)
collect:
	for pending > 0 {
		select {
		case res := <-results:
			record(res)
			pending--
		case <-ctx.Done():
			// Take what finished at the very moment the deadline passed, then
			// give up on the rest: a service still running is null.
			for pending > 0 {
				select {
				case res := <-results:
					record(res)
					pending--
				default:
					break collect
				}
			}
		}
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}
