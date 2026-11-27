package store_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

// lockNotAvailable is Postgres' error for a statement that gave up waiting for
// a lock (SQLSTATE 55P03), whether NOWAIT or lock_timeout ended the wait.
const lockNotAvailable = "55P03"

// impatientStore is a store on its own pool whose sessions give up on a lock
// after 400 ms. A statement that has to wait for a held lock then fails with
// 55P03 instead of hanging, so "does not wait" and "does wait" are both read
// from an error, and the test needs no sleep.
func impatientStore(t *testing.T, e env) *store.Store {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(e.url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "400" // milliseconds
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return store.New(pool, clock.NewFake(epoch))
}

func isLockTimeout(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == lockNotAvailable
}

// Every send attempt is recorded in the statement that settles it, and that
// insert takes a key-share lock on its campaign row through the foreign key.
// The materialise pages and approval hold the row through
// GetCampaignForUpdate for a whole transaction; if that lock conflicted with a
// key share, send bookkeeping would queue behind a page commit. Neither path
// changes the campaign's key, so the lock must not.
func TestGetCampaignForUpdate_DoesNotMakeAnAttemptInsertWait(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelSMS)
	sender := impatientStore(t, e)
	pid := "sms_1"

	var changed bool
	var transitionErr error
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if _, err := e.store.GetCampaignForUpdate(t.Context(), tx, c.ID); err != nil {
			return err
		}
		// A worker's settle, in another session, while the page's transaction
		// still holds the row.
		changed, transitionErr = sender.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker,
			domain.MessagePatch{ProviderMessageID: &pid, Attempt: accepted(1)})
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}
	if isLockTimeout(transitionErr) {
		t.Fatalf("the attempt insert waited for the campaign lock and gave up: %v", transitionErr)
	}
	if transitionErr != nil || !changed {
		t.Fatalf("TransitionMessage = (%v, %v), want the message accepted", changed, transitionErr)
	}
	if rows := e.attemptRows(t, m.ID); len(rows) != 1 {
		t.Errorf("attempt rows = %d, want the one the settle recorded", len(rows))
	}
}

// The materialise decision "is every channel done?" is made from the cursor
// read under this lock: two pages finishing together must take turns. Weakening
// the lock so that attempts can pass must not let a second locker through too.
func TestGetCampaignForUpdate_TwoLockersTakeTurns(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	second := impatientStore(t, e)

	var secondErr error
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if _, err := e.store.GetCampaignForUpdate(t.Context(), tx, c.ID); err != nil {
			return err
		}
		secondErr = second.InTx(t.Context(), func(tx2 pgx.Tx) error {
			_, err := second.GetCampaignForUpdate(t.Context(), tx2, c.ID)
			return err
		})
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}
	if !isLockTimeout(secondErr) {
		t.Fatalf("the second locker got %v, want it to wait and give up (55P03): the two lockers are not serialised", secondErr)
	}

	// Once the first transaction has ended the second one gets the row.
	err = second.InTx(t.Context(), func(tx pgx.Tx) error {
		_, err := second.GetCampaignForUpdate(t.Context(), tx, c.ID)
		return err
	})
	if err != nil {
		t.Errorf("after the first locker ended: %v", err)
	}
}

// The same lock also holds back a competing writer of the campaign's status,
// which is what approval relies on: a draft edit or a second approval cannot
// slip in between its re-check and its transition.
func TestGetCampaignForUpdate_HoldsBackAStatusChange(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	other := impatientStore(t, e)

	var transitionErr error
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if _, err := e.store.GetCampaignForUpdate(t.Context(), tx, c.ID); err != nil {
			return err
		}
		transitionErr = other.InTx(t.Context(), func(tx2 pgx.Tx) error {
			return other.TransitionCampaign(t.Context(), tx2, c.ID, domain.StatusApproving, domain.StatusFailed,
				domain.CampaignPatch{FailureReason: new("raced")})
		})
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}
	if !isLockTimeout(transitionErr) {
		t.Fatalf("the competing transition got %v, want it to wait and give up (55P03)", transitionErr)
	}
}
