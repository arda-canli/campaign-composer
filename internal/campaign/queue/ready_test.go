package queue_test

import (
	"context"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
)

func TestReadyCheck_FollowsTheClientLifecycle(t *testing.T) {
	pool := migrated(t)
	client, err := queue.NewClient(pool, workerOptions(), discard())
	if err != nil {
		t.Fatal(err)
	}

	if err := queue.ReadyCheck(client)(t.Context()); err == nil {
		t.Error("a client that was never started reported ready")
	}

	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	check := queue.ReadyCheck(client)
	if err := check(t.Context()); err != nil {
		t.Errorf("a running client reported %v", err)
	}

	stopCtx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := client.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	if err := check(t.Context()); err == nil {
		t.Error("a stopped client reported ready")
	}
}
