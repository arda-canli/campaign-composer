package runner_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
)

// Row 5: a client that leaves mid-stream stops only the writing. The run
// finishes, persists and frees the lease, and the UI recovers by polling.
func TestCompose_ADisconnectedClientDoesNotStopTheRun(t *testing.T) {
	count := tools(countCall("toolu_1"))
	// Long copy, so that the run has far more draft events to emit after the
	// client left than the stream's buffer holds: a run that waited for a
	// reader that is gone would never finish.
	long := func(in *proposal.Input) {
		in.EmailBody = "Merhaba {{first_name}},\n\n" + strings.Repeat("Sepetinde ürünler var. ", 200)
	}
	propose := tools(proposeCall("toolu_2", long))
	e := newEnv(t, []llm.Step{llm.Reply(count), llm.Reply(propose)})
	c := e.draft(1)
	listener := campaigntest.Listen(t, e.Pool)
	e.Gate.hold(1)

	ctx, leave := context.WithCancel(t.Context())
	s := e.openCtx(ctx, c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	if first := s.next(t); first.event != "run" {
		t.Fatalf("first frame = %+v, want the run event", first)
	}
	e.Gate.waitEntered(t, 1)

	// The client leaves, and the server is done with its connection: the
	// handler has returned, so everything the run emits from now on has
	// nobody to go to.
	drain(e.closed)
	leave()
	waitClosed(t, e.closed)
	e.Gate.open()

	listener.WaitFor(t, c.ID.String())

	got := e.campaign(c.ID)
	if got.Version != 2 || got.SMSBody == "" {
		t.Errorf("the proposal was not saved after the client left: %+v", got)
	}
	conv, ok, err := e.Store.LoadConversation(t.Context(), c.ID)
	if err != nil || !ok || len(conv.Messages) != 5 {
		t.Fatalf("conversation = %d messages, %v, %v; want the whole run's 5", len(conv.Messages), ok, err)
	}
	if !bytes.Equal(conv.Messages[4].Raw, propose.Raw) {
		t.Errorf("the last stored turn is not the model's raw content")
	}
	if runs := e.runs(c.ID); len(runs) != 1 || runs[0].End != "proposed" {
		t.Errorf("run records = %+v, want one proposed run", runs)
	}
	if l := e.lease(c.ID); l.RunID != nil || l.Until != nil {
		t.Errorf("the lease was not released: %+v", l)
	}
	e.settled()
}

func drain(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func waitClosed(t testing.TB, ch chan struct{}) {
	t.Helper()
	ctx := deadline(t)
	select {
	case <-ch:
	case <-ctx.Done():
		t.Fatal("the server never closed the client's connection")
	}
}
