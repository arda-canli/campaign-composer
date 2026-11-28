package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

func scheduleOf(sendAt time.Time) store.Schedule {
	return store.Schedule{
		ApprovedBy: "marketer@example.com", ApprovedAt: epoch, Audience: *sampleAudience(),
		SendAt: sendAt, ScheduleID: uuid.New(),
	}
}

// scheduled creates campaign n and schedules it for sendAt.
func (e env) scheduled(t *testing.T, n int, sendAt time.Time) (domain.Campaign, store.Schedule) {
	t.Helper()
	c := e.createDraft(t, n)
	sc := scheduleOf(sendAt)
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.ScheduleCampaign(t.Context(), tx, c.ID, c.Version, sc)
	})
	if err != nil {
		t.Fatalf("ScheduleCampaign: %v", err)
	}
	got, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got, sc
}

func TestScheduleCampaign_MovesTheDraftAndClearsTheComposeLease(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	// A run that lapsed without finishing leaves its id behind; if it stayed,
	// that run could still write the draft after an unschedule.
	e.acquire(t, c.ID)
	listener := campaigntest.Listen(t, e.pool)
	sendAt := epoch.Add(2 * time.Hour)
	sc := scheduleOf(sendAt)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.ScheduleCampaign(t.Context(), tx, c.ID, c.Version, sc)
	})

	if err != nil {
		t.Fatalf("ScheduleCampaign: %v", err)
	}
	got, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusScheduled || got.Version != c.Version+1 {
		t.Errorf("status %s version %d, want scheduled version %d", got.Status, got.Version, c.Version+1)
	}
	if got.SendAt == nil || !got.SendAt.Equal(sendAt) || got.ScheduleID == nil || *got.ScheduleID != sc.ScheduleID {
		t.Errorf("send_at %v schedule_id %v, want %v %v", got.SendAt, got.ScheduleID, sendAt, sc.ScheduleID)
	}
	if got.ApprovedBy != sc.ApprovedBy || got.ApprovedAt == nil || !got.ApprovedAt.Equal(sc.ApprovedAt) {
		t.Errorf("approved by %q at %v, want %q at %v", got.ApprovedBy, got.ApprovedAt, sc.ApprovedBy, sc.ApprovedAt)
	}
	if diff := cmp.Diff(sampleAudience(), got.Audience); diff != "" {
		t.Errorf("audience (-want +got):\n%s", diff)
	}
	if l := e.lease(t, c.ID); l.RunID != nil || l.Until != nil {
		t.Errorf("lease = %+v, want the run id and deadline cleared", l)
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

func TestScheduleCampaign_RefusesAStaleVersionAndAScheduledCampaign(t *testing.T) {
	e := newEnv(t)
	c, _ := e.scheduled(t, 1, epoch.Add(time.Hour))
	draft := e.createDraft(t, 2)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.ScheduleCampaign(t.Context(), tx, draft.ID, draft.Version+1, scheduleOf(epoch.Add(time.Hour)))
	})
	if !errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrScheduled) {
		t.Errorf("a stale version: err = %v, want a plain ErrConflict", err)
	}
	err = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.ScheduleCampaign(t.Context(), tx, c.ID, c.Version, scheduleOf(epoch.Add(time.Hour)))
	})
	if !errors.Is(err, store.ErrScheduled) || !errors.Is(err, store.ErrConflict) {
		t.Errorf("a scheduled campaign: err = %v, want ErrScheduled (an ErrConflict)", err)
	}
	err = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.ScheduleCampaign(t.Context(), tx, seqID(99), 1, scheduleOf(epoch.Add(time.Hour)))
	})
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown campaign: err = %v, want ErrNotFound", err)
	}
}

func TestScheduleCampaign_ClearsAFailureReasonFromAnEarlierSchedule(t *testing.T) {
	e := newEnv(t)
	c, sc := e.scheduled(t, 1, epoch.Add(time.Hour))
	if err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.RevertSchedule(t.Context(), tx, c.ID, sc.ScheduleID, "schedule_audience_empty")
	}); err != nil {
		t.Fatal(err)
	}
	reverted, _ := e.store.GetCampaign(t.Context(), c.ID)
	if reverted.FailureReason != "schedule_audience_empty" {
		t.Fatalf("failure reason = %q after the revert", reverted.FailureReason)
	}

	if err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.ScheduleCampaign(t.Context(), tx, c.ID, reverted.Version, scheduleOf(epoch.Add(time.Hour)))
	}); err != nil {
		t.Fatal(err)
	}

	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.FailureReason != "" {
		t.Errorf("failure reason = %q, want it cleared by the new schedule", got.FailureReason)
	}
}

