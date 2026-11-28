package approval_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
)

// Scheduled sending (D-023). The fixture's clock is fake and starts in
// campaigntest.Epoch; River and Postgres keep their own, real time. A test that
// needs River to hold a job back until a moment uses a send time on the real
// clock; every other test moves the job by hand, the way River's scheduler
// does when a job comes due.

// scheduleAt approves the draft for sendAt.
func (f *fixture) scheduleAt(t *testing.T, c domain.Campaign, sendAt time.Time) domain.Campaign {
	t.Helper()
	got, err := f.service(t).Approve(t.Context(), c.ID, marketer, c.Version, &sendAt)
	if err != nil {
		t.Fatalf("Approve with send_at: %v", err)
	}
	return got
}

// inTwoHours is a send time in range on the fixture's clock.
func (f *fixture) inTwoHours() time.Time { return f.Clock.Now().Add(2 * time.Hour) }

// fire makes every scheduled materialise job due, as River's scheduler does
// when the time comes.
func (f *fixture) fire(t *testing.T) {
	t.Helper()
	if _, err := f.Pool.Exec(t.Context(),
		`UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind = 'campaign.materialize' AND state = 'scheduled'`); err != nil {
		t.Fatal(err)
	}
}

// workWhere works the available materialise jobs that match, in id order and
// including the pages they queue, and returns how many finished and how many
// cancelled themselves. A job's error that is not a cancel fails the test.
func (f *fixture) workWhere(t *testing.T, w *approval.Worker, match func(queue.MaterializeArgs) bool) (done, cancelled int) {
	t.Helper()
	for {
		var next *jobRow
		for _, j := range f.riverJobs(t, "campaign.materialize") {
			if j.State == "available" && match(materializeArgs(t, j)) {
				next = &j
				break
			}
		}
		if next == nil {
			return done, cancelled
		}
		state := "completed"
		err := w.Work(t.Context(), job(materializeArgs(t, *next), 1))
		var cancel *rivertype.JobCancelError
		switch {
		case errors.As(err, &cancel):
			state, cancelled = "cancelled", cancelled+1
		case err != nil:
			t.Fatalf("Work(%+v): %v", materializeArgs(t, *next), err)
		default:
			done++
		}
		if _, err := f.Pool.Exec(t.Context(), `UPDATE river_job SET state = $2::river_job_state, finalized_at = now() WHERE id = $1`, next.ID, state); err != nil {
			t.Fatal(err)
		}
	}
}

func anyJob(queue.MaterializeArgs) bool { return true }

func forSchedule(id *uuid.UUID) func(queue.MaterializeArgs) bool {
	return func(a queue.MaterializeArgs) bool { return a.ScheduleID != nil && id != nil && *a.ScheduleID == *id }
}

func counter(t *testing.T, reg *prometheus.Registry, name string, labels map[string]string) float64 {
	t.Helper()
	return campaigntest.Metric(t, reg, name, labels)
}

// workerWithMetrics is a worker whose registry the test can read.
func (f *fixture) workerWithMetrics(t *testing.T, mutate ...func(*approval.WorkerOptions)) (*approval.Worker, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	return f.worker(t, append([]func(*approval.WorkerOptions){func(o *approval.WorkerOptions) { o.Registerer = reg }}, mutate...)...), reg
}

