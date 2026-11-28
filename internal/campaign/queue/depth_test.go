package queue_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
)

// insertSend enqueues n send jobs on the channel's queue through the insert-only
// client the api role uses, the way approval does.
func insertSend(t *testing.T, pool *pgxpool.Pool, ch domain.Channel, n int, opts *river.InsertOpts) []int64 {
	t.Helper()
	client, err := queue.NewClient(pool, queue.Options{Role: queue.RoleAPI}, discard())
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for range n {
		res, err := client.Insert(t.Context(), queue.SendArgs{MessageID: uuid.New(), Channel: ch}, opts)
		if err != nil {
			t.Fatalf("insert: %v", err)
		}
		ids = append(ids, res.Job.ID)
	}
	return ids
}

// setState moves jobs to a state the way River's own life cycle leaves them.
func setState(t *testing.T, pool *pgxpool.Pool, state string, ids []int64) {
	t.Helper()
	var sql string
	switch state {
	case "running":
		sql = `UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now(), attempted_by = ARRAY['w'] WHERE id = ANY($1)`
	case "retryable":
		sql = `UPDATE river_job SET state = 'retryable', attempt = 1, attempted_at = now(), attempted_by = ARRAY['w'], scheduled_at = now() + interval '1 minute' WHERE id = ANY($1)`
	case "completed", "discarded", "cancelled":
		sql = `UPDATE river_job SET state = '` + state + `', attempt = 1, attempted_at = now(), attempted_by = ARRAY['w'], finalized_at = now() WHERE id = ANY($1)`
	default:
		t.Fatalf("unknown state %q", state)
	}
	if _, err := pool.Exec(t.Context(), sql, ids); err != nil {
		t.Fatalf("set %s: %v", state, err)
	}
}

// Row 6: queue depth is counted from River's own rows, per state, for the three
// queues; every queue is listed, empty or not.
func TestDepths_CountRealJobsInEachStatePerQueue(t *testing.T) {
	pool := migrated(t)
	future := &river.InsertOpts{ScheduledAt: time.Now().Add(time.Hour)}

	insertSend(t, pool, domain.ChannelSMS, 3, nil) // available
	setState(t, pool, "running", insertSend(t, pool, domain.ChannelSMS, 2, nil))
	setState(t, pool, "retryable", insertSend(t, pool, domain.ChannelSMS, 4, nil))
	insertSend(t, pool, domain.ChannelSMS, 5, future) // scheduled
	insertSend(t, pool, domain.ChannelEmail, 7, nil)
	setState(t, pool, "running", insertSend(t, pool, domain.ChannelEmail, 1, nil))
	// Finished jobs are history, not depth.
	setState(t, pool, "completed", insertSend(t, pool, domain.ChannelSMS, 6, nil))
	setState(t, pool, "discarded", insertSend(t, pool, domain.ChannelSMS, 1, nil))
	setState(t, pool, "cancelled", insertSend(t, pool, domain.ChannelEmail, 2, nil))

	got, err := queue.NewDepthReader(pool).Depths(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []queue.Depth{
		{Name: "send_sms", Available: 3, Running: 2, Retryable: 4, Scheduled: 5},
		{Name: "send_email", Available: 7, Running: 1},
		{Name: "default"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Depths (-want +got):\n%s", diff)
	}
}

func TestDepths_AnEmptyDatabaseListsEveryQueueAtZero(t *testing.T) {
	pool := migrated(t)

	got, err := queue.NewDepthReader(pool).Depths(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []queue.Depth{{Name: "send_sms"}, {Name: "send_email"}, {Name: "default"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Depths (-want +got):\n%s", diff)
	}
}

// Jobs of another queue are not ours to report.
func TestDepths_AJobOnAnotherQueueIsNotListed(t *testing.T) {
	pool := migrated(t)
	ids := insertSend(t, pool, domain.ChannelSMS, 2, nil)
	if _, err := pool.Exec(t.Context(), `UPDATE river_job SET queue = 'somebody_elses' WHERE id = ANY($1)`, ids); err != nil {
		t.Fatal(err)
	}

	got, err := queue.NewDepthReader(pool).Depths(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for _, d := range got {
		if d.Available != 0 {
			t.Errorf("%+v counts a job of another queue", d)
		}
	}
	if len(got) != 3 {
		t.Errorf("%d queues listed, want the three of ours", len(got))
	}
}

func TestDepths_AFailedReadIsAnError(t *testing.T) {
	pool := migrated(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := queue.NewDepthReader(pool).Depths(ctx); err == nil {
		t.Error("a cancelled context gave no error")
	}
}

// D-023: a scheduled campaign's materialise jobs wait on the default queue for
// up to 30 days. They are counted as scheduled, not as waiting work.
func TestDepths_AScheduledMaterialiseJobIsCountedAsScheduled(t *testing.T) {
	pool := migrated(t)
	client, err := queue.NewClient(pool, queue.Options{Role: queue.RoleAPI}, discard())
	if err != nil {
		t.Fatal(err)
	}
	schedule := uuid.New()
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		_, err := client.Insert(t.Context(), queue.MaterializeArgs{CampaignID: uuid.New(), Channel: ch, ScheduleID: &schedule},
			&river.InsertOpts{ScheduledAt: time.Now().Add(48 * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
	}

	got, err := queue.NewDepthReader(pool).Depths(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if want := (queue.Depth{Name: "default", Scheduled: 2}); got[2] != want {
		t.Errorf("default queue = %+v, want %+v", got[2], want)
	}
}
