// Package callbacks receives the delivery-status callbacks of the SMS and
// email services (D-007) and applies each one to the campaign database exactly
// once.
//
// A callback is authenticated by an HMAC over its body (package signing),
// checked before the body is decoded, then validated and handed to the store,
// which makes the message move forward only and tells the live dashboard. The
// handler answers 2xx for every event that cannot be helped by sending it
// again (applied, duplicate, stale, ignored) and 503 only when the store
// failed, because the provider service retries on anything that is not 2xx.
package callbacks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

const (
	// RoutePattern is the route Routes registers; {channel} is sms or email.
	RoutePattern = "POST /internal/delivery-events/{channel}"

	// MaxBodyBytes caps a callback body. A real one is a few hundred bytes;
	// the cap only keeps an unauthenticated caller from making the handler
	// buffer more before the signature can be checked.
	MaxBodyBytes = 64 << 10

	// SignatureTolerance is how far a signed timestamp may be from now, either
	// way, when a Verifier does not set its own.
	SignatureTolerance = 5 * time.Minute

	// maxFuture is how far ahead of the app's clock an event may claim to have
	// happened, which absorbs the clock skew between our services.
	maxFuture = 5 * time.Minute

	maxEventIDLen         = 200
	maxProviderMessageLen = 200
	maxErrorCodeLen       = 100
)

// Problem codes of the answers (httpx.Problem.Code).
const (
	codeInvalidSignature = "invalid_signature"
	codeInvalidEvent     = "invalid_event"
	codeInvalidRequest   = "invalid_request"
	codeNotFound         = "not_found"
	codeUnavailable      = "unavailable"
)

// Applier applies a validated delivery event; *store.Store implements it.
type Applier interface {
	ApplyDeliveryEvent(ctx context.Context, ev store.DeliveryEvent) (store.ApplyResult, error)
}

// Options configures New.
type Options struct {
	// Applier applies events. Required.
	Applier Applier
	// Verifiers holds one verifier per channel, each with that service's
	// secret (and, while rotating, the next one): a service's secret must not
	// authenticate the other's callbacks. Both channels are required, each
	// with at least one non-empty secret. A zero Tolerance becomes
	// SignatureTolerance and a nil Clock becomes Options.Clock.
	Verifiers map[domain.Channel]signing.Verifier
	// Clock supplies "now" for the future check on occurred_at and timing;
	// nil means the system clock.
	Clock clock.Clock
	// Log receives one record per event (never its body); nil discards.
	Log *slog.Logger
	// Registerer receives the metrics; nil leaves them unexposed.
	Registerer prometheus.Registerer
}

// Handler is the callback intake. It is safe for concurrent use.
type Handler struct {
	applier   Applier
	verifiers map[domain.Channel]signing.Verifier
	clock     clock.Clock
	log       *slog.Logger
	metrics   *metrics
}

// New validates o and returns a Handler. A configuration that could only
// answer 401 (a channel without a secret) is an error here, not at the first
// callback.
func New(o Options) (*Handler, error) {
	if o.Applier == nil {
		return nil, errors.New("callbacks: an applier is required")
	}
	clk := o.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	verifiers := make(map[domain.Channel]signing.Verifier, 2)
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		v, ok := o.Verifiers[ch]
		if !ok || !hasSecret(v) {
			return nil, fmt.Errorf("callbacks: the %s verifier needs at least one non-empty secret", ch)
		}
		if v.Tolerance <= 0 {
			v.Tolerance = SignatureTolerance
		}
		if v.Clock == nil {
			v.Clock = clk
		}
		verifiers[ch] = v
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	m, err := newMetrics(o.Registerer)
	if err != nil {
		return nil, fmt.Errorf("callbacks: %w", err)
	}
	return &Handler{applier: o.Applier, verifiers: verifiers, clock: clk, log: log, metrics: m}, nil
}

func hasSecret(v signing.Verifier) bool {
	for _, s := range v.Secrets {
		if len(s) > 0 {
			return true
		}
	}
	return false
}

// Routes registers the intake on mux.
func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc(RoutePattern, h.serve)
}

