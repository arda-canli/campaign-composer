package completer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/completer"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// fakeStore answers CompleteFinishedCampaigns with a fixed result.
type fakeStore struct {
	ids   []uuid.UUID
	err   error
	calls int
}

func (f *fakeStore) CompleteFinishedCampaigns(context.Context) ([]uuid.UUID, error) {
	f.calls++
	return f.ids, f.err
}

func newWorker(t *testing.T, st completer.Completer, log *slog.Logger) (*completer.Worker, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	w, err := completer.NewWorker(st, log, reg)
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	return w, reg
}

func completedTotal(t *testing.T, reg *prometheus.Registry) float64 {
	t.Helper()
	return campaigntest.Metric(t, reg, "campaigns_completed_total", nil)
}

func TestArgs_KindIsStable(t *testing.T) {
	// It is stored in river_job rows, so renaming it would orphan queued jobs.
	if got := (completer.CompleteArgs{}).Kind(); got != "campaign.complete" {
		t.Errorf("Kind = %q", got)
	}
}

func TestWork_CallsTheStoreAndCountsWhatItCompleted(t *testing.T) {
	st := &fakeStore{ids: []uuid.UUID{uuid.New(), uuid.New()}}
	w, reg := newWorker(t, st, discard())

	if err := w.Work(t.Context(), &river.Job[completer.CompleteArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	st.ids = []uuid.UUID{uuid.New()}
	if err := w.Work(t.Context(), &river.Job[completer.CompleteArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	st.ids = nil
	if err := w.Work(t.Context(), &river.Job[completer.CompleteArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if st.calls != 3 {
		t.Errorf("the store was called %d times, want 3", st.calls)
	}
	if got := completedTotal(t, reg); got != 3 {
		t.Errorf("campaigns_completed_total = %v, want 3 (2 + 1 + 0)", got)
	}
}

func TestWork_LogsEachCompletedCampaign(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	var logs bytes.Buffer
	w, _ := newWorker(t, &fakeStore{ids: []uuid.UUID{a, b}}, slog.New(slog.NewTextHandler(&logs, nil)))

	if err := w.Work(t.Context(), &river.Job[completer.CompleteArgs]{}); err != nil {
		t.Fatal(err)
	}

	for _, id := range []uuid.UUID{a, b} {
		if !strings.Contains(logs.String(), id.String()) {
			t.Errorf("the log lacks campaign %s:\n%s", id, &logs)
		}
	}
}

// The next tick is the retry. A failed sweep that River retried too would
// stack up behind the ticks that keep coming.
func TestWork_AFailedSweepIsCancelledNotRetried(t *testing.T) {
	boom := errors.New("lock timeout")
	var logs bytes.Buffer
	w, reg := newWorker(t, &fakeStore{err: boom}, slog.New(slog.NewTextHandler(&logs, nil)))

	err := w.Work(t.Context(), &river.Job[completer.CompleteArgs]{})

	var cancelled *river.JobCancelError
	if !errors.As(err, &cancelled) {
		t.Fatalf("err = %v, want a river.JobCancel so River does not retry", err)
	}
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap the store's error", err)
	}
	if got := completedTotal(t, reg); got != 0 {
		t.Errorf("campaigns_completed_total = %v after a failure", got)
	}
	if !strings.Contains(logs.String(), "lock timeout") || !strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("the failure was not logged as an error:\n%s", &logs)
	}
}

func TestNewWorker_RefusesAMissingStoreAndAClashingRegistry(t *testing.T) {
	if _, err := completer.NewWorker(nil, discard(), prometheus.NewRegistry()); err == nil {
		t.Error("a nil store was accepted")
	}
	reg := prometheus.NewRegistry()
	if _, err := completer.NewWorker(&fakeStore{}, discard(), reg); err != nil {
		t.Fatal(err)
	}
	if _, err := completer.NewWorker(&fakeStore{}, discard(), reg); err == nil {
		t.Error("registering the counter twice did not fail")
	}
	if _, err := completer.NewWorker(&fakeStore{}, nil, nil); err != nil {
		t.Errorf("no logger and no registry must be fine: %v", err)
	}
}

func TestPeriodicJob_ScheduleOptionsAndUniqueness(t *testing.T) {
	tests := []struct {
		name  string
		every time.Duration
		want  time.Duration
	}{
		{"zero means the default", 0, 2 * time.Second},
		{"negative means the default", -time.Second, 2 * time.Second},
		{"an explicit interval", 30 * time.Second, 30 * time.Second},
		// River refuses a unique period under a second, and a job that fails to
		// insert on every tick would never run, silently.
		{"under a second is raised to River's minimum", 100 * time.Millisecond, time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			schedule, construct, opts := completer.Parts(tc.every)

			now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
			if got := schedule.Next(now); !got.Equal(now.Add(tc.want)) {
				t.Errorf("next run = %v, want %v after now", got.Sub(now), tc.want)
			}
			if !opts.RunOnStart {
				t.Error("RunOnStart is off: a new leader would wait a full interval for its first sweep")
			}
			args, insert := construct()
			if _, ok := args.(completer.CompleteArgs); !ok {
				t.Errorf("job args are %T, want CompleteArgs", args)
			}
			if insert == nil || insert.UniqueOpts.ByPeriod != tc.want {
				t.Errorf("insert options = %+v, want a unique period of %v so runs never pile up", insert, tc.want)
			}
		})
	}
	if completer.PeriodicJob(0) == nil {
		t.Error("PeriodicJob returned nil")
	}
}

// migrated is a database with the campaign schema and River's tables.
func migrated(t *testing.T) campaigntest.Env {
	t.Helper()
	env := campaigntest.NewEnv(t)
	if err := queue.Migrate(t.Context(), env.Pool, discard()); err != nil {
		t.Fatalf("river migrations: %v", err)
	}
	return env
}

// Two inserts of the job in one period leave one job: what stops a leader
// change, or two replicas that both think they lead, from running two sweeps
// at once. The period is pinned with ScheduledAt, so the test does not depend
// on what time it runs at.
func TestPeriodicJob_TwoInsertsInOnePeriodLeaveOneJob(t *testing.T) {
	env := migrated(t)
	client, err := river.NewClient(riverpgxv5.New(env.Pool), &river.Config{Logger: discard()})
	if err != nil {
		t.Fatal(err)
	}
	_, construct, _ := completer.Parts(time.Hour)
	args, insert := construct()
	at := func(t time.Time) *river.InsertOpts {
		opts := *insert
		opts.ScheduledAt = t
		return &opts
	}
	noon := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

	first, err := client.Insert(t.Context(), args, at(noon.Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	sameHour, err := client.Insert(t.Context(), args, at(noon.Add(59*time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	nextHour, err := client.Insert(t.Context(), args, at(noon.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}

	if first.UniqueSkippedAsDuplicate || !sameHour.UniqueSkippedAsDuplicate || nextHour.UniqueSkippedAsDuplicate {
		t.Errorf("skipped as duplicate: first %v, same period %v, next period %v; want false, true, false",
			first.UniqueSkippedAsDuplicate, sameHour.UniqueSkippedAsDuplicate, nextHour.UniqueSkippedAsDuplicate)
	}
}

// The sweep must run with nobody inserting a job: River's leader inserts it
// on start and on every tick. The campaign cannot finish before its last
// callback, and the test cannot know which sweep follows it, so it applies
// the callback and then waits sweep by sweep until the campaign is completed.
func TestPeriodicJob_ARealRiverClientSweepsOnItsOwn(t *testing.T) {
	env := migrated(t)
	c := env.SendingCampaign(t, 1)
	m := campaigntest.Message(c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	env.Insert(t, m)
	listener := campaigntest.Listen(t, env.Pool)

	reg := prometheus.NewRegistry()
	worker, err := completer.NewWorker(env.Store, discard(), reg)
	if err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, worker)
	client, err := river.NewClient(riverpgxv5.New(env.Pool), &river.Config{
		Logger:       discard(),
		Queues:       map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 2}},
		Workers:      workers,
		PeriodicJobs: []*river.PeriodicJob{completer.PeriodicJob(time.Second)},
	})
	if err != nil {
		t.Fatal(err)
	}
	sweeps, cancelSubscription := client.Subscribe(river.EventKindJobCompleted)
	defer cancelSubscription()
	if err := client.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		if err := client.StopAndCancel(ctx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	nextSweep := func() {
		t.Helper()
		select {
		case ev := <-sweeps:
			if ev.Job.Kind != "campaign.complete" {
				t.Fatalf("a %q job ran, want only the sweep", ev.Job.Kind)
			}
		case <-ctx.Done():
			t.Fatal("no sweep ran: the periodic job did not fire")
		}
	}
	status := func() domain.CampaignStatus {
		t.Helper()
		got, err := env.Store.GetCampaign(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Status
	}

	nextSweep() // the one River runs on becoming leader
	if got := status(); got != domain.StatusSending {
		t.Fatalf("status = %s after a sweep with a message still accepted, want sending", got)
	}
	res, err := env.Store.ApplyDeliveryEvent(ctx, store.DeliveryEvent{
		EventID: "evt_1", ProviderMessageID: "sms_1", MessageID: m.ID, Channel: domain.ChannelSMS,
		Status: domain.StateDelivered, OccurredAt: campaigntest.Epoch,
	})
	if err != nil || res != store.ResultApplied {
		t.Fatalf("apply = %q, %v", res, err)
	}
	for status() != domain.StatusCompleted {
		nextSweep()
	}

	if got := completedTotal(t, reg); got != 1 {
		t.Errorf("campaigns_completed_total = %v, want 1", got)
	}
	// One notification from the callback, one from the sweep.
	if n := listener.Drain(t); len(n) != 2 || n[0] != c.ID.String() || n[1] != c.ID.String() {
		t.Errorf("notifications = %v, want the campaign id twice", n)
	}
}
