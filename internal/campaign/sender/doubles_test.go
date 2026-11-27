package sender_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// errSender fails every call with err, exactly as given.
type errSender struct{ err error }

func (s *errSender) Send(context.Context, string, contract.SendRequest) (providerclient.Result, error) {
	return providerclient.Result{}, s.err
}

// hookStore runs before before every TransitionMessage, to model another
// actor (a delivery callback) acting at an exact moment.
type hookStore struct {
	*store.Store
	before func(ctx context.Context, id uuid.UUID, to domain.MessageState)
}

func (h *hookStore) TransitionMessage(ctx context.Context, id uuid.UUID, to domain.MessageState, by domain.Actor, p domain.MessagePatch) (bool, error) {
	if h.before != nil {
		h.before(ctx, id, to)
	}
	return h.Store.TransitionMessage(ctx, id, to, by, p)
}

// countingStore counts campaign reads.
type countingStore struct {
	*store.Store
	reads atomic.Int64
}

func (c *countingStore) GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error) {
	c.reads.Add(1)
	return c.Store.GetCampaign(ctx, id)
}

func (c *countingStore) campaignReads() int64 { return c.reads.Load() }

// failingStore fails every message read.
type failingStore struct {
	*store.Store
	err error
}

func (s *failingStore) GetMessage(context.Context, uuid.UUID) (domain.Message, error) {
	return domain.Message{}, s.err
}

// assertRetryable checks that err is a plain error River will retry with
// backoff: neither a cancel nor a snooze.
func assertRetryable(t *testing.T, err error) {
	t.Helper()
	var cancelled *river.JobCancelError
	var snoozed *river.JobSnoozeError
	if errors.As(err, &cancelled) || errors.As(err, &snoozed) {
		t.Errorf("err = %v is a cancel or a snooze; want an error River retries", err)
	}
}

// flipCtx is a context that reports itself cancelled (Err) at a moment the
// test picks, without closing Done. It models the instant in which a call has
// already returned its own error while the context has just been cancelled:
// the caller sees the call's error first and the cancellation second.
type flipCtx struct {
	context.Context
	cancelled atomic.Bool
}

func (c *flipCtx) Err() error {
	if c.cancelled.Load() {
		return context.Canceled
	}
	return c.Context.Err()
}