// Acceptance 1.
func TestApprove_WithASendTimeSchedulesTheCampaignAndQueuesDelayedJobs(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{})
	// A run whose lease lapsed leaves its id behind; scheduling must clear it.
	run := uuid.New()
	if err := f.Store.AcquireComposeLease(t.Context(), draft.ID, run, f.Clock.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.Clock.Advance(time.Hour)
	draft = f.campaign(t, draft.ID)
	sendAt := f.inTwoHours()
	listener := campaigntest.Listen(t, f.Pool)

	got := f.scheduleAt(t, draft, sendAt)

	if got.Status != domain.StatusScheduled || got.Version != draft.Version+1 {
		t.Errorf("status %s version %d, want scheduled version %d", got.Status, got.Version, draft.Version+1)
	}
	if got.SendAt == nil || !got.SendAt.Equal(sendAt) || got.ScheduleID == nil {
		t.Fatalf("send_at %v schedule_id %v, want %v and an id", got.SendAt, got.ScheduleID, sendAt)
	}
	if got.ApprovedBy != marketer || got.ApprovedAt == nil || got.Audience == nil || got.Audience.SMS != 80 {
		t.Errorf("approval = %q at %v audience %+v; want the approver, the time and the estimate", got.ApprovedBy, got.ApprovedAt, got.Audience)
	}
	if got.ComposeLeaseUntil != nil {
		t.Errorf("compose lease = %v, want it cleared", got.ComposeLeaseUntil)
	}
	var holder *uuid.UUID
	if err := f.Pool.QueryRow(t.Context(), `SELECT compose_run_id FROM campaigns WHERE id = $1`, draft.ID).Scan(&holder); err != nil || holder != nil {
		t.Errorf("compose_run_id = %v (err %v), want NULL", holder, err)
	}
	if diff := cmp.Diff(got, f.campaign(t, draft.ID)); diff != "" {
		t.Errorf("returned vs stored (-returned +stored):\n%s", diff)
	}

	jobs := f.riverJobs(t, "campaign.materialize")
	if len(jobs) != 2 {
		t.Fatalf("materialise jobs = %d, want one per channel", len(jobs))
	}
	for _, j := range jobs {
		a := materializeArgs(t, j)
		if j.State != "scheduled" || a.ScheduleID == nil || *a.ScheduleID != *got.ScheduleID || a.After != nil {
			t.Errorf("job %d is %s with args %+v, want scheduled, first page, carrying the campaign's schedule id", j.ID, j.State, a)
		}
	}
	var at []time.Time
	rows, err := f.Pool.Query(t.Context(), `SELECT scheduled_at FROM river_job WHERE kind = 'campaign.materialize'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var ts time.Time
		if err := rows.Scan(&ts); err != nil {
			t.Fatal(err)
		}
		at = append(at, ts)
	}
	rows.Close()
	for _, ts := range at {
		if !ts.Equal(sendAt) {
			t.Errorf("job scheduled_at = %v, want %v", ts, sendAt)
		}
	}
	if n := len(f.messages(t, draft.ID)); n != 0 || len(f.crm.exportCalls()) != 0 {
		t.Errorf("messages = %d, export calls = %d; scheduling must not materialise anything", n, len(f.crm.exportCalls()))
	}
	if diff := cmp.Diff([]string{draft.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

// Acceptance 2.
func TestApprove_ASendTimeOutOfRangeIsRefusedAndNothingIsWritten(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{})
	svc := f.service(t)
	now := f.Clock.Now()

	for name, sendAt := range map[string]time.Time{
		"in the past":                now.Add(-time.Hour),
		"now":                        now,
		"a second short of the lead": now.Add(approval.DefaultMinLead - time.Second),
		"a second past thirty days":  now.Add(approval.MaxLead + time.Second),
		"a year away":                now.Add(365 * 24 * time.Hour),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, &sendAt)

			var invalid *approval.ValidationError
			if !errors.As(err, &invalid) || invalid.Code != approval.SendAtOutOfRange {
				t.Fatalf("err = %v, want a *ValidationError with code %q", err, approval.SendAtOutOfRange)
			}
			if diff := cmp.Diff(draft, f.campaign(t, draft.ID)); diff != "" {
				t.Errorf("campaign changed (-before +after):\n%s", diff)
			}
			if jobs := f.riverJobs(t, ""); len(jobs) != 0 {
				t.Errorf("%d jobs were queued", len(jobs))
			}
		})
	}

	// The bounds are inclusive.
	for name, sendAt := range map[string]time.Time{"exactly the lead": now.Add(approval.DefaultMinLead), "exactly thirty days": now.Add(approval.MaxLead)} {
		d := f.draft(t, uint(10+len(name)), draftSpec{})
		if _, err := svc.Approve(t.Context(), d.ID, marketer, d.Version, &sendAt); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestApprove_TheMinimumLeadComesFromTheOptions(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{})
	o := f.options()
	o.MinLead = 5 * time.Minute
	svc, err := approval.NewService(o)
	if err != nil {
		t.Fatal(err)
	}
	soon := f.Clock.Now().Add(2 * time.Minute)

	_, err = svc.Approve(t.Context(), draft.ID, marketer, draft.Version, &soon)

	var invalid *approval.ValidationError
	if !errors.As(err, &invalid) || invalid.Code != approval.SendAtOutOfRange {
		t.Errorf("err = %v, want send_at_out_of_range for two minutes with a five-minute lead", err)
	}
}

func TestApprove_AScheduledCampaignCannotBeApprovedAgainAndIsNotADraft(t *testing.T) {
	f := newFixture(t)
	scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())

	_, err := f.service(t).Approve(t.Context(), scheduled.ID, marketer, scheduled.Version, nil)

	if !errors.Is(err, store.ErrScheduled) {
		t.Errorf("err = %v, want store.ErrScheduled", err)
	}
	later := f.inTwoHours()
	_, err = f.service(t).Approve(t.Context(), scheduled.ID, marketer, scheduled.Version, &later)
	if !errors.Is(err, store.ErrScheduled) {
		t.Errorf("scheduling again: err = %v, want store.ErrScheduled", err)
	}
	if jobs := f.riverJobs(t, "campaign.materialize"); len(jobs) != 2 {
		t.Errorf("jobs = %d, want the original two", len(jobs))
	}
}

func TestApprove_AFailedScheduleInsertRollsTheWholeScheduleBack(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{})
	o := f.options()
	o.Jobs = failingInserter{Inserter: f.jobs}
	svc, err := approval.NewService(o)
	if err != nil {
		t.Fatal(err)
	}
	sendAt := f.inTwoHours()

	if _, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, &sendAt); err == nil {
		t.Fatal("Approve succeeded although the job could not be queued")
	}

	if diff := cmp.Diff(draft, f.campaign(t, draft.ID)); diff != "" {
		t.Errorf("campaign changed (-before +after):\n%s", diff)
	}
}

type failingInserter struct{ approval.Inserter }

func (failingInserter) InsertTx(context.Context, pgx.Tx, river.JobArgs, *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	return nil, errors.New("queue is down")
}

// An insert River drops as a duplicate would leave a scheduled campaign with no
// job to start it. Approval treats that as a failure and rolls back.
func TestApprove_ADuplicateScheduleJobIsAFailureNotASilentSkip(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{})
	o := f.options()
	o.Jobs = skippingInserter{Inserter: f.jobs}
	svc, err := approval.NewService(o)
	if err != nil {
		t.Fatal(err)
	}
	sendAt := f.inTwoHours()

	if _, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, &sendAt); err == nil {
		t.Fatal("Approve succeeded although River skipped the job as a duplicate")
	}

	if got := f.campaign(t, draft.ID); got.Status != domain.StatusDraft {
		t.Errorf("status = %s, want the draft untouched", got.Status)
	}
}

type skippingInserter struct{ approval.Inserter }

func (s skippingInserter) InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	res, err := s.Inserter.InsertTx(ctx, tx, args, opts)
	if err != nil {
		return nil, err
	}
	res.UniqueSkippedAsDuplicate = true
	return res, nil
}

// Acceptance 3: River itself holds the job until its time. Time on the real
// clock, because River keeps no other; nothing sleeps: a send-now campaign is
// the barrier (once its jobs have run, River has had its chance at ours).
func TestScheduled_RiverDoesNotWorkTheJobsBeforeTheirTime(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 3)
	f.crm.recipients[email] = recipients(email, 1, 3)
	f.Clock.Set(time.Now())
	later := f.draft(t, 1, draftSpec{})
	now := f.draft(t, 2, draftSpec{})
	scheduled := f.scheduleAt(t, later, f.Clock.Now().Add(time.Hour))
	f.approve(t, now)

	run := f.runWorker(t, f.worker(t))
	run.untilCompleted(t, 2) // the send-now campaign's two jobs

	for _, j := range f.riverJobs(t, "campaign.materialize") {
		a := materializeArgs(t, j)
		if a.CampaignID == scheduled.ID && (j.State != "scheduled" || j.Attempt != 0) {
			t.Errorf("job %d of the scheduled campaign is %s after %d attempts, want scheduled and never run", j.ID, j.State, j.Attempt)
		}
	}
	if got := f.campaign(t, scheduled.ID); got.Status != domain.StatusScheduled {
		t.Fatalf("status = %s before the send time", got.Status)
	}

	// The time comes. River's scheduler (every 5 s) makes the jobs available.
	if _, err := f.Pool.Exec(t.Context(), `UPDATE river_job SET scheduled_at = now() - interval '1 second' WHERE state = 'scheduled'`); err != nil {
		t.Fatal(err)
	}
	run.untilCompleted(t, 4)
	if got := f.campaign(t, scheduled.ID); got.Status != domain.StatusSending {
		t.Errorf("status = %s after the send time, want sending", got.Status)
	}
}

// Acceptance 4: every page of the chain carries the schedule id. A test of one
// page cannot see a continuation that forgot it, so this one pages.
func TestScheduled_AMultiPageCampaignReachesSendingWithEveryRecipientOnce(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 7)
	f.crm.recipients[email] = recipients(email, 1, 6)
	scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	w := f.worker(t, func(o *approval.WorkerOptions) { o.PageSize = 2 })
	f.fire(t)

	done, cancelled := f.workWhere(t, w, anyJob)

	if cancelled != 0 {
		t.Errorf("%d jobs cancelled themselves, want none (a page that lost its schedule id looks stale)", cancelled)
	}
	if done < 4+3 { // pages of 2: 7 recipients need 4 jobs, 6 recipients need 3
		t.Errorf("jobs worked = %d, want at least 7 pages", done)
	}
	got := f.campaign(t, scheduled.ID)
	if got.Status != domain.StatusSending || got.MaterializedAt == nil {
		t.Fatalf("campaign = %s, materialized_at %v; want sending", got.Status, got.MaterializedAt)
	}
	msgs := f.messages(t, scheduled.ID)
	if len(msgs) != 13 {
		t.Fatalf("messages = %d, want 13", len(msgs))
	}
	for _, ch := range []domain.Channel{sms, email} {
		for id := range idsOf(scheduled.ID, ch, f.crm.recipients[ch]) {
			if _, ok := msgs[id]; !ok {
				t.Errorf("a %s recipient has no message", ch)
			}
		}
	}
	if n := f.sendJobsByQueue(t); n["send_sms"] != 7 || n["send_email"] != 6 {
		t.Errorf("send jobs = %v, want 7 sms and 6 email, each message once", n)
	}
	for _, j := range f.riverJobs(t, "campaign.materialize") {
		if a := materializeArgs(t, j); a.ScheduleID == nil || *a.ScheduleID != *scheduled.ScheduleID {
			t.Errorf("page job %d (after %v) carries schedule id %v, want %v", j.ID, a.After, a.ScheduleID, scheduled.ScheduleID)
		}
	}
}

// Acceptance 5 (A2): who is reached is decided when the campaign starts.
func TestScheduled_TheAudienceIsCountedAtSendTime(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 5)
	f.crm.recipients[email] = recipients(email, 1, 5)
	scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	if scheduled.Audience.SMS != 80 {
		t.Fatalf("the estimate = %+v", scheduled.Audience)
	}

	// Between scheduling and the send time: sms customer 2 withdraws consent,
	// a new customer 6 joins, and the CRM counts differently.
	f.crm.recipients[sms] = append(recipients(sms, 1, 1), recipients(sms, 3, 4)...)
	f.crm.recipients[email] = recipients(email, 1, 6)
	both := 4
	f.crm.count = crmclient.Count{
		Total: 6, SMS: 5, Email: 6, Both: both,
		MaxFirstNameLen: crmclient.ChannelInts{SMS: 4, Email: 4},
		NonGSMNames:     &crmclient.ChannelInts{},
	}
	f.fire(t)
	f.workWhere(t, f.worker(t), anyJob)

	got := f.campaign(t, scheduled.ID)
	if got.Status != domain.StatusSending {
		t.Fatalf("status = %s, want sending", got.Status)
	}
	if got.Audience == nil || got.Audience.SMS != 5 || got.Audience.Email != 6 || got.Audience.Total != 6 || got.Audience.Both == nil || *got.Audience.Both != 4 {
		t.Errorf("stored audience = %+v, want the count taken at send time", got.Audience)
	}
	msgs := f.messages(t, scheduled.ID)
	withdrawn := domain.MessageID(scheduled.ID, recipient(2, sms, "Elif").ID, sms)
	joined := domain.MessageID(scheduled.ID, recipient(6, email, "Elif").ID, email)
	if _, ok := msgs[withdrawn]; ok {
		t.Error("the customer who withdrew consent after scheduling was messaged")
	}
	if _, ok := msgs[joined]; !ok {
		t.Error("the customer who joined the audience after scheduling was not messaged")
	}
	if len(msgs) != 5+6 {
		t.Errorf("messages = %d, want 11", len(msgs))
	}
}

type promotionCounter struct {
	approval.Store
	promotions atomic.Int32
}

func (p *promotionCounter) TransitionCampaign(ctx context.Context, tx pgx.Tx, id uuid.UUID, from, to domain.CampaignStatus, patch domain.CampaignPatch) error {
	err := p.Store.TransitionCampaign(ctx, tx, id, from, to, patch)
	if err == nil && from == domain.StatusScheduled && to == domain.StatusApproving {
		p.promotions.Add(1)
		if patch.Audience == nil {
			return errors.New("promotion without the audience counted at send time")
		}
	}
	return err
}

// Acceptance 6: both channels' jobs find the campaign scheduled, and count the
// audience, but only the one that gets the row lock first promotes it. The
// other joins the approving campaign instead of writing the audience again.
// The CRM answers neither count until both jobs are inside it, so both have
// read the campaign as scheduled and the lock alone decides.
func TestScheduled_TwoChannelJobsPromoteTheCampaignOnce(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 3)
	f.crm.recipients[email] = recipients(email, 1, 3)
	scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	counting := &promotionCounter{Store: f.Store}
	w, reg := f.workerWithMetrics(t, func(o *approval.WorkerOptions) { o.Store = counting })
	listener := campaigntest.Listen(t, f.Pool)
	var arrived sync.WaitGroup
	arrived.Add(2)
	f.crm.onCount = func() {
		arrived.Done()
		arrived.Wait()
	}

	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for n, ch := range []domain.Channel{sms, email} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[n] = w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: scheduled.ID, Channel: ch, ScheduleID: scheduled.ScheduleID}, 1))
		}()
	}
	close(start)
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
	}
	if n := counting.promotions.Load(); n != 1 {
		t.Fatalf("promotions = %d, want exactly one", n)
	}
	got := f.campaign(t, scheduled.ID)
	// scheduled -> approving -> sending: two status changes after scheduling.
	if got.Status != domain.StatusSending || got.Version != scheduled.Version+2 {
		t.Fatalf("%s at version %d, want sending at %d", got.Status, got.Version, scheduled.Version+2)
	}
	if n := len(f.messages(t, scheduled.ID)); n != 6 {
		t.Fatalf("messages = %d, want 6", n)
	}
	if p, j := counter(t, reg, "schedule_promotions_total", map[string]string{"result": "promoted"}),
		counter(t, reg, "schedule_promotions_total", map[string]string{"result": "joined"}); p != 1 || j != 1 {
		t.Errorf("promoted %v joined %v, want 1 and 1", p, j)
	}
	if diff := cmp.Diff([]string{scheduled.ID.String(), scheduled.ID.String()}, listener.Drain(t)); diff != "" {
		t.Fatalf("notifications, the promotion and the move to sending (-want +got):\n%s", diff)
	}
}

// Acceptance 7a: unschedule, edit, schedule again. The first schedule's jobs
// are still in River and still fire; they must write nothing, and the new
// schedule's jobs must not have been swallowed as duplicates of them.
func TestScheduled_JobsOfAnEarlierScheduleDoNothingAfterARescheduleWithAnEdit(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 3)
	f.crm.recipients[email] = recipients(email, 1, 3)
	first := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	back, err := f.Store.Unschedule(t.Context(), first.ID, first.Version)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := f.Store.UpdateDraft(t.Context(), back.ID, back.Version, domain.Draft{
		Name: "edited", Rule: back.Rule, RuleDescription: back.RuleDescription,
		SMSBody: back.SMSBody + " Yeni!", EmailSubject: back.EmailSubject, EmailBody: back.EmailBody, Audience: back.Audience,
	})
	if err != nil {
		t.Fatal(err)
	}
	second := f.scheduleAt(t, edited, f.inTwoHours())
	if *first.ScheduleID == *second.ScheduleID {
		t.Fatal("the schedule id did not change")
	}
	if jobs := f.riverJobs(t, "campaign.materialize"); len(jobs) != 4 {
		t.Fatalf("river rows = %d, want 4: the second schedule's jobs are distinct from the first's", len(jobs))
	}
	w, reg := f.workerWithMetrics(t)
	f.fire(t)

	_, cancelled := f.workWhere(t, w, forSchedule(first.ScheduleID))

	if cancelled != 2 {
		t.Errorf("stale jobs cancelled = %d, want both of the first schedule's", cancelled)
	}
	if n := counter(t, reg, "schedule_stale_jobs_total", nil); n != 2 {
		t.Errorf("schedule_stale_jobs_total = %v, want 2", n)
	}
	if calls := f.crm.exportCalls(); len(calls) != 0 {
		t.Errorf("a stale job called the crm: %+v", calls)
	}
	if got := f.campaign(t, second.ID); got.Status != domain.StatusScheduled || got.Version != second.Version || len(f.messages(t, second.ID)) != 0 {
		t.Errorf("a stale job changed the campaign: %s at version %d, %d messages", got.Status, got.Version, len(f.messages(t, second.ID)))
	}

	f.workWhere(t, w, forSchedule(second.ScheduleID))

	if got := f.campaign(t, second.ID); got.Status != domain.StatusSending {
		t.Errorf("the second schedule's jobs left the campaign %s, want sending", got.Status)
	}
	if n := len(f.messages(t, second.ID)); n != 6 {
		t.Errorf("messages = %d, want 6", n)
	}
	if n := counter(t, reg, "schedule_stale_jobs_total", nil); n != 2 {
		t.Errorf("schedule_stale_jobs_total = %v after the real jobs, want it still 2", n)
	}
}

// Acceptance 7b: unschedule, then send now. The old jobs fire against a
// campaign that is approving, which is the dangerous case: without the
// schedule id they would continue as if they were its own chain.
func TestScheduled_JobsOfAnEarlierScheduleDoNothingAfterSendNow(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 3)
	f.crm.recipients[email] = recipients(email, 1, 3)
	first := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	back, err := f.Store.Unschedule(t.Context(), first.ID, first.Version)
	if err != nil {
		t.Fatal(err)
	}
	now := f.approve(t, back)
	if now.ScheduleID != nil || now.Status != domain.StatusApproving {
		t.Fatalf("send-now campaign = %s with schedule id %v", now.Status, now.ScheduleID)
	}
	rows := f.riverJobs(t, "campaign.materialize")
	if len(rows) != 4 {
		t.Fatalf("river rows = %d, want 2 old and 2 new", len(rows))
	}
	w, reg := f.workerWithMetrics(t)
	f.fire(t)

	_, cancelled := f.workWhere(t, w, forSchedule(first.ScheduleID))

	if cancelled != 2 || counter(t, reg, "schedule_stale_jobs_total", nil) != 2 {
		t.Errorf("cancelled %d, stale metric %v; want both old jobs to run and be counted stale", cancelled,
			counter(t, reg, "schedule_stale_jobs_total", nil))
	}
	if n := len(f.messages(t, now.ID)); n != 0 || len(f.crm.exportCalls()) != 0 {
		t.Errorf("messages = %d, crm calls = %d after the stale jobs; want none", n, len(f.crm.exportCalls()))
	}
	if got := f.campaign(t, now.ID); got.Status != domain.StatusApproving || got.Version != now.Version {
		t.Errorf("a stale job changed the campaign: %s at version %d", got.Status, got.Version)
	}

	f.workWhere(t, w, func(a queue.MaterializeArgs) bool { return a.ScheduleID == nil })

	if got := f.campaign(t, now.ID); got.Status != domain.StatusSending {
		t.Errorf("status = %s, want sending", got.Status)
	}
	if n := len(f.messages(t, now.ID)); n != 6 {
		t.Errorf("messages = %d, want 6", n)
	}
}

// A job of a schedule that already started, run again (a retry after a commit
// whose acknowledgement was lost), must not continue on a campaign that has
// moved on to sending.
func TestScheduled_AFirstPageJobRunAgainAfterTheCampaignIsSendingIsStale(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 3)
	f.crm.recipients[email] = recipients(email, 1, 3)
	scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	w, reg := f.workerWithMetrics(t)
	f.fire(t)
	f.workWhere(t, w, anyJob)
	before := f.snapshot(t, scheduled.ID)

	err := w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: scheduled.ID, Channel: sms, ScheduleID: scheduled.ScheduleID}, 2))

	var cancel *rivertype.JobCancelError
	if !errors.As(err, &cancel) {
		t.Fatalf("err = %v, want the job cancelled", err)
	}
	if diff := cmp.Diff(before, f.snapshot(t, scheduled.ID)); diff != "" {
		t.Errorf("a stale job changed something (-before +after):\n%s", diff)
	}
	if n := counter(t, reg, "schedule_stale_jobs_total", nil); n != 1 {
		t.Errorf("schedule_stale_jobs_total = %v, want 1", n)
	}
}

// blockedOnLock polls Postgres until n sessions of this database wait for a
// lock; there is no sleep, only the queries' own round trips.
func (f *fixture) blockedOnLock(t *testing.T, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitFor)
	defer cancel()
	for {
		var waiting int
		err := f.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		if err != nil {
			t.Fatalf("waiting for %d sessions to block: %v", n, err)
		}
		if waiting >= n {
			return
		}
	}
}

// holdRowLock locks the campaign row in a transaction of its own until the
// returned release is called.
func (f *fixture) holdRowLock(t *testing.T, id uuid.UUID) (release func()) {
	t.Helper()
	locked, releaseCh, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- f.Store.InTx(context.WithoutCancel(t.Context()), func(tx pgx.Tx) error {
			if _, err := f.Store.GetCampaignForUpdate(t.Context(), tx, id); err != nil {
				return err
			}
			close(locked)
			<-releaseCh
			return nil
		})
	}()
	<-locked
	var once sync.Once
	release = func() {
		once.Do(func() {
			close(releaseCh)
			if err := <-done; err != nil {
				t.Errorf("the lock holder: %v", err)
			}
		})
	}
	t.Cleanup(release)
	return release
}

// Acceptance 8: the marketer cancels at the very moment the campaign is due.
// One row lock and one version decide, and either side may win; what matters
// is that exactly one does, with nothing half done. The lock is held so both
// sides are already waiting when it is released: the one that queued first goes
// first.
func TestScheduled_CancelAndPromotionRacingOnTheRowLockHaveExactlyOneOutcome(t *testing.T) {
	type outcome struct {
		unscheduleFirst bool
	}
	for name, tc := range map[string]outcome{"the promotion queues first": {false}, "the unschedule queues first": {true}} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.recipients[sms] = recipients(sms, 1, 3)
			f.crm.recipients[email] = recipients(email, 1, 3)
			scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
			w, reg := f.workerWithMetrics(t)
			release := f.holdRowLock(t, scheduled.ID)

			var wg sync.WaitGroup
			var workErr, unscheduleErr error
			promote := func() {
				defer wg.Done()
				workErr = w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: scheduled.ID, Channel: sms, ScheduleID: scheduled.ScheduleID}, 1))
			}
			cancelIt := func() {
				defer wg.Done()
				_, unscheduleErr = f.Store.Unschedule(t.Context(), scheduled.ID, scheduled.Version)
			}
			order := []func(){promote, cancelIt}
			if tc.unscheduleFirst {
				order = []func(){cancelIt, promote}
			}
			for i, step := range order {
				wg.Add(1)
				go step()
				f.blockedOnLock(t, i+1)
			}
			release()
			wg.Wait()

			got := f.campaign(t, scheduled.ID)
			var cancel *rivertype.JobCancelError
			switch got.Status {
			case domain.StatusDraft:
				if unscheduleErr != nil || !errors.As(workErr, &cancel) {
					t.Errorf("the campaign is a draft, so the unschedule won: unschedule err %v, job err %v (want nil and a cancel)", unscheduleErr, workErr)
				}
				if n := len(f.messages(t, scheduled.ID)); n != 0 || len(f.sendJobsByQueue(t)) != 0 {
					t.Errorf("messages = %d, send jobs = %v; the cancelled campaign must have none", n, f.sendJobsByQueue(t))
				}
				if n := counter(t, reg, "schedule_stale_jobs_total", nil); n != 1 {
					t.Errorf("stale = %v, want 1", n)
				}
			case domain.StatusApproving, domain.StatusSending:
				if workErr != nil || !errors.Is(unscheduleErr, store.ErrConflict) {
					t.Errorf("the campaign started, so the promotion won: job err %v, unschedule err %v (want nil and a conflict)", workErr, unscheduleErr)
				}
				if n := len(f.messages(t, scheduled.ID)); n == 0 {
					t.Error("the campaign started but wrote no messages")
				}
			default:
				t.Fatalf("status = %s", got.Status)
			}
			if tc.unscheduleFirst != (got.Status == domain.StatusDraft) {
				t.Errorf("status %s, but the %s", got.Status, name)
			}
		})
	}
}

// Acceptance 9.
func TestScheduled_AnEmptyAudienceAtSendTimeReturnsTheCampaignToADraftWithAReason(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 3)
	f.crm.recipients[email] = recipients(email, 1, 3)
	scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	f.crm.count = crmclient.Count{Total: 40} // nobody has consented to anything
	w, reg := f.workerWithMetrics(t)
	f.fire(t)

	f.workWhere(t, w, anyJob)

	got := f.campaign(t, scheduled.ID)
	if got.Status != domain.StatusDraft || got.FailureReason != "schedule_audience_empty" {
		t.Fatalf("campaign = %s, reason %q; want a draft with schedule_audience_empty", got.Status, got.FailureReason)
	}
	if got.SendAt != nil || got.ScheduleID != nil || got.ApprovedBy != "" || got.ApprovedAt != nil {
		t.Errorf("the schedule and approval remain: %v %v %q %v", got.SendAt, got.ScheduleID, got.ApprovedBy, got.ApprovedAt)
	}
	if n := len(f.messages(t, scheduled.ID)); n != 0 {
		t.Errorf("messages = %d, want none", n)
	}
	if n := counter(t, reg, "schedule_promotions_total", map[string]string{"result": "audience_empty"}); n != 1 {
		t.Errorf("audience_empty promotions = %v, want 1 (the second channel's job is stale)", n)
	}

	// The marketer keeps the work and approves again; the old reason is gone.
	f.crm.count = newFakeCRM().count
	again := f.approve(t, got)
	if again.FailureReason != "" {
		t.Errorf("failure reason after a new approval = %q, want it cleared", again.FailureReason)
	}
}

// Acceptance 10, and the attempts before the last.
func TestScheduled_ACrmThatNeverAnswersReturnsTheCampaignToADraftOnTheLastAttempt(t *testing.T) {
	f := newFixture(t)
	scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	f.crm.countErr = errors.New("crm: connection refused")
	w, reg := f.workerWithMetrics(t)
	args := queue.MaterializeArgs{CampaignID: scheduled.ID, Channel: sms, ScheduleID: scheduled.ScheduleID}

	err := w.Work(t.Context(), job(args, 1))
	if err == nil {
		t.Fatal("attempt 1: no error, so River would not retry")
	}
	var cancel *rivertype.JobCancelError
	if errors.As(err, &cancel) {
		t.Fatal("attempt 1 cancelled the job")
	}
	if got := f.campaign(t, scheduled.ID); got.Status != domain.StatusScheduled || got.Version != scheduled.Version {
		t.Fatalf("after attempt 1 the campaign is %s at version %d, want it untouched and scheduled", got.Status, got.Version)
	}

	err = w.Work(t.Context(), job(args, 12))

	if !errors.As(err, &cancel) {
		t.Errorf("the last attempt: err = %v, want the job cancelled", err)
	}
	got := f.campaign(t, scheduled.ID)
	if got.Status != domain.StatusDraft || got.FailureReason != "schedule_crm_unavailable" || got.SendAt != nil || got.ScheduleID != nil {
		t.Errorf("campaign = %s, reason %q, send_at %v, schedule %v; want a draft with schedule_crm_unavailable and no schedule",
			got.Status, got.FailureReason, got.SendAt, got.ScheduleID)
	}
	if n := counter(t, reg, "schedule_promotions_total", map[string]string{"result": "crm_unavailable"}); n != 1 {
		t.Errorf("crm_unavailable promotions = %v, want 1", n)
	}
}

// A schedule's rule that the CRM no longer accepts (its catalog changed) is not
// an outage: retrying cannot fix it.
func TestScheduled_ARuleTheCrmNowRejectsReturnsTheCampaignToADraft(t *testing.T) {
	f := newFixture(t)
	scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
	f.crm.countErr = &crmclient.InvalidRuleError{}
	w := f.worker(t)

	err := w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: scheduled.ID, Channel: sms, ScheduleID: scheduled.ScheduleID}, 1))

	var cancel *rivertype.JobCancelError
	if !errors.As(err, &cancel) {
		t.Errorf("err = %v, want the job cancelled at once", err)
	}
	if got := f.campaign(t, scheduled.ID); got.Status != domain.StatusDraft || got.FailureReason != "schedule_rule_rejected" {
		t.Errorf("campaign = %s, reason %q; want a draft with schedule_rule_rejected", got.Status, got.FailureReason)
	}
}

// The other channel promoted the campaign while this job was counting, then
// the count failed for good. Cancelling quietly would leave this channel
// unmaterialised and the campaign approving for ever, so it fails the campaign
// as the send-now path does on the same error.
func TestScheduled_ACountThatFailsForGoodAfterTheOtherChannelPromotedFailsTheCampaign(t *testing.T) {
	for name, countErr := range map[string]error{
		"the crm never answers": errors.New("crm: connection refused"),
		"the rule is rejected":  &crmclient.InvalidRuleError{},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			scheduled := f.scheduleAt(t, f.draft(t, 1, draftSpec{}), f.inTwoHours())
			f.crm.countErr = countErr
			promoted := false
			f.crm.onCount = func() {
				if promoted {
					return
				}
				promoted = true
				// Channel A's promotion lands while this job is counting, and
				// its first page has already queued a message.
				err := f.Store.InTx(t.Context(), func(tx pgx.Tx) error {
					if err := f.Store.TransitionCampaign(t.Context(), tx, scheduled.ID, domain.StatusScheduled, domain.StatusApproving, domain.CampaignPatch{}); err != nil {
						return err
					}
					_, err := f.Store.InsertMessages(t.Context(), tx, []domain.Message{campaigntest.Message(scheduled.ID, 1, sms, domain.StateQueued)})
					return err
				})
				if err != nil {
					t.Error(err)
				}
			}
			w := f.worker(t)

			err := w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: scheduled.ID, Channel: email, ScheduleID: scheduled.ScheduleID}, 12))

			var cancel *rivertype.JobCancelError
			if !errors.As(err, &cancel) {
				t.Errorf("err = %v, want the job cancelled", err)
			}
			if got := f.campaign(t, scheduled.ID); got.Status != domain.StatusFailed || got.FailureReason == "" {
				t.Errorf("campaign = %s, reason %q; want failed with a reason, not approving for ever", got.Status, got.FailureReason)
			}
			if n := f.messageCount(t, scheduled.ID, sms, domain.StateQueued); n != 0 {
				t.Errorf("%d messages are still queued", n)
			}
			if n := f.messageCount(t, scheduled.ID, sms, domain.StateFailed); n != 1 {
				t.Errorf("failed messages = %d, want the queued one failed", n)
			}
		})
	}
}
