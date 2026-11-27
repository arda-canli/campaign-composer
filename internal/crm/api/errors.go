package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/segmentsql"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// fail answers a store error as a problem document. What the caller can fix
// (an argument, an unknown customer) says so; everything on our side is a
// retryable 503 whose cause is logged but never sent, because a database
// error can carry addresses and schema details.
func (a *API) fail(w http.ResponseWriter, r *http.Request, op string, err error) {
	ctx := r.Context()
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusNotFound, Detail: "customer not found", Code: contract.CodeNotFound})
	case errors.Is(err, store.ErrInvalidArgument):
		httpx.WriteProblem(w, r, httpx.Problem{
			Status: http.StatusUnprocessableEntity, Detail: invalidArgumentDetail(err), Code: contract.CodeInvalidRequest,
		})
	case errors.Is(err, segmentsql.ErrInvalidRule):
		// The rule passed validation, so the validator and the compiler
		// disagree: a bug here, not something the caller can fix.
		a.log.ErrorContext(ctx, "validated rule refused by the compiler", slog.String("op", op), slog.Any("error", err))
		httpx.WriteProblem(w, r, httpx.Problem{
			Status: http.StatusInternalServerError, Detail: "the audience rule could not be compiled", Code: contract.CodeInternal,
		})
	default:
		a.logUnavailable(ctx, op, err)
		httpx.WriteProblem(w, r, httpx.Problem{
			Status: http.StatusServiceUnavailable,
			Detail: "the CRM could not answer the query; retry later",
			Code:   contract.CodeUnavailable,
		})
	}
}

func (a *API) logUnavailable(ctx context.Context, op string, err error) {
	level := slog.LevelError
	switch {
	case errors.Is(err, store.ErrTimeout):
		level = slog.LevelWarn
	case errors.Is(err, context.Canceled):
		level = slog.LevelDebug // the caller went away; nothing is wrong
	}
	a.log.LogAttrs(ctx, level, "query failed", slog.String("op", op), slog.Any("error", err))
}

// invalidArgumentDetail is the store's own explanation of what was wrong with
// an argument, without its package prefixes, which mean nothing to a caller.
func invalidArgumentDetail(err error) string {
	if _, detail, ok := strings.Cut(err.Error(), store.ErrInvalidArgument.Error()+": "); ok {
		return detail
	}
	return "an argument is outside its allowed range"
}
