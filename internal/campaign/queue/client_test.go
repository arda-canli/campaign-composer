package queue_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertest"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
)

func TestNewClient_WorkerRoleStartsAndStopsCleanly(t *testing.T) {
	pool := migrated(t)
	client, err := queue.NewClient(pool, workerOptions(), discard())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	if err := client.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := client.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	select {
	case <-client.Stopped():
	default:
		t.Error("Stopped() is not closed after Stop returned")
	}
}

// sendWorker records each job it is given, so a test can wait for work to
// arrive without sleeping.
type sendWorker struct {
	river.WorkerDefaults[queue.SendArgs]
	got chan *river.Job[queue.SendArgs]
}

func (w *sendWorker) Work(_ context.Context, job *river.Job[queue.SendArgs]) error {
	w.got <- job
	return nil
}

func TestNewClient_WorkerRoleRunsSendJobsFromTheirChannelQueues(t *testing.T) {
	pool := migrated(t)
	w := &sendWorker{got: make(chan *river.Job[queue.SendArgs], 2)}
	workers := queue.NewWorkers()
	river.AddWorker(workers, w)
	o := workerOptions()
	o.Workers = workers
	client := startWorker(t, pool, o)

	insertTx(t, pool, true, func(ctx context.Context, tx pgx.Tx) {
		for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
			if _, err := client.InsertTx(ctx, tx, queue.SendArgs{MessageID: uuid.New(), Channel: ch}, nil); err != nil {
				t.Fatalf("InsertTx(%s): %v", ch, err)
			}
		}
	})

	gotQueues := map[domain.Channel]string{}
	for range 2 {
		select {
		case job := <-w.got:
			gotQueues[job.Args.Channel] = job.Queue
		case <-t.Context().Done():
			t.Fatal("jobs were not worked")
		}
	}
	if gotQueues[domain.ChannelSMS] != queue.QueueSMS || gotQueues[domain.ChannelEmail] != queue.QueueEmail {
		t.Errorf("queues = %v, want sms on %s and email on %s", gotQueues, queue.QueueSMS, queue.QueueEmail)
	}
}

type materializeWorker struct {
	river.WorkerDefaults[queue.MaterializeArgs]
	got chan *river.Job[queue.MaterializeArgs]
}

func (w *materializeWorker) Work(_ context.Context, job *river.Job[queue.MaterializeArgs]) error {
	w.got <- job
	return nil
}

func TestNewClient_WorkerRoleRunsMaterializeJobsOnTheDefaultQueue(t *testing.T) {
	pool := migrated(t)
	w := &materializeWorker{got: make(chan *river.Job[queue.MaterializeArgs], 1)}
	workers := queue.NewWorkers()
	river.AddWorker(workers, w)
	o := workerOptions()
	o.Workers = workers
	client := startWorker(t, pool, o)

	insertTx(t, pool, true, func(ctx context.Context, tx pgx.Tx) {
		if _, err := client.InsertTx(ctx, tx, queue.MaterializeArgs{CampaignID: uuid.New()}, nil); err != nil {
			t.Fatalf("InsertTx: %v", err)
		}
	})

	select {
	case job := <-w.got:
		if job.Queue != queue.QueueDefault {
			t.Errorf("queue = %q, want %q", job.Queue, queue.QueueDefault)
		}
	case <-t.Context().Done():
		t.Fatal("the materialise job was not worked")
	}
}

func TestNewClient_InsertOnlyClientInsertsInATransaction(t *testing.T) {
	pool := migrated(t)
	client, err := queue.NewClient(pool, queue.Options{Role: queue.RoleAPI}, discard())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	driver := riverpgxv5.New(pool)
	id := uuid.New()
	args := queue.SendArgs{MessageID: id, Channel: domain.ChannelEmail}

	// Rolled back: the job must never become visible.
	insertTx(t, pool, false, func(ctx context.Context, tx pgx.Tx) {
		if _, err := client.InsertTx(ctx, tx, args, nil); err != nil {
			t.Fatalf("InsertTx: %v", err)
		}
	})
	rivertest.RequireNotInserted(t.Context(), t, driver, args, nil)

	// Committed: the job appears, on its channel's queue.
	insertTx(t, pool, true, func(ctx context.Context, tx pgx.Tx) {
		if _, err := client.InsertTx(ctx, tx, args, nil); err != nil {
			t.Fatalf("InsertTx: %v", err)
		}
	})
	job := rivertest.RequireInserted(t.Context(), t, driver, args, &rivertest.RequireInsertedOpts{Queue: queue.QueueEmail})
	if job.Args.MessageID != id {
		t.Errorf("job message id = %s, want %s", job.Args.MessageID, id)
	}
}

func TestNewClient_InsertOnlyClientCannotStart(t *testing.T) {
	pool := migrated(t)
	client, err := queue.NewClient(pool, queue.Options{Role: queue.RoleAPI}, discard())
	if err != nil {
		t.Fatal(err)
	}

	if err := client.Start(t.Context()); err == nil {
		_ = client.StopAndCancel(context.WithoutCancel(t.Context()))
		t.Fatal("an api-role client started working queues")
	}
}

