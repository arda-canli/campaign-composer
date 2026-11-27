package provider

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// maxBodyBytes bounds a request body. The largest legal message is an email
// of roughly 100000 text runes (up to 400 KB in UTF-8) plus 500000 bytes of
// HTML, so 1 MiB is enough with room for JSON escaping and tags.
const maxBodyBytes = 1 << 20

// APIOptions configures NewAPI.
type APIOptions struct {
	Service *Service
	// Tokens are the accepted bearer tokens: the current one and, during a
	// rotation, the next one. When none is non-empty every request is
	// refused (fail closed).
	Tokens  []config.Secret
	Metrics *Metrics
	Log     *slog.Logger
}

// API is the HTTP face of a Service.
type API struct {
	svc     *Service
	tokens  []config.Secret
	metrics *Metrics
	log     *slog.Logger
}

// NewAPI returns the HTTP API for o.Service.
func NewAPI(o APIOptions) (*API, error) {
	if o.Service == nil {
		return nil, errors.New("provider: a service is required")
	}
	if o.Metrics == nil {
		return nil, errors.New("provider: metrics are required")
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &API{svc: o.Service, tokens: o.Tokens, metrics: o.Metrics, log: log}, nil
}

// Routes registers the API on mux. It is meant for service.HandlerOptions.Routes,
// so the routes sit behind the standard chain (request id, recovery, access
// log, HTTP metrics). Authentication is applied here, per route, so the
// health and metrics endpoints stay open for probes and scrapers.
func (a *API) Routes(mux *http.ServeMux) {
	protect := func(h http.HandlerFunc) http.Handler {
		return httpx.Chain(h,
			a.metrics.Middleware(), // outside auth: rejected calls are requests too
			httpx.BearerAuth(a.tokens...),
			httpx.BodyLimit(maxBodyBytes),
		)
	}
	mux.Handle("POST /v1/messages", protect(a.send))
	mux.Handle("GET /v1/messages/{id}", protect(a.get))
	// The counters only mean something where the mock produces them; a prod
	// service has no such endpoint.
	if a.svc.MockEnabled() {
		mux.Handle("GET /v1/stats", protect(a.stats))
	}
}

func (a *API) send(w http.ResponseWriter, r *http.Request) {
	// Check the key before reading the body: a request without a usable key
	// is refused without buffering up to 1 MiB for nothing. Service.Send
	// checks again; it is the authority and may have other callers.
	key := idempotencyKey(r)
	if err := ValidateKey(key); err != nil {
		a.svc.noteRejection(err)
		a.writeError(r.Context(), w, r, err)
		return
	}

	var req contract.SendRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteDecodeError(w, r, err)
		return
	}

	res, err := a.svc.Send(r.Context(), key, req)
	if err != nil {
		a.writeError(r.Context(), w, r, err)
		return
	}
	if res.Replayed {
		a.metrics.replay()
		w.Header().Set(contract.HeaderReplayed, "true")
	}
	httpx.WriteJSON(w, http.StatusAccepted, res.Response)
}

// stats serves the mock's counters. The optional campaign_id narrows the
// message-derived numbers to one campaign.
func (a *API) stats(w http.ResponseWriter, r *http.Request) {
	campaign := r.URL.Query().Get("campaign_id")
	if err := validateCampaignFilter(campaign); err != nil {
		a.writeError(r.Context(), w, r, err)
		return
	}
	st, err := a.svc.Stats(r.Context(), campaign)
	if err != nil {
		a.writeError(r.Context(), w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	msg, err := a.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		a.writeError(r.Context(), w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, msg)
}

// idempotencyKey returns the header value. Several headers are ambiguous, so
// they are joined with a comma, which no valid key contains: the result fails
// validation as idempotency_key_invalid instead of silently picking one.
func idempotencyKey(r *http.Request) string {
	return strings.Join(r.Header.Values(contract.HeaderIdempotencyKey), ",")
}

// writeError answers err as a problem document. Rejections and "not found"
// are the caller's doing; anything else is a failure on our side (storage)
// and becomes a retryable 503, with the cause logged but not sent.
func (a *API) writeError(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
	var (
		rej     *RejectError
		limited *RateLimitedError
		fault   *FaultError
	)
	switch {
	case errors.As(err, &rej):
		httpx.WriteProblem(w, r, httpx.Problem{Status: rej.Status(), Detail: rej.Detail, Code: rej.Code, Errors: rej.Fields})
	case errors.As(err, &limited):
		w.Header().Set(contract.HeaderRetryAfter, strconv.Itoa(limited.RetryAfterSeconds()))
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusTooManyRequests, Detail: limited.Detail, Code: contract.CodeRateLimited})
	case errors.As(err, &fault):
		// The same answer as a storage failure, on purpose: a caller must not
		// be able to tell "nothing happened" from "accepted, acknowledgement
		// lost", because a real outage does not say either.
		httpx.WriteProblem(w, r, httpx.Problem{
			Status: http.StatusServiceUnavailable,
			Detail: "the service could not process the request; retry later",
			Code:   contract.CodeUnavailable,
		})
	case errors.Is(err, ErrNotFound):
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusNotFound, Detail: "message not found", Code: contract.CodeNotFound})
	default:
		a.log.ErrorContext(ctx, "request failed", slog.Any("error", err))
		httpx.WriteProblem(w, r, httpx.Problem{
			Status: http.StatusServiceUnavailable,
			Detail: "the service could not process the request; retry later",
			Code:   contract.CodeUnavailable,
		})
	}
}
