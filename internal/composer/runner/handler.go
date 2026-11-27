package runner

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

const (
	// maxBodyBytes caps the request body: a text of 1000 characters is under
	// 4 KB even in four-byte characters.
	maxBodyBytes = 16 << 10
	// maxTextRunes is the engine's limit for a brief, message or answer.
	maxTextRunes = 1000
	// retryAfter is what a client is told to wait, in seconds, when the
	// runner is full or shutting down.
	retryAfter = 5
	// streamBuffer is how many events may wait for a slow client before the
	// run itself waits.
	streamBuffer = 64
)

// refusal is an answer before the stream starts: a problem document.
type refusal struct {
	status int
	code   string
	detail string
	reason string // the metric label
	errors []httpx.FieldError
}

// request is the body: exactly one of the three.
type request struct {
	Brief   *string `json:"brief"`
	Message *string `json:"message"`
	Answer  *string `json:"answer"`
}

// input says what the request starts, or why it is invalid.
func (q request) input() (kind composer.InputKind, name, text string, bad *refusal) {
	var present []string
	for _, f := range []struct {
		name string
		kind composer.InputKind
		v    *string
	}{
		{"brief", composer.KindBrief, q.Brief}, {"message", composer.KindMessage, q.Message}, {"answer", composer.KindAnswer, q.Answer},
	} {
		if f.v != nil {
			present = append(present, f.name)
			kind, name, text = f.kind, f.name, strings.TrimSpace(*f.v)
		}
	}
	invalid := func(field, code, msg string) *refusal {
		return &refusal{status: http.StatusBadRequest, code: "invalid_request", detail: msg, reason: reasonInvalid,
			errors: []httpx.FieldError{{Field: field, Code: code, Message: msg}}}
	}
	switch n := utf8.RuneCountInString(text); {
	case len(present) != 1:
		return 0, "", "", invalid("", "one_of", "send exactly one of brief, message or answer")
	case n == 0:
		return 0, "", "", invalid(name, "required", name+" must not be empty")
	case n > maxTextRunes:
		return 0, "", "", invalid(name, "too_long", name+" must be at most 1000 characters")
	}
	return kind, name, text, nil
}

func (r *Runner) serve(w http.ResponseWriter, req *http.Request) {
	ctx := req.Context()
	user, ok := auth.UserFrom(ctx)
	if !ok {
		// The route is mounted behind auth.Require. This is the belt to its
		// braces: a compose is a paid model call.
		r.refuse(w, req, &refusal{status: http.StatusUnauthorized, code: "unauthenticated", detail: "sign in first", reason: reasonUnauthenticated})
		return
	}
	raw := req.PathValue("id")
	id, err := uuid.Parse(raw)
	// Parse also takes braced, URN and unhyphenated forms; our ids are always
	// the canonical 36 characters.
	if err != nil || len(raw) != 36 {
		r.refuse(w, req, notFound())
		return
	}

	var body request
	req.Body = http.MaxBytesReader(w, req.Body, maxBodyBytes)
	if err := httpx.DecodeJSON(req, &body); err != nil {
		r.metrics.rejected.WithLabelValues(reasonInvalid).Inc()
		httpx.WriteDecodeError(w, req, err)
		return
	}
	kind, name, text, bad := body.input()
	if bad != nil {
		r.refuse(w, req, bad)
		return
	}

	if reason := r.admit(); reason != "" {
		r.refuse(w, req, &refusal{
			status: http.StatusServiceUnavailable, code: reason, reason: reason,
			detail: map[string]string{
				reasonBusy:         "too many compose runs are in progress on this server; try again shortly",
				reasonShuttingDown: "the server is shutting down; try again shortly",
			}[reason],
		})
		return
	}
	started := false
	defer func() {
		if !started {
			r.release()
		}
	}()

	j, ref := r.prepare(ctx, id, user, kind, name, text)
	if ref != nil {
		r.refuse(w, req, ref)
		return
	}
	out := make(chan composer.Event, streamBuffer)
	gone := make(chan struct{})
	giveUp := sync.OnceFunc(func() { close(gone) })
	started = true
	// The run lives on a context of its own: the request's values (the
	// request id for the logs) but not its cancellation.
	go r.execute(context.WithoutCancel(ctx), j, out, gone)
	r.stream(w, req, j.runID, out, giveUp)
}

func notFound() *refusal {
	return &refusal{status: http.StatusNotFound, code: "not_found", detail: "no such campaign", reason: reasonNotFound}
}

// refuse answers with a problem document and counts the refusal.
func (r *Runner) refuse(w http.ResponseWriter, req *http.Request, ref *refusal) {
	r.metrics.rejected.WithLabelValues(ref.reason).Inc()
	if ref.status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	}
	httpx.WriteProblem(w, req, httpx.Problem{Status: ref.status, Code: ref.code, Detail: ref.detail, Errors: ref.errors})
}

// leaseRefusal maps a refused lease to its answer.
func leaseRefusal(err error) *refusal {
	var le *store.LeaseError
	if !errors.As(err, &le) {
		return nil
	}
	detail := map[string]string{
		store.LeaseComposing: "Claude is already working on this campaign; wait for it to finish",
		store.LeaseNotDraft:  "only a draft can be composed",
		store.LeaseRunLimit:  "this campaign has reached its limit of 30 compose runs; start a new campaign",
	}[le.Reason]
	return &refusal{status: http.StatusConflict, code: le.Reason, detail: detail, reason: le.Reason}
}

func internalError() *refusal {
	return &refusal{status: http.StatusInternalServerError, code: "internal", detail: "the request could not be processed; try again", reason: reasonInternal}
}

// logFailure logs a failure of the runner itself: which campaign and run, and
// what kind of error. Never its text, which can quote a row.
func (r *Runner) logFailure(ctx context.Context, msg string, campaign, run uuid.UUID, err error) {
	r.o.Log.ErrorContext(ctx, msg,
		slog.String("campaign_id", campaign.String()), slog.String("run_id", run.String()), slog.String("error_kind", errKind(err)))
}

// raw JSON of an event's data, for the stream.
func encodeData(v any) ([]byte, error) { return json.Marshal(v) }
