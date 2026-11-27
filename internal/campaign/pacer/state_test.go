package pacer_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
)

// setThrottle writes one channel's row, with offsets from the database's own
// clock: the state is read against that clock, so the scenario is set up
// against it too. An empty offset leaves the column as it was.
func setThrottle(t *testing.T, pool *pgxpool.Pool, ch domain.Channel, pausedUntil, nextSlot string) {
	t.Helper()
	if pausedUntil != "" {
		if _, err := pool.Exec(t.Context(), `UPDATE channel_throttle SET paused_until = clock_timestamp() + $2::interval WHERE channel = $1`, string(ch), pausedUntil); err != nil {
			t.Fatal(err)
		}
	}
	if nextSlot != "" {
		if _, err := pool.Exec(t.Context(), `UPDATE channel_throttle SET next_slot = clock_timestamp() + $2::interval WHERE channel = $1`, string(ch), nextSlot); err != nil {
			t.Fatal(err)
		}
	}
}

func storedPause(t *testing.T, pool *pgxpool.Pool, ch domain.Channel) time.Time {
	t.Helper()
	var at time.Time
	if err := pool.QueryRow(t.Context(), `SELECT paused_until FROM channel_throttle WHERE channel = $1`, string(ch)).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at.UTC()
}

// Row 6: a fresh system has nothing held back, and both channels are listed.
func TestStates_AFreshSystemIsNotPausedAndHasNothingReserved(t *testing.T) {
	pool := campaigntest.NewEnv(t).Pool

	got, err := pacer.NewStateReader(pool).States(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []pacer.State{{Channel: domain.ChannelSMS}, {Channel: domain.ChannelEmail}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("States (-want +got):\n%s", diff)
	}
}

// A pause is on while its end is ahead of the database's clock, and then it
// reports when it ends; one that ended in the past is not a pause at all.
func TestStates_APauseIsOnOnlyWhileItsEndIsInTheFuture(t *testing.T) {
	pool := campaigntest.NewEnv(t).Pool
	setThrottle(t, pool, domain.ChannelSMS, "1 hour", "")
	setThrottle(t, pool, domain.ChannelEmail, "-1 hour", "")

	got, err := pacer.NewStateReader(pool).States(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	sms := storedPause(t, pool, domain.ChannelSMS)
	want := []pacer.State{
		{Channel: domain.ChannelSMS, Paused: true, PausedUntil: &sms},
		{Channel: domain.ChannelEmail}, // the pause is over: not paused, and no end to report
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("States (-want +got):\n%s", diff)
	}
}

// Slots are booked ahead of the clock; how far ahead is how much work is
// already spoken for. A booking in the past is no booking.
func TestStates_ReservedAheadIsHowFarTheBookedSlotsReachPastNow(t *testing.T) {
	pool := campaigntest.NewEnv(t).Pool
	setThrottle(t, pool, domain.ChannelSMS, "", "5 seconds")
	setThrottle(t, pool, domain.ChannelEmail, "", "-5 seconds")

	got, err := pacer.NewStateReader(pool).States(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 {
		t.Fatalf("%d states, want 2", len(got))
	}
	// Read a moment after it was set, so a little under 5 s remains.
	if ahead := got[0].ReservedAhead; ahead < 4*time.Second || ahead > 5*time.Second {
		t.Errorf("sms ReservedAhead = %s, want just under 5s", ahead)
	}
	if got[1].ReservedAhead != 0 {
		t.Errorf("email ReservedAhead = %s, want 0 for a booking in the past", got[1].ReservedAhead)
	}
}

// Pausing through the pacer's own statement is what the sender does on a 429;
// the state shows it.
func TestStates_ShowsAPauseTheSendersSetsOnA429(t *testing.T) {
	e := newEnv(t)
	if err := e.p.Pause(t.Context(), domain.ChannelEmail, 30*time.Second); err != nil {
		t.Fatal(err)
	}

	got, err := pacer.NewStateReader(e.pool).States(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 || got[0].Paused || !got[1].Paused || got[1].PausedUntil == nil {
		t.Errorf("states = %+v, want email paused and sms not", got)
	}
}

func TestStates_AFailedReadIsAnError(t *testing.T) {
	pool := campaigntest.NewEnv(t).Pool
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := pacer.NewStateReader(pool).States(ctx); err == nil {
		t.Error("a cancelled context gave no error")
	}
}