func TestUnschedule_TurnsItBackIntoAnUnapprovedDraft(t *testing.T) {
	e := newEnv(t)
	c, _ := e.scheduled(t, 1, epoch.Add(time.Hour))
	listener := campaigntest.Listen(t, e.pool)

	got, err := e.store.Unschedule(t.Context(), c.ID, c.Version)

	if err != nil {
		t.Fatalf("Unschedule: %v", err)
	}
	if got.Status != domain.StatusDraft || got.Version != c.Version+1 {
		t.Errorf("status %s version %d, want draft version %d", got.Status, got.Version, c.Version+1)
	}
	if got.SendAt != nil || got.ScheduleID != nil || got.ApprovedBy != "" || got.ApprovedAt != nil {
		t.Errorf("send_at %v, schedule_id %v, approved by %q at %v: want all cleared", got.SendAt, got.ScheduleID, got.ApprovedBy, got.ApprovedAt)
	}
	stored, _ := e.store.GetCampaign(t.Context(), c.ID)
	if diff := cmp.Diff(stored, got); diff != "" {
		t.Errorf("returned vs stored (-stored +returned):\n%s", diff)
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

func TestUnschedule_RefusesWhatIsNotScheduledAtThatVersion(t *testing.T) {
	e := newEnv(t)
	c, _ := e.scheduled(t, 1, epoch.Add(time.Hour))
	draft := e.createDraft(t, 2)
	approving := e.approving(t, 3)

	for name, tc := range map[string]struct {
		id      uuid.UUID
		version int
		want    error
	}{
		"a stale version":  {c.ID, c.Version - 1, store.ErrConflict},
		"a draft":          {draft.ID, draft.Version, store.ErrConflict},
		"an approving one": {approving.ID, approving.Version, store.ErrConflict},
		"an unknown one":   {seqID(99), 1, store.ErrNotFound},
	} {
		if _, err := e.store.Unschedule(t.Context(), tc.id, tc.version); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
	if got, _ := e.store.GetCampaign(t.Context(), c.ID); got.Status != domain.StatusScheduled {
		t.Errorf("the scheduled campaign is %s after refused unschedules, want it untouched", got.Status)
	}
}

func TestRevertSchedule_NeedsTheSameScheduleAndRecordsTheReason(t *testing.T) {
	e := newEnv(t)
	c, sc := e.scheduled(t, 1, epoch.Add(time.Hour))

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.RevertSchedule(t.Context(), tx, c.ID, uuid.New(), "schedule_audience_empty")
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Errorf("another schedule's id: err = %v, want ErrConflict", err)
	}

	err = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.RevertSchedule(t.Context(), tx, c.ID, sc.ScheduleID, "schedule_audience_empty")
	})
	if err != nil {
		t.Fatalf("RevertSchedule: %v", err)
	}
	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.Status != domain.StatusDraft || got.FailureReason != "schedule_audience_empty" || got.SendAt != nil || got.ScheduleID != nil || got.ApprovedBy != "" {
		t.Errorf("campaign = %s reason %q send_at %v schedule %v approver %q; want a draft with the reason and no schedule",
			got.Status, got.FailureReason, got.SendAt, got.ScheduleID, got.ApprovedBy)
	}
	if got.Version != c.Version+1 {
		t.Errorf("version = %d, want %d", got.Version, c.Version+1)
	}
}

// A scheduled campaign is not a stale draft: every refusal says so, so the
// marketer is told to unschedule first and not to reload.
func TestScheduledCampaign_RefusesEditsAndComposeWithADistinctReason(t *testing.T) {
	e := newEnv(t)
	c, _ := e.scheduled(t, 1, epoch.Add(time.Hour))

	_, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "x"})
	if !errors.Is(err, store.ErrScheduled) || !errors.Is(err, store.ErrConflict) {
		t.Errorf("UpdateDraft: err = %v, want ErrScheduled (an ErrConflict)", err)
	}
	err = e.store.AcquireComposeLease(t.Context(), c.ID, uuid.New(), epoch.Add(time.Minute))
	wantLeaseError(t, err, store.LeaseScheduled)
}

