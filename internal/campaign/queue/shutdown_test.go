package queue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
)

// fakeClient stands in for a River client: Stop waits until its context is
// done (a job that will not finish), unless done is closed first.
type fakeClient struct {
	stopBlocks      bool
	cancelBlocks    bool
	stopCalls       int
	stopCancelCalls int
}

func (f *fakeClient) Stop(ctx context.Context) error {
	f.stopCalls++
	if f.stopBlocks {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (f *fakeClient) StopAndCancel(ctx context.Context) error {
	f.stopCancelCalls++
	if f.cancelBlocks {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func TestShutdown(t *testing.T) {
	const short = 20 * time.Millisecond
	tests := []struct {
		name           string
		client         fakeClient
		wantErr        bool
		wantCancelCall int
	}{
		{"jobs finish within the drain window", fakeClient{}, false, 0},
		{"a job outlives the drain window so the client is cancelled", fakeClient{stopBlocks: true}, false, 1},
		{"even the hard stop times out", fakeClient{stopBlocks: true, cancelBlocks: true}, true, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.client

			err := queue.Shutdown(t.Context(), &c, short, short, discard())

			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if c.stopCalls != 1 || c.stopCancelCalls != tc.wantCancelCall {
				t.Errorf("Stop called %d times, StopAndCancel %d; want 1 and %d", c.stopCalls, c.stopCancelCalls, tc.wantCancelCall)
			}
		})
	}
}

func TestShutdown_StillStopsWhenTheCallersContextIsAlreadyCancelled(t *testing.T) {
	// The process is shutting down because its context was cancelled, so a
	// shutdown that honoured that context would never drain anything.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := &fakeClient{}

	err := queue.Shutdown(ctx, c, time.Second, time.Second, discard())

	if err != nil || c.stopCalls != 1 {
		t.Errorf("err = %v, Stop calls = %d; want a clean stop despite the cancelled context", err, c.stopCalls)
	}
}

func TestShutdown_ReportsTheHardStopFailure(t *testing.T) {
	c := &fakeClient{stopBlocks: true, cancelBlocks: true}

	err := queue.Shutdown(t.Context(), c, time.Millisecond, time.Millisecond, discard())

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap context.DeadlineExceeded", err)
	}
}

// stuckWorker holds its job until the job's context is cancelled, the way a
// send blocked on a hung provider would.
type stuckWorker struct {
	river.WorkerDefaults[queue.SendArgs]
	started   chan struct{}
	cancelled chan struct{}
}

func (w *stuckWorker) Work(ctx context.Context, _ *river.Job[queue.SendArgs]) error {
	close(w.started)
	<-ctx.Done()
	close(w.cancelled)
	return ctx.Err()
}

// Against a real River client: Stop times out on a job that will not finish,
// and StopAndCancel then cancels the job's context so the client can stop.
func TestShutdown_CancelsAJobThatOutlivesTheDrainWindow(t *testing.T) {
	pool := migrated(t)
	w := &stuckWorker{started: make(chan struct{}), cancelled: make(chan struct{})}
	workers := queue.NewWorkers()
	river.AddWorker(workers, w)
	o := workerOptions()
	o.Workers = workers
	client, err := queue.NewClient(pool, o, discard())
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	insertTx(t, pool, true, func(ctx context.Context, tx pgx.Tx) {
		if _, err := client.InsertTx(ctx, tx, queue.SendArgs{MessageID: uuid.New(), Channel: domain.ChannelSMS}, nil); err != nil {
			t.Fatal(err)
		}
	})
	select {
	case <-w.started:
	case <-t.Context().Done():
		t.Fatal("the job never started")
	}

	err = queue.Shutdown(t.Context(), client, 50*time.Millisecond, 10*time.Second, discard())

	if err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case <-w.cancelled:
	default:
		t.Error("the stuck job's context was never cancelled")
	}
	select {
	case <-client.Stopped():
	default:
		t.Error("the client has not stopped")
	}
}