// result is the 200 answer.
type result struct {
	Result store.ApplyResult `json:"result"`
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ch := domain.Channel(r.PathValue("channel"))
	if !ch.Valid() {
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusNotFound, Code: codeNotFound, Detail: "no such channel"})
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		h.metrics.count(ch, resultInvalid)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusRequestEntityTooLarge, Code: codeInvalidRequest,
				Detail: fmt.Sprintf("request body must not exceed %d bytes", MaxBodyBytes)})
			return
		}
		httpx.WriteDecodeError(w, r, err)
		return
	}

	// Before anything reads the body: an unauthenticated caller learns nothing
	// about the parser, and the answer is the same whatever was wrong.
	if err := h.verifiers[ch].Verify(r.Header.Get(signing.Header), body); err != nil {
		reason := signatureReason(err)
		h.metrics.signatureFailed(ch, reason)
		h.log.WarnContext(ctx, "delivery callback signature refused",
			slog.String("channel", string(ch)), slog.String("reason", reason))
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusUnauthorized, Code: codeInvalidSignature,
			Detail: "the request signature could not be verified"})
		return
	}

	// DecodeJSON reads the request body, which the size limit and the signature
	// check have already consumed; hand it back the same bytes.
	r.Body = io.NopCloser(bytes.NewReader(body))
	var ev contract.CallbackEvent
	if err := httpx.DecodeJSON(r, &ev); err != nil {
		h.metrics.count(ch, resultInvalid)
		httpx.WriteDecodeError(w, r, err)
		return
	}
	event, problems := validate(ev, ch, h.clock.Now())
	if len(problems) > 0 {
		h.metrics.count(ch, resultInvalid)
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusUnprocessableEntity, Code: codeInvalidEvent,
			Detail: "the event failed validation", Errors: problems})
		return
	}

	attrs := []slog.Attr{
		slog.String("event_id", event.EventID), slog.String("message_id", event.MessageID.String()),
		slog.String("channel", string(ch)), slog.String("status", string(event.Status)),
	}
	started := h.clock.Now()
	res, err := h.applier.ApplyDeliveryEvent(ctx, event)
	h.metrics.observeApply(ch, h.clock.Now().Sub(started))
	if err != nil {
		h.metrics.count(ch, resultError)
		h.log.LogAttrs(ctx, slog.LevelError, "applying a delivery callback failed", append(attrs, slog.Any("error", err))...)
		// The provider service retries on anything that is not 2xx, which is
		// exactly what a store that is down needs. The error text stays in the
		// log: it can name hosts and statements.
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusServiceUnavailable, Code: codeUnavailable,
			Detail: "the event could not be recorded; send it again"})
		return
	}

	h.metrics.count(ch, string(res))
	level := slog.LevelDebug
	if res == store.ResultIgnored {
		// An authenticated report about a message we do not hold is not
		// something retries or the marketer can act on, but an operator
		// should hear about it.
		level = slog.LevelWarn
	}
	h.log.LogAttrs(ctx, level, "delivery callback handled", append(attrs, slog.String("result", string(res)))...)
	httpx.WriteJSON(w, http.StatusOK, result{Result: res})
}

// validate checks every field of ev, reporting all the problems at once, and
// returns the store's form of the event when there are none.
func validate(ev contract.CallbackEvent, path domain.Channel, now time.Time) (store.DeliveryEvent, []httpx.FieldError) {
	var problems []httpx.FieldError
	bad := func(field, code, message string) {
		problems = append(problems, httpx.FieldError{Field: field, Code: code, Message: message})
	}

	if n := utf8.RuneCountInString(ev.EventID); n < 1 || n > maxEventIDLen {
		bad("event_id", "invalid", fmt.Sprintf("must be 1 to %d characters", maxEventIDLen))
	}
	messageID, err := uuid.Parse(ev.MessageID)
	// Parse also takes braced, URN and unhyphenated forms; our ids are always
	// the canonical 36 characters, so anything else is not one of ours.
	if err != nil || len(ev.MessageID) != 36 {
		bad("message_id", "invalid", "must be a UUID")
	}
	if utf8.RuneCountInString(ev.ProviderMessageID) > maxProviderMessageLen {
		bad("provider_message_id", "invalid", fmt.Sprintf("must be at most %d characters", maxProviderMessageLen))
	}
	if domain.Channel(ev.Channel) != path {
		bad("channel", "mismatch", "must match the channel in the URL")
	}
	status := domain.MessageState(ev.Status)
	if ev.Status != contract.StatusDelivered && ev.Status != contract.StatusUndelivered {
		bad("status", "invalid", "must be delivered or undelivered")
	}
	switch {
	case ev.OccurredAt.IsZero():
		bad("occurred_at", "required", "must be set")
	case ev.OccurredAt.After(now.Add(maxFuture)):
		bad("occurred_at", "future", fmt.Sprintf("must not be more than %s in the future", maxFuture))
	}
	if utf8.RuneCountInString(ev.ErrorCode) > maxErrorCodeLen {
		bad("error_code", "invalid", fmt.Sprintf("must be at most %d characters", maxErrorCodeLen))
	}
	if len(problems) > 0 {
		return store.DeliveryEvent{}, problems
	}
	return store.DeliveryEvent{
		EventID: ev.EventID, ProviderMessageID: ev.ProviderMessageID, ErrorCode: ev.ErrorCode,
		MessageID: messageID, Channel: path, Status: status, OccurredAt: ev.OccurredAt.UTC(),
	}, nil
}
