package reconciler_test

import (
	"context"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/reconciler"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

func TestPeriodicJob_ScheduleOptionsAndUniqueness(t *testing.T) {
	tests := []struct {
		name  string
		every time.Duration
		want  time.Duration
	}{
		{"zero means the default", 0, 30 * time.Second},
		{"negative means the default", -time.Second, 30 * time.Second},
		{"an explicit interval", time.Minute, time.Minute},
		// River refuses a unique period under a second, and a job that fails to
		// insert on every tick would never run, silently.
		{"under a second is raised to River's minimum", 100 * time.Millisecond, time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			schedule, construct, opts := reconciler.Parts(tc.every)

			now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
			if got := schedule.Next(now); !got.Equal(now.Add(tc.want)) {
				t.Errorf("next run = %v, want %v after now", got.Sub(now), tc.want)
			}
			if !opts.RunOnStart {
				t.Error("RunOnStart is off: a new leader would wait a full interval for its first run")
			}
			args, insert := construct()
			if _, ok := args.(reconciler.ReconcileArgs); !ok {
				t.Errorf("job args are %T, want ReconcileArgs", args)
			}
			if insert == nil || insert.UniqueOpts.ByPeriod != tc.want {
				t.Errorf("insert options = %+v, want a unique period of %v so runs never pile up", insert, tc.want)
			}
		})
	}
	if reconciler.PeriodicJob(0) == nil {
		t.Error("PeriodicJob returned nil")
	}
}

// migrated is a harness whose database also has River's tables.
func migrated(t *testing.T, tune func(*reconciler.Options)) *harness {
	t.Helper()
	h := newHarness(t, tune)
	if err := queue.Migrate(t.Context(), h.env.Pool, discard()); err != nil {
		t.Fatalf("river migrations: %v", err)
	}
	return h
}

// Two inserts of the job in one period leave one job: what stops a leader
// change, or two replicas that both think they lead, from running two
// reconciles at once. The period is pinned with ScheduledAt, so the test does
// not depend on what time it runs at.
func TestPeriodicJob_TwoInsertsInOnePeriodLeaveOneJob(t *testing.T) {
	h := migrated(t, nil)
	client, err := river.NewClient(riverpgxv5.New(h.env.Pool), &river.Config{Logger: discard()})
	if err != nil {
		t.Fatal(err)
	}
	_, construct, _ := reconciler.Parts(time.Hour)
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

// The job must run with nobody inserting it: River's leader inserts it on
// start and on every tick, and the worker applies what the provider says.
func TestPeriodicJob_ARealRiverClientReconcilesOnItsOwn(t *testing.T) {
	h := migrated(t, nil)
	c := h.env.SendingCampaign(t, 1)
	m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	h.sms.report(providerID, contract.StatusDelivered, deliveredAt, "")
	workers := river.NewWorkers()
	river.AddWorker(workers, h.worker)
	client, err := river.NewClient(riverpgxv5.New(h.env.Pool), &river.Config{
		Logger:       discard(),
		Queues:       map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 2}},
		Workers:      workers,
		PeriodicJobs: []*river.PeriodicJob{reconciler.PeriodicJob(time.Second)},
	})
	if err != nil {
		t.Fatal(err)
	}
	runs, cancelSubscription := client.Subscribe(river.EventKindJobCompleted)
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

	select {
	case ev := <-runs: // the run River makes on becoming leader
		if ev.Job.Kind != "message.reconcile" {
			t.Fatalf("a %q job ran, want only the reconcile", ev.Job.Kind)
		}
	case <-ctx.Done():
		t.Fatal("no run happened: the periodic job did not fire")
	}

	if got := h.message(t, m.ID); got.State != domain.StateDelivered {
		t.Errorf("state = %s after the first run, want delivered", got.State)
	}
}