func TestScheduledCampaign_SendAtIsInTheViewAndTheList(t *testing.T) {
	e := newEnv(t)
	sendAt := epoch.Add(36 * time.Hour)
	c, sc := e.scheduled(t, 1, sendAt)
	e.createDraft(t, 2)

	list, err := e.store.ListCampaigns(t.Context(), 10, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(list) != 2 || list[1].ID != c.ID {
		t.Fatalf("list = %+v", list)
	}
	if got := list[1].SendAt; got == nil || !got.Equal(sendAt) || got.Location() != time.UTC {
		t.Errorf("scheduled summary SendAt = %v, want %v in UTC", got, sendAt)
	}
	if list[0].SendAt != nil {
		t.Errorf("a draft's SendAt = %v, want nil", list[0].SendAt)
	}
	if c.SendAt == nil || c.SendAt.Location() != time.UTC || *c.ScheduleID != sc.ScheduleID {
		t.Errorf("GetCampaign send_at %v schedule %v", c.SendAt, c.ScheduleID)
	}
}

// Acceptance 11: a compose run whose lease lapsed can still try to finish
// after the campaign was scheduled and unscheduled again. Scheduling cleared
// its id, so it finds nothing to write to.
func TestFinishComposeRun_AZombieCannotChangeADraftThatWasScheduledAndUnscheduled(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	e.clock.Advance(time.Hour) // the run's lease lapses

	sc := scheduleOf(epoch.Add(3 * time.Hour))
	if err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.ScheduleCampaign(t.Context(), tx, c.ID, c.Version, sc)
	}); err != nil {
		t.Fatal(err)
	}
	scheduled, _ := e.store.GetCampaign(t.Context(), c.ID)
	back, err := e.store.Unschedule(t.Context(), c.ID, scheduled.Version)
	if err != nil {
		t.Fatal(err)
	}

	_, err = e.store.FinishComposeRun(t.Context(), finish(c, run))

	wantLeaseError(t, err, store.LeaseLost)
	after, _ := e.store.GetCampaign(t.Context(), c.ID)
	if diff := cmp.Diff(back, after); diff != "" {
		t.Errorf("the draft changed after the zombie finished (-before +after):\n%s", diff)
	}
}

// The estimate at scheduling is kept beside the audience a promotion recounts.
func TestScheduledAudience_LivesAndDiesWithTheSchedule(t *testing.T) {
	e := newEnv(t)
	est := sampleAudience()

	// Send-now approval (no schedule) leaves it null.
	now := e.createDraft(t, 1)
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		by := "m@example.com"
		return e.store.TransitionCampaign(t.Context(), tx, now.ID, domain.StatusDraft, domain.StatusApproving,
			domain.CampaignPatch{ApprovedBy: &by, ApprovedAt: &epoch, Audience: est})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := e.store.GetCampaign(t.Context(), now.ID); got.ScheduledAudience != nil {
		t.Errorf("send-now: scheduled_audience = %+v, want nil", got.ScheduledAudience)
	}

	// Scheduling sets it, and audience too.
	sched, _ := e.scheduled(t, 2, epoch.Add(time.Hour))
	if diff := cmp.Diff(est, sched.ScheduledAudience); diff != "" {
		t.Errorf("scheduled_audience after schedule (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(est, sched.Audience); diff != "" {
		t.Errorf("audience after schedule (-want +got):\n%s", diff)
	}

	// Promotion recounts audience and keeps the estimate.
	fresh := &domain.Audience{Total: 7, SMS: 5, Email: 6, Both: ptr(4), MaxFirstNameLen: domain.ChannelInts{SMS: 3, Email: 3}}
	err = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, sched.ID, domain.StatusScheduled, domain.StatusApproving, domain.CampaignPatch{Audience: fresh})
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := e.store.GetCampaign(t.Context(), sched.ID)
	if diff := cmp.Diff(fresh, got.Audience); diff != "" {
		t.Errorf("audience after promotion (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(est, got.ScheduledAudience); diff != "" {
		t.Errorf("scheduled_audience after promotion (-want +got):\n%s", diff)
	}

	// Unschedule clears it.
	un, _ := e.scheduled(t, 3, epoch.Add(time.Hour))
	back, err := e.store.Unschedule(t.Context(), un.ID, un.Version)
	if err != nil {
		t.Fatal(err)
	}
	if back.ScheduledAudience != nil {
		t.Errorf("after unschedule: %+v, want nil", back.ScheduledAudience)
	}

	// Revert clears it.
	rv, sc := e.scheduled(t, 4, epoch.Add(time.Hour))
	err = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.RevertSchedule(t.Context(), tx, rv.ID, sc.ScheduleID, "schedule_audience_empty")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := e.store.GetCampaign(t.Context(), rv.ID); got.ScheduledAudience != nil {
		t.Errorf("after revert: %+v, want nil", got.ScheduledAudience)
	}
}