func TestNewClient_MaterializeJobsAreUniquePerPage(t *testing.T) {
	pool := migrated(t)
	client, err := queue.NewClient(pool, queue.Options{Role: queue.RoleAPI}, discard())
	if err != nil {
		t.Fatal(err)
	}
	campaignID, cursor := uuid.New(), uuid.New()
	// Page 1 of sms twice, then sms page 2, email page 1 and another
	// campaign's page 1: only the repeat is a duplicate.
	jobs := []queue.MaterializeArgs{
		{CampaignID: campaignID, Channel: domain.ChannelSMS},
		{CampaignID: campaignID, Channel: domain.ChannelSMS},
		{CampaignID: campaignID, Channel: domain.ChannelSMS, After: &cursor},
		{CampaignID: campaignID, Channel: domain.ChannelEmail},
		{CampaignID: uuid.New(), Channel: domain.ChannelSMS},
	}

	var skipped []bool
	insertTx(t, pool, true, func(ctx context.Context, tx pgx.Tx) {
		for _, args := range jobs {
			res, err := client.InsertTx(ctx, tx, args, nil)
			if err != nil {
				t.Fatalf("InsertTx: %v", err)
			}
			skipped = append(skipped, res.UniqueSkippedAsDuplicate)
		}
	})

	if want := []bool{false, true, false, false, false}; !equal(skipped, want) {
		t.Errorf("UniqueSkippedAsDuplicate = %v, want %v", skipped, want)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = 'campaign.materialize' AND args->>'campaign_id' = $1", campaignID.String()).Scan(&n); err != nil || n != 3 {
		t.Errorf("jobs for the campaign = %d (err %v), want 3 (sms page 1, sms page 2, email page 1)", n, err)
	}
	var maxAttempts int
	if err := pool.QueryRow(t.Context(), "SELECT max_attempts FROM river_job WHERE kind = 'campaign.materialize' LIMIT 1").Scan(&maxAttempts); err != nil || maxAttempts != 12 {
		t.Errorf("stored max_attempts = %d (err %v), want 12", maxAttempts, err)
	}
}

func equal(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestNewClient_RejectsBadOptions(t *testing.T) {
	pool := migrated(t)
	tests := []struct {
		name    string
		mutate  func(*queue.Options)
		wantErr string
	}{
		{"unknown role", func(o *queue.Options) { o.Role = "boss" }, "role"},
		{"rescue shorter than the job timeout", func(o *queue.Options) { o.JobTimeout, o.RescueAfter = 30*time.Second, 29*time.Second }, "RescueAfter"},
		{"default rescue shorter than a long job timeout", func(o *queue.Options) { o.JobTimeout = 5 * time.Minute }, "RescueAfter"},
		{"no sms workers", func(o *queue.Options) { o.SMSWorkers = 0 }, "SMSWorkers"},
		{"no email workers", func(o *queue.Options) { o.EmailWorkers = -1 }, "EmailWorkers"},
		{"worker role without workers", func(o *queue.Options) { o.Workers = nil }, "workers bundle"},
		{"negative job timeout", func(o *queue.Options) { o.JobTimeout = -time.Second }, "JobTimeout"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := workerOptions()
			tc.mutate(&o)

			client, err := queue.NewClient(pool, o, discard())

			if err == nil {
				t.Fatalf("NewClient accepted %+v", o)
			}
			if client != nil {
				t.Error("a client was returned with the error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

func TestNewClient_RescueEqualToJobTimeoutIsAllowed(t *testing.T) {
	pool := migrated(t)
	o := workerOptions()
	o.JobTimeout, o.RescueAfter = 30*time.Second, 30*time.Second

	if _, err := queue.NewClient(pool, o, discard()); err != nil {
		t.Fatalf("RescueAfter == JobTimeout must be allowed: %v", err)
	}
}

func TestNewClient_ApiRoleNeedsNoWorkersOrCounts(t *testing.T) {
	pool := migrated(t)

	if _, err := queue.NewClient(pool, queue.Options{Role: queue.RoleAPI}, discard()); err != nil {
		t.Fatalf("api role with zero options: %v", err)
	}
}

func TestJobArgsRoundTripThroughRiver(t *testing.T) {
	pool := migrated(t)
	client, err := queue.NewClient(pool, queue.Options{Role: queue.RoleAPI}, discard())
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()

	insertTx(t, pool, true, func(ctx context.Context, tx pgx.Tx) {
		if _, err := client.InsertTx(ctx, tx, queue.SendArgs{MessageID: id, Channel: domain.ChannelSMS}, nil); err != nil {
			t.Fatal(err)
		}
	})

	var raw []byte
	if err := pool.QueryRow(t.Context(), "SELECT args FROM river_job WHERE kind = 'message.send'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got queue.SendArgs
	if err := json.Unmarshal(raw, &got); err != nil || got.MessageID != id || got.Channel != domain.ChannelSMS {
		t.Errorf("args = %s (decoded %+v, err %v)", raw, got, err)
	}
}
