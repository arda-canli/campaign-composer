package live_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/live"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
)

// withPacer makes the hub read the pacing from the test database's own
// throttle rows, as the api process does.
func withPacer(o *live.Options) { o.Pacer = pacer.NewStateReader(o.Pool) }

// newPacedEnv is a hub whose snapshots read the pacer state from the database.
func newPacedEnv(t *testing.T) *env {
	t.Helper()
	return newEnv(t, withPacer)
}

// pause sets a channel's pause relative to the database's clock, the clock the
// pacer state is read against.
func (e *env) pause(ch domain.Channel, offset string) time.Time {
	e.t.Helper()
	var until time.Time
	err := e.Pool.QueryRow(e.t.Context(),
		`UPDATE channel_throttle SET paused_until = clock_timestamp() + $2::interval WHERE channel = $1 RETURNING paused_until`,
		string(ch), offset).Scan(&until)
	if err != nil {
		e.t.Fatalf("pause %s: %v", ch, err)
	}
	return until.UTC()
}

// failingPacer is a pacer state that cannot be read.
type failingPacer struct{}

func (failingPacer) States(context.Context) ([]pacer.State, error) {
	return nil, errors.New("the throttle table is unreachable")
}

// T14 row 3: the dashboard's conveyor needs to know that a channel is jammed
// by a 429's pause, which the counts cannot say.
func TestSnapshot_ASendingCampaignReportsEachEnabledChannelsPause(t *testing.T) {
	leakCheck(t)
	e := newPacedEnv(t)
	c := e.campaignWithCopyIn(1, domain.StatusSending, sms, email)
	until := e.pause(sms, "1 hour")
	e.start()
	e.listening()

	ch, _ := e.subscribe(c.ID)
	got := recv(t, ch)

	want := map[domain.Channel]live.ChannelPacing{
		sms:   {Paused: true, PausedUntil: &until},
		email: {Paused: false, PausedUntil: nil},
	}
	if diff := cmp.Diff(want, got.Pacing); diff != "" {
		t.Errorf("pacing (-want +got):\n%s", diff)
	}
}

func TestSnapshot_APauseThatEndedIsNotAPause(t *testing.T) {
	leakCheck(t)
	e := newPacedEnv(t)
	c := e.campaignWithCopyIn(1, domain.StatusSending, sms, email)
	e.pause(sms, "-1 hour")
	e.start()
	e.listening()

	ch, _ := e.subscribe(c.ID)
	got := recv(t, ch)

	want := map[domain.Channel]live.ChannelPacing{sms: {}, email: {}}
	if diff := cmp.Diff(want, got.Pacing); diff != "" {
		t.Errorf("pacing (-want +got):\n%s", diff)
	}
}

// Only the channels the campaign sends on are reported.
func TestSnapshot_PacingHasOnlyTheEnabledChannels(t *testing.T) {
	leakCheck(t)
	e := newPacedEnv(t)
	c := e.campaignWithCopyIn(1, domain.StatusSending, email)
	e.pause(sms, "1 hour") // another campaign's jam is not this one's
	e.start()
	e.listening()

	ch, _ := e.subscribe(c.ID)
	got := recv(t, ch)

	if diff := cmp.Diff(map[domain.Channel]live.ChannelPacing{email: {}}, got.Pacing); diff != "" {
		t.Errorf("pacing (-want +got):\n%s", diff)
	}
}

// Approving is a time of sending too, so its snapshot has the pacing; every
// other status has nothing to throttle and carries null.
func TestSnapshot_PacingIsReadOnlyWhileApprovingOrSending(t *testing.T) {
	leakCheck(t)
	e := newPacedEnv(t)
	e.pause(sms, "1 hour")
	e.start()
	e.listening()
	for i, tc := range []struct {
		status domain.CampaignStatus
		has    bool
	}{
		{domain.StatusDraft, false},
		{domain.StatusScheduled, false},
		{domain.StatusApproving, true},
		{domain.StatusSending, true},
		{domain.StatusCompleted, false},
		{domain.StatusFailed, false},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			c := e.campaignWithCopyIn(uint(i+1), tc.status, sms)

			ch, _ := e.subscribe(c.ID)
			got := recv(t, ch)

			if tc.has != (got.Pacing != nil) {
				t.Errorf("pacing of a %s campaign = %v, want present: %v", tc.status, got.Pacing, tc.has)
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.has && !strings.Contains(string(raw), `"pacing":null`) {
				t.Errorf("snapshot JSON = %s, want pacing null", raw)
			}
		})
	}
}

// The counts are the point of a snapshot; a throttle that cannot be read costs
// the pacing and nothing else.
func TestSnapshot_APacerThatCannotBeReadLeavesPacingNullAndTheCountsIntact(t *testing.T) {
	leakCheck(t)
	e := newEnv(t, func(o *live.Options) { o.Pacer = failingPacer{} })
	c := e.campaignWithCopyIn(1, domain.StatusSending, sms)
	e.start()
	e.listening()

	ch, _ := e.subscribe(c.ID)
	got := recv(t, ch)

	if got.Pacing != nil {
		t.Errorf("pacing = %v, want null for a failed read", got.Pacing)
	}
	if got.Status != domain.StatusSending || count(got, sms, domain.StateQueued) != 1 || got.Totals["queued"] != 1 {
		t.Errorf("snapshot = %+v, want the sending campaign with its one queued message", got)
	}
	if n := e.metric("live_pacing_read_errors_total", nil); n != 1 {
		t.Errorf("live_pacing_read_errors_total = %v, want 1", n)
	}
}

func TestSnapshot_WithoutAPacerPacingIsNull(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWithCopyIn(1, domain.StatusSending, sms)
	e.start()
	e.listening()

	ch, _ := e.subscribe(c.ID)

	if got := recv(t, ch); got.Pacing != nil {
		t.Errorf("pacing = %v, want null when the hub has no pacer", got.Pacing)
	}
}

// The pacing is read on the same tick as the counts, so a jam that starts
// shows on the next push of the campaign, and a pause that ends shows too.
func TestSnapshot_APauseThatStartsIsInTheNextTicksSnapshot(t *testing.T) {
	leakCheck(t)
	e := newPacedEnv(t)
	c := e.campaignWithCopyIn(1, domain.StatusSending, sms)
	e.start()
	e.listening()
	ch, _ := e.subscribe(c.ID)
	if first := recv(t, ch); first.Pacing[sms].Paused {
		t.Fatalf("the first snapshot already says paused: %+v", first.Pacing)
	}
	readsBefore := e.Reads.reads(t)

	until := e.pause(sms, "1 hour")
	e.notify(c.ID)
	e.waitMetric("live_notifications_total", map[string]string{"watched": "true"}, 1)
	e.Tick.settle(t)

	got := recv(t, ch)
	if want := (live.ChannelPacing{Paused: true, PausedUntil: &until}); !cmp.Equal(want, got.Pacing[sms]) {
		t.Errorf("pacing[sms] = %+v, want %+v", got.Pacing[sms], want)
	}
	// One snapshot, one read of the campaign: the pacing rides along.
	if n := e.Reads.reads(t) - readsBefore; n != 1 {
		t.Errorf("snapshots read = %d, want 1", n)
	}
}
