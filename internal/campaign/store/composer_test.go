package store_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const leaseFor = 45 * time.Second

// leaseState is the lease columns of a campaign.
type leaseState struct {
	RunID *uuid.UUID
	Until *time.Time
	Runs  int
}

func (e env) lease(t *testing.T, id uuid.UUID) leaseState {
	t.Helper()
	var s leaseState
	err := e.pool.QueryRow(t.Context(), `SELECT compose_run_id, compose_lease_until, compose_runs FROM campaigns WHERE id = $1`, id).
		Scan(&s.RunID, &s.Until, &s.Runs)
	if err != nil {
		t.Fatalf("read the lease of %s: %v", id, err)
	}
	if s.Until != nil {
		u := s.Until.UTC()
		s.Until = &u
	}
	return s
}

// rows counts the rows of a composer table for a campaign.
func (e env) rows(t *testing.T, table string, id uuid.UUID) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM `+table+` WHERE campaign_id = $1`, id).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func (e env) acquire(t *testing.T, id uuid.UUID) uuid.UUID {
	t.Helper()
	run := uuid.New()
	if err := e.store.AcquireComposeLease(t.Context(), id, run, e.clock.Now().Add(leaseFor)); err != nil {
		t.Fatalf("AcquireComposeLease: %v", err)
	}
	return run
}

func wantLeaseError(t *testing.T, err error, reason string) {
	t.Helper()
	var le *store.LeaseError
	if !errors.As(err, &le) || le.Reason != reason {
		t.Fatalf("err = %v, want a *LeaseError with reason %q", err, reason)
	}
	if !errors.Is(err, store.ErrConflict) {
		t.Errorf("a lease refusal must be an ErrConflict so the API answers 409: %v", err)
	}
}

func TestAcquireComposeLease_TakesAFreeDraft(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	until := e.clock.Now().Add(leaseFor)
	run := uuid.New()

	if err := e.store.AcquireComposeLease(t.Context(), c.ID, run, until); err != nil {
		t.Fatalf("AcquireComposeLease: %v", err)
	}

	got := e.lease(t, c.ID)
	if got.RunID == nil || *got.RunID != run || got.Until == nil || !got.Until.Equal(until) || got.Runs != 1 {
		t.Errorf("lease = %+v, want run %s until %s, 1 run counted", got, run, until)
	}
	after, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != c.Version || !after.UpdatedAt.Equal(c.UpdatedAt) {
		t.Errorf("taking a lease changed the draft: version %d -> %d, updated_at %s -> %s", c.Version, after.Version, c.UpdatedAt, after.UpdatedAt)
	}
}

func TestAcquireComposeLease_ALiveLeaseRefusesAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	first := e.acquire(t, c.ID)
	before := e.lease(t, c.ID)

	err := e.store.AcquireComposeLease(t.Context(), c.ID, uuid.New(), e.clock.Now().Add(time.Hour))

	wantLeaseError(t, err, store.LeaseComposing)
	if after := e.lease(t, c.ID); !cmp.Equal(before, after) || *after.RunID != first {
		t.Errorf("a refused acquire changed the lease: %+v -> %+v", before, after)
	}
}

// The lease is live until its deadline and lapses strictly after it: the
// holder renews at 15 s of 45, so there is slack, and the boundary is where
// the two readers (acquire and UpdateDraft) must agree.
func TestAcquireComposeLease_ALeaseLapsesStrictlyAfterItsDeadline(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	first := e.acquire(t, c.ID)

	e.clock.Advance(leaseFor) // now == compose_lease_until
	err := e.store.AcquireComposeLease(t.Context(), c.ID, uuid.New(), e.clock.Now().Add(leaseFor))
	wantLeaseError(t, err, store.LeaseComposing)

	e.clock.Advance(time.Second)
	second := uuid.New()
	if err := e.store.AcquireComposeLease(t.Context(), c.ID, second, e.clock.Now().Add(leaseFor)); err != nil {
		t.Fatalf("after the deadline: %v", err)
	}
	got := e.lease(t, c.ID)
	if *got.RunID != second || *got.RunID == first || got.Runs != 2 {
		t.Errorf("lease = %+v, want run %s (the second) and 2 runs counted", got, second)
	}
}

func TestAcquireComposeLease_CapsRunsPerCampaign(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	for i := 1; i <= store.MaxComposeRuns; i++ {
		e.acquire(t, c.ID)
		e.clock.Advance(leaseFor + time.Second) // lapse it, as a crashed run would
		if got := e.lease(t, c.ID).Runs; got != i {
			t.Fatalf("after run %d: compose_runs = %d", i, got)
		}
	}

	err := e.store.AcquireComposeLease(t.Context(), c.ID, uuid.New(), e.clock.Now().Add(leaseFor))
	wantLeaseError(t, err, store.LeaseRunLimit)
	if got := e.lease(t, c.ID).Runs; got != store.MaxComposeRuns {
		t.Errorf("a refused acquire counted a run: %d", got)
	}
}

func TestAcquireComposeLease_OnlyADraftIsComposed(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})
	if err != nil {
		t.Fatal(err)
	}

	err = e.store.AcquireComposeLease(t.Context(), c.ID, uuid.New(), e.clock.Now().Add(leaseFor))

	wantLeaseError(t, err, store.LeaseNotDraft)
	if got := e.lease(t, c.ID); got.RunID != nil || got.Runs != 0 {
		t.Errorf("lease = %+v, want none", got)
	}
}

func TestAcquireComposeLease_UnknownCampaignIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	err := e.store.AcquireComposeLease(t.Context(), uuid.New(), uuid.New(), e.clock.Now().Add(leaseFor))

	var le *store.LeaseError
	if !errors.Is(err, store.ErrNotFound) || errors.As(err, &le) {
		t.Errorf("err = %v, want ErrNotFound and no lease error", err)
	}
}

func TestAcquireComposeLease_OneOfManyConcurrentRunsWins(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = e.store.AcquireComposeLease(t.Context(), c.ID, uuid.New(), e.clock.Now().Add(leaseFor))
		}()
	}
	wg.Wait()

	won := 0
	for _, err := range errs {
		if err == nil {
			won++
			continue
		}
		wantLeaseError(t, err, store.LeaseComposing)
	}
	if won != 1 {
		t.Errorf("%d runs took the lease, want exactly 1", won)
	}
	if got := e.lease(t, c.ID).Runs; got != 1 {
		t.Errorf("compose_runs = %d, want 1", got)
	}
}

func TestRenewComposeLease(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)

	t.Run("the holder moves the deadline", func(t *testing.T) {
		e.clock.Advance(15 * time.Second)
		until := e.clock.Now().Add(leaseFor)
		ok, err := e.store.RenewComposeLease(t.Context(), c.ID, run, until)
		if err != nil || !ok {
			t.Fatalf("RenewComposeLease = %v, %v; want true", ok, err)
		}
		if got := e.lease(t, c.ID); got.Until == nil || !got.Until.Equal(until) || got.Runs != 1 {
			t.Errorf("lease = %+v, want the deadline %s and still 1 run", got, until)
		}
	})
	t.Run("another run cannot", func(t *testing.T) {
		before := e.lease(t, c.ID)
		ok, err := e.store.RenewComposeLease(t.Context(), c.ID, uuid.New(), e.clock.Now().Add(time.Hour))
		if err != nil || ok {
			t.Errorf("RenewComposeLease = %v, %v; want false, nil", ok, err)
		}
		if after := e.lease(t, c.ID); !cmp.Equal(before, after) {
			t.Errorf("a stranger's renewal changed the lease: %+v -> %+v", before, after)
		}
	})
	t.Run("a run that was taken over cannot", func(t *testing.T) {
		e.clock.Advance(leaseFor + time.Second)
		e.acquire(t, c.ID)
		ok, err := e.store.RenewComposeLease(t.Context(), c.ID, run, e.clock.Now().Add(leaseFor))
		if err != nil || ok {
			t.Errorf("RenewComposeLease = %v, %v; want false, nil", ok, err)
		}
	})
	t.Run("an unknown campaign is not an error", func(t *testing.T) {
		ok, err := e.store.RenewComposeLease(t.Context(), uuid.New(), run, e.clock.Now().Add(leaseFor))
		if err != nil || ok {
			t.Errorf("RenewComposeLease = %v, %v; want false, nil", ok, err)
		}
	})
}

// A request refused after the lease was taken (a bad kind for the state of
// the conversation) never started a run: it gives the lease back and the run
// does not count against the cap.
func TestReleaseComposeLease(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)

	t.Run("a stranger changes nothing", func(t *testing.T) {
		before := e.lease(t, c.ID)
		if err := e.store.ReleaseComposeLease(t.Context(), c.ID, uuid.New()); err != nil {
			t.Fatal(err)
		}
		if after := e.lease(t, c.ID); !cmp.Equal(before, after) {
			t.Errorf("lease %+v -> %+v", before, after)
		}
	})
	t.Run("the holder frees the campaign and the run is not counted", func(t *testing.T) {
		if err := e.store.ReleaseComposeLease(t.Context(), c.ID, run); err != nil {
			t.Fatal(err)
		}
		if got := e.lease(t, c.ID); got.RunID != nil || got.Until != nil || got.Runs != 0 {
			t.Errorf("lease = %+v, want none and 0 runs", got)
		}
		e.acquire(t, c.ID) // free at once, no waiting for the deadline
	})
}

// --- the conversation ---------------------------------------------------

// A real response's content: odd whitespace and key order, a duplicate key,
// escapes, a number spelt 1.0 and a signature. jsonb would change every one
// of these; the replay must not.
var rawTurns = []json.RawMessage{
	json.RawMessage("[ {\"type\":\"thinking\", \"signature\":\"EqQBCkYIBxgCKkA+/Zx==\",\"thinking\":\"\"} ,\n" +
		"  {\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"count_audience\",\"input\":{\"rule\":{\"conditions\":[]},\"n\":1.0,\"big\":12345678901234567890,\"e\":1e2,\"dup\":1,\"dup\":2}} ]\n"),
	json.RawMessage(`[{"type":"text","text":"Merhaba ü   \"q\" İstanbul 😀 \/"}]`),
	json.RawMessage(`[{"thinking":"","type":"thinking","signature":"b"},{"input":{"z":1,"a":2},"name":"propose_campaign","type":"tool_use","id":"toolu_2"}]`),
}

func userBlocks(blocks ...llm.Block) llm.Message {
	return llm.Message{Role: llm.RoleUser, Blocks: blocks}
}

func textBlock(s string) llm.Block { return llm.Block{Type: llm.BlockText, Text: s} }

func assistantRaw(i int) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Raw: rawTurns[i]}
}

// conversationOf is a stored conversation of every shape of message: user
// text, a system message, assistant raw content, tool results with an error.
func conversationOf() []llm.Message {
	return []llm.Message{
		userBlocks(textBlock("The marketer's brief:\nSon 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılar")),
		{Role: llm.RoleSystem, Blocks: []llm.Block{textBlock("Today is 2026-11-27.\nThe CRM holds 5,000 customers.")}},
		assistantRaw(0),
		userBlocks(
			llm.Block{Type: llm.BlockToolResult, ToolUseID: "toolu_1", Content: `{"total":1284,"description":"İstanbul"}`},
			llm.Block{Type: llm.BlockToolResult, ToolUseID: "toolu_x", Content: `{"issues":[{"field":"sms_body","code":"too_long","message":"171 > 160"}]}`, IsError: true},
			textBlock("The marketer says:\nDaha kısa yap \"lütfen\"\n\n"),
		),
		assistantRaw(1),
		assistantRaw(2),
	}
}

func finish(c domain.Campaign, run uuid.UUID, mods ...func(*store.FinishRun)) store.FinishRun {
	f := store.FinishRun{
		CampaignID: c.ID, RunID: run, Kind: "brief", EndState: "proposed",
		Turns: 3, Repairs: 1, Usage: llm.Usage{InputTokens: 1100, OutputTokens: 900, CacheReadTokens: 2900, CacheWriteTokens: 400},
		StartedAt: epoch, FinishedAt: epoch.Add(8 * time.Second), UserName: "Elif K.",
		Conversation: &store.ConversationWrite{
			Fingerprint: "fp-1", LastDay: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC),
			Owed:         json.RawMessage(`[{"tool_use_id":"toolu_2","tool_name":"propose_campaign","fill":true}]`),
			LastProposal: store.ProposalSnapshot{Name: "Sepet %30", SMSBody: "Selam {{first_name}}", EmailSubject: "Merhaba", EmailBody: "Gövde"},
			Appended:     conversationOf(),
		},
		Draft: &domain.Draft{
			Name: "Sepet %30", Rule: sampleRule(), RuleDescription: "İstanbul, sepete ekledi", SMSBody: "Selam {{first_name}}",
			EmailSubject: "Merhaba", EmailBody: "Gövde", Audience: sampleAudience(),
		},
	}
	for _, m := range mods {
		m(&f)
	}
	return f
}

func TestLoadConversation_NoneYet(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	_, ok, err := e.store.LoadConversation(t.Context(), c.ID)

	if err != nil || ok {
		t.Errorf("LoadConversation = _, %v, %v; want false, nil", ok, err)
	}
}

// Row 10: a stored assistant turn comes back byte for byte, key order and
// whitespace included, and every other message comes back equal.
func TestFinishComposeRun_StoresTheConversationByteForByte(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, run)); err != nil {
		t.Fatalf("FinishComposeRun: %v", err)
	}

	got, ok, err := e.store.LoadConversation(t.Context(), c.ID)
	if err != nil || !ok {
		t.Fatalf("LoadConversation = %v, %v", ok, err)
	}
	want := conversationOf()
	if len(got.Messages) != len(want) {
		t.Fatalf("%d messages, want %d", len(got.Messages), len(want))
	}
	for i, m := range want {
		if got.Messages[i].Role != m.Role {
			t.Errorf("messages[%d].Role = %q, want %q", i, got.Messages[i].Role, m.Role)
		}
		if !bytes.Equal(got.Messages[i].Raw, m.Raw) {
			t.Errorf("messages[%d].Raw is not byte-identical:\n got %q\nwant %q", i, got.Messages[i].Raw, m.Raw)
		}
		if diff := cmp.Diff(m.Blocks, got.Messages[i].Blocks); diff != "" {
			t.Errorf("messages[%d].Blocks (-want +got):\n%s", i, diff)
		}
	}
	if got.Fingerprint != "fp-1" || !got.LastDay.Equal(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("fingerprint = %q, last day = %s", got.Fingerprint, got.LastDay)
	}
	if !jsonEquivalent(got.Owed, `[{"tool_use_id":"toolu_2","tool_name":"propose_campaign","fill":true}]`) {
		t.Errorf("owed = %s", got.Owed)
	}
	wantSnapshot := store.ProposalSnapshot{Name: "Sepet %30", SMSBody: "Selam {{first_name}}", EmailSubject: "Merhaba", EmailBody: "Gövde"}
	if got.LastProposal == nil || *got.LastProposal != wantSnapshot {
		t.Errorf("last proposal = %+v, want %+v", got.LastProposal, wantSnapshot)
	}
}

// The content column is not jsonb, so a raw array that jsonb would rewrite is
// the proof: read the stored bytes themselves.
func TestFinishComposeRun_TheStoredBytesAreTheRawBytes(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, run)); err != nil {
		t.Fatal(err)
	}

	var stored []byte
	var role string
	if err := e.pool.QueryRow(t.Context(), `SELECT role, content FROM composer_turns WHERE campaign_id = $1 AND seq = 2`, c.ID).Scan(&role, &stored); err != nil {
		t.Fatal(err)
	}
	if role != "assistant" || !bytes.Equal(stored, rawTurns[0]) {
		t.Errorf("seq 2: role %q, content %q; want assistant and the raw bytes %q", role, stored, rawTurns[0])
	}
	var dataType string
	if err := e.pool.QueryRow(t.Context(), `SELECT data_type FROM information_schema.columns WHERE table_name = 'composer_turns' AND column_name = 'content'`).Scan(&dataType); err != nil || dataType != "bytea" {
		t.Errorf("composer_turns.content is %q (err %v), want bytea", dataType, err)
	}
}

func jsonEquivalent(got json.RawMessage, want string) bool {
	var a, b any
	return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && cmp.Equal(a, b)
}

func TestFinishComposeRun_ProposedSavesTheDraftTheRunAndFreesTheLease(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	listener := campaigntest.Listen(t, e.pool)
	e.clock.Advance(8 * time.Second)

	version, err := e.store.FinishComposeRun(t.Context(), finish(c, run))
	if err != nil {
		t.Fatalf("FinishComposeRun: %v", err)
	}

	got, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if version != c.Version+1 || got.Version != version {
		t.Errorf("returned version %d, stored %d; want %d", version, got.Version, c.Version+1)
	}
	if got.Name != "Sepet %30" || got.SMSBody != "Selam {{first_name}}" || got.EmailSubject != "Merhaba" || got.EmailBody != "Gövde" ||
		got.RuleDescription != "İstanbul, sepete ekledi" || !cmp.Equal(got.Rule, sampleRule()) || !cmp.Equal(got.Audience, sampleAudience()) {
		t.Errorf("the draft was not saved whole: %+v", got)
	}
	if !got.UpdatedAt.Equal(e.clock.Now()) || got.Status != domain.StatusDraft {
		t.Errorf("updated_at = %s, status = %s", got.UpdatedAt, got.Status)
	}
	if l := e.lease(t, c.ID); l.RunID != nil || l.Until != nil || l.Runs != 1 {
		t.Errorf("lease = %+v, want it cleared and the run still counted", l)
	}

	var rec struct {
		Kind, End   string
		Failure     *string
		Turns, Reps int
		In, Out, CR int
		CW          int
		User        string
		Started     time.Time
		Finished    time.Time
	}
	err = e.pool.QueryRow(t.Context(), `SELECT kind, end_state, failure_code, turns, repairs, input_tokens, output_tokens,
		cache_read_tokens, cache_write_tokens, user_name, started_at, finished_at FROM composer_runs WHERE id = $1`, run).
		Scan(&rec.Kind, &rec.End, &rec.Failure, &rec.Turns, &rec.Reps, &rec.In, &rec.Out, &rec.CR, &rec.CW, &rec.User, &rec.Started, &rec.Finished)
	if err != nil {
		t.Fatalf("the run record: %v", err)
	}
	if rec.Kind != "brief" || rec.End != "proposed" || rec.Failure != nil || rec.Turns != 3 || rec.Reps != 1 ||
		rec.In != 1100 || rec.Out != 900 || rec.CR != 2900 || rec.CW != 400 || rec.User != "Elif K." ||
		!rec.Started.Equal(epoch) || !rec.Finished.Equal(epoch.Add(8*time.Second)) {
		t.Errorf("run record = %+v", rec)
	}

	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

func TestFinishComposeRun_TurnsContinueTheSequence(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	first := e.acquire(t, c.ID)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, first)); err != nil {
		t.Fatal(err)
	}
	second := e.acquire(t, c.ID)
	more := []llm.Message{userBlocks(textBlock("again")), assistantRaw(1)}

	_, err := e.store.FinishComposeRun(t.Context(), finish(c, second, func(f *store.FinishRun) {
		f.Kind, f.EndState, f.Draft = "message", "question", nil
		f.Conversation.Appended = more
		f.Conversation.Fingerprint = "fp-1"
	}))
	if err != nil {
		t.Fatalf("second FinishComposeRun: %v", err)
	}

	got, _, err := e.store.LoadConversation(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := append(conversationOf(), more...)
	if len(got.Messages) != len(want) {
		t.Fatalf("%d messages, want %d", len(got.Messages), len(want))
	}
	if string(got.Messages[len(want)-1].Raw) != string(rawTurns[1]) || got.Messages[len(want)-2].Blocks[0].Text != "again" {
		t.Errorf("the appended turns are not last, in order: %+v", got.Messages[len(want)-2:])
	}
	var seqs []int
	rows, err := e.pool.Query(t.Context(), `SELECT seq FROM composer_turns WHERE campaign_id = $1 ORDER BY seq`, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s int
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		seqs = append(seqs, s)
	}
	for i, s := range seqs {
		if s != i {
			t.Fatalf("seqs = %v, want 0..%d without gaps", seqs, len(want)-1)
		}
	}
	// A question saves no draft: the version is the one the first run left.
	after, _ := e.store.GetCampaign(t.Context(), c.ID)
	if after.Version != c.Version+1 {
		t.Errorf("version = %d, want %d (a question run saves no draft)", after.Version, c.Version+1)
	}
}

func TestFinishComposeRun_AQuestionKeepsTheDraft(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)

	version, err := e.store.FinishComposeRun(t.Context(), finish(c, run, func(f *store.FinishRun) {
		f.EndState, f.Draft = "question", nil
	}))
	if err != nil {
		t.Fatal(err)
	}

	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if version != c.Version || got.Version != c.Version || got.Name != c.Name {
		t.Errorf("returned %d, stored version %d, name %q; want the draft untouched at version %d", version, got.Version, got.Name, c.Version)
	}
	if e.rows(t, "composer_turns", c.ID) != len(conversationOf()) {
		t.Errorf("the question's turns were not stored")
	}
}

// Addition 1: a failed or canceled run appends nothing, so it writes the run
// record and frees the lease and leaves the conversation and the draft alone.
func TestFinishComposeRun_AFailedRunWritesOnlyItsRecord(t *testing.T) {
	for _, end := range []string{"failed", "canceled"} {
		t.Run(end, func(t *testing.T) {
			e := newEnv(t)
			c := e.createDraft(t, 1)
			first := e.acquire(t, c.ID)
			if _, err := e.store.FinishComposeRun(t.Context(), finish(c, first)); err != nil {
				t.Fatal(err)
			}
			beforeTurns := e.rows(t, "composer_turns", c.ID)
			beforeConversation, _, _ := e.store.LoadConversation(t.Context(), c.ID)
			beforeDraft, _ := e.store.GetCampaign(t.Context(), c.ID)
			second := e.acquire(t, c.ID)
			e.clock.Advance(time.Second)

			version, err := e.store.FinishComposeRun(t.Context(), finish(c, second, func(f *store.FinishRun) {
				f.Kind, f.EndState, f.Conversation, f.Draft = "message", end, nil, nil
				if end == "failed" {
					f.FailureCode = "llm_unavailable"
				}
			}))
			if err != nil {
				t.Fatalf("FinishComposeRun: %v", err)
			}

			afterDraft, _ := e.store.GetCampaign(t.Context(), c.ID)
			afterConversation, _, _ := e.store.LoadConversation(t.Context(), c.ID)
			if version != beforeDraft.Version || !cmp.Equal(beforeDraft, afterDraft) {
				t.Errorf("the draft changed: version %d, %+v -> %+v", version, beforeDraft, afterDraft)
			}
			if !cmp.Equal(beforeConversation, afterConversation) || e.rows(t, "composer_turns", c.ID) != beforeTurns {
				t.Errorf("the conversation changed")
			}
			if l := e.lease(t, c.ID); l.RunID != nil || l.Until != nil || l.Runs != 2 {
				t.Errorf("lease = %+v, want it cleared, 2 runs counted", l)
			}
			var gotEnd string
			var code *string
			if err := e.pool.QueryRow(t.Context(), `SELECT end_state, failure_code FROM composer_runs WHERE id = $1`, second).Scan(&gotEnd, &code); err != nil {
				t.Fatalf("the run record: %v", err)
			}
			if gotEnd != end || (end == "failed") != (code != nil && *code == "llm_unavailable") {
				t.Errorf("record = %q, %v; want %q with the failure code only for a failure", gotEnd, code, end)
			}
		})
	}
}

func TestFinishComposeRun_ReplaceStartsAFreshConversation(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	first := e.acquire(t, c.ID)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, first)); err != nil {
		t.Fatal(err)
	}
	second := e.acquire(t, c.ID)
	fresh := []llm.Message{userBlocks(textBlock("seeded brief")), assistantRaw(1)}

	_, err := e.store.FinishComposeRun(t.Context(), finish(c, second, func(f *store.FinishRun) {
		f.Conversation.Replace, f.Conversation.Fingerprint, f.Conversation.Appended = true, "fp-2", fresh
		f.Conversation.LastProposal = store.ProposalSnapshot{Name: "new"}
	}))
	if err != nil {
		t.Fatal(err)
	}

	got, _, err := e.store.LoadConversation(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Fingerprint != "fp-2" || len(got.Messages) != 2 || got.Messages[0].Blocks[0].Text != "seeded brief" || !bytes.Equal(got.Messages[1].Raw, rawTurns[1]) {
		t.Errorf("conversation = %q with %d messages: %+v; want only the fresh turns", got.Fingerprint, len(got.Messages), got.Messages)
	}
	if got.LastProposal == nil || got.LastProposal.Name != "new" {
		t.Errorf("last proposal = %+v", got.LastProposal)
	}
	if n := e.rows(t, "composer_turns", c.ID); n != 2 {
		t.Errorf("%d turns stored, want 2: the old ones must be gone", n)
	}
}

// Row 4: a run whose lease was taken over cannot write anything.
func TestFinishComposeRun_ALostLeaseWritesNothing(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	old := e.acquire(t, c.ID)
	e.clock.Advance(leaseFor + time.Second)
	taker := e.acquire(t, c.ID)
	listener := campaigntest.Listen(t, e.pool)

	_, err := e.store.FinishComposeRun(t.Context(), finish(c, old))

	wantLeaseError(t, err, store.LeaseLost)
	if _, ok, _ := e.store.LoadConversation(t.Context(), c.ID); ok {
		t.Error("a conversation was written")
	}
	after, _ := e.store.GetCampaign(t.Context(), c.ID)
	if after.Version != c.Version || after.Name != c.Name {
		t.Errorf("the draft was written: %+v", after)
	}
	if e.rows(t, "composer_turns", c.ID) != 0 || e.rows(t, "composer_runs", c.ID) != 0 {
		t.Error("turns or a run record were written")
	}
	if l := e.lease(t, c.ID); l.RunID == nil || *l.RunID != taker {
		t.Errorf("the taker's lease was disturbed: %+v", l)
	}
	if got := listener.Drain(t); len(got) != 0 {
		t.Errorf("notified %v for nothing", got)
	}
}

// A lease that lapsed but was never taken is still the run's: nobody else
// wrote, so finishing is safe.
func TestFinishComposeRun_ALapsedLeaseNobodyTookStillFinishes(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	e.clock.Advance(10 * leaseFor)

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, run)); err != nil {
		t.Fatalf("FinishComposeRun: %v", err)
	}
	if e.rows(t, "composer_runs", c.ID) != 1 {
		t.Error("the run record is missing")
	}
}

func TestFinishComposeRun_ACampaignThatLeftDraftIsNotOverwritten(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	// Approval does not take the compose lease, so it can win the race.
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = e.store.FinishComposeRun(t.Context(), finish(c, run))

	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	after, _ := e.store.GetCampaign(t.Context(), c.ID)
	if after.Name != c.Name || after.SMSBody != "" {
		t.Errorf("an approved campaign's draft was overwritten: %+v", after)
	}
	if e.rows(t, "composer_turns", c.ID) != 0 || e.rows(t, "composer_runs", c.ID) != 0 {
		t.Error("something was written")
	}
}

func TestFinishComposeRun_UnknownCampaignIsErrNotFound(t *testing.T) {
	e := newEnv(t)
	c := domain.Campaign{ID: uuid.New()}

	_, err := e.store.FinishComposeRun(t.Context(), finish(c, uuid.New()))

	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// Everything or nothing: a failure at the last step undoes the first ones.
func TestFinishComposeRun_IsOneTransaction(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	// The run record's id is taken, so the insert near the end fails.
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO composer_runs (id, campaign_id, kind, end_state, turns, repairs, input_tokens,
		output_tokens, cache_read_tokens, cache_write_tokens, started_at, finished_at, user_name)
		VALUES ($1, $2, 'brief', 'failed', 0, 0, 0, 0, 0, 0, now(), now(), 'x')`, run, c.ID); err != nil {
		t.Fatal(err)
	}

	_, err := e.store.FinishComposeRun(t.Context(), finish(c, run))

	if err == nil {
		t.Fatal("FinishComposeRun succeeded although the run record could not be written")
	}
	after, _ := e.store.GetCampaign(t.Context(), c.ID)
	if after.Version != c.Version || after.Name != c.Name {
		t.Errorf("the draft was saved: %+v", after)
	}
	if _, ok, _ := e.store.LoadConversation(t.Context(), c.ID); ok || e.rows(t, "composer_turns", c.ID) != 0 {
		t.Error("the conversation was written")
	}
	if l := e.lease(t, c.ID); l.RunID == nil || *l.RunID != run {
		t.Errorf("the lease was released although the run did not finish: %+v", l)
	}
}

func TestFinishComposeRun_RejectsABlockThatCannotBeStored(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	bad := []llm.Message{userBlocks(llm.Block{Type: llm.BlockToolUse, ToolUseID: "x", ToolName: "y", Input: json.RawMessage(`{}`)})}

	_, err := e.store.FinishComposeRun(t.Context(), finish(c, run, func(f *store.FinishRun) { f.Conversation.Appended = bad }))

	if err == nil {
		t.Fatal("a tool_use inside a user message was stored")
	}
	if e.rows(t, "composer_runs", c.ID) != 0 {
		t.Error("the run was recorded")
	}
}

func TestResetConversation_DeletesTheTurnsAndTheConversation(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	other := e.createDraft(t, 2)
	for _, id := range []uuid.UUID{c.ID, other.ID} {
		run := e.acquire(t, id)
		if _, err := e.store.FinishComposeRun(t.Context(), finish(domain.Campaign{ID: id, Version: 1}, run)); err != nil {
			t.Fatal(err)
		}
	}

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error { return e.store.ResetConversation(t.Context(), tx, c.ID) })
	if err != nil {
		t.Fatalf("ResetConversation: %v", err)
	}

	if _, ok, _ := e.store.LoadConversation(t.Context(), c.ID); ok || e.rows(t, "composer_turns", c.ID) != 0 {
		t.Error("the conversation survived its reset")
	}
	if _, ok, _ := e.store.LoadConversation(t.Context(), other.ID); !ok || e.rows(t, "composer_turns", other.ID) == 0 {
		t.Error("another campaign's conversation was reset too")
	}
	if e.rows(t, "composer_runs", c.ID) != 1 {
		t.Error("the run history must outlive a reset")
	}
	// Resetting what is not there is fine.
	err = e.store.InTx(t.Context(), func(tx pgx.Tx) error { return e.store.ResetConversation(t.Context(), tx, uuid.New()) })
	if err != nil {
		t.Errorf("ResetConversation of nothing: %v", err)
	}
}

// --- UpdateDraft under a lease ---------------------------------------

func TestUpdateDraft_IsRefusedWhileARunHoldsTheLease(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.acquire(t, c.ID)

	_, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "typed by hand"})

	wantLeaseError(t, err, store.LeaseComposing)
	after, _ := e.store.GetCampaign(t.Context(), c.ID)
	if after.Name != c.Name || after.Version != c.Version {
		t.Errorf("a refused edit changed the draft: %+v", after)
	}
}

func TestUpdateDraft_ALiveLeaseWinsOverAStaleVersion(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.acquire(t, c.ID)

	_, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version+7, domain.Draft{Name: "x"})

	wantLeaseError(t, err, store.LeaseComposing)
}

func TestUpdateDraft_IsAllowedAfterTheLeaseLapsesOrIsFreed(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)

	// Exactly at the deadline the lease is still live: the same boundary as
	// AcquireComposeLease.
	e.clock.Advance(leaseFor)
	if _, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "at the deadline"}); err == nil {
		t.Fatal("an edit at the deadline was accepted")
	}
	e.clock.Advance(time.Second)
	c2, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "after it lapsed"})
	if err != nil {
		t.Fatalf("after the lease lapsed: %v", err)
	}

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, run, func(f *store.FinishRun) { f.EndState, f.Conversation, f.Draft = "failed", nil, nil })); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.UpdateDraft(t.Context(), c.ID, c2.Version, domain.Draft{Name: "after it was freed"}); err != nil {
		t.Errorf("after the lease was freed: %v", err)
	}
}

// claudesDraft is what a finished run leaves as the draft Claude last saw: the
// whole proposal, rule and description included.
func claudesDraft() store.ProposalSnapshot {
	return store.ProposalSnapshot{
		Name: "Sepet %30", SMSBody: "Selam {{first_name}}", EmailSubject: "Merhaba", EmailBody: "Gövde",
		Rule: sampleRule(), RuleDescription: "İstanbul, sepete ekledi",
	}
}

func proposed(snap store.ProposalSnapshot) func(*store.FinishRun) {
	return func(f *store.FinishRun) { f.Conversation.LastProposal = snap }
}

// T15 row 5: the proposal route's data. Nothing is proposed until a run
// proposes.
func TestLastProposal_IsNilUntilClaudeHasProposedSomething(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	got, err := e.store.LastProposal(t.Context(), c.ID)
	if err != nil || got != nil {
		t.Fatalf("before any run: LastProposal = %+v, %v; want nil, nil", got, err)
	}

	// A run that only asks a question leaves the draft as it found it, and the
	// snapshot of an empty draft is not a proposal: a proposal always has a name.
	run := e.acquire(t, c.ID)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, run, func(f *store.FinishRun) {
		f.EndState, f.Draft = "question", nil
		f.Conversation.LastProposal = store.ProposalSnapshot{}
	})); err != nil {
		t.Fatal(err)
	}
	got, err = e.store.LastProposal(t.Context(), c.ID)
	if err != nil || got != nil {
		t.Errorf("after a question about an empty draft: LastProposal = %+v, %v; want nil, nil", got, err)
	}
}

func TestLastProposal_IsWhatTheRunProposedAndStaysSoWhenTheMarketerEditsTheDraft(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, run, proposed(claudesDraft()))); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.LastProposal(t.Context(), c.ID)
	if err != nil {
		t.Fatalf("LastProposal: %v", err)
	}
	if diff := cmp.Diff(ptr(claudesDraft()), got); diff != "" {
		t.Errorf("after the run (-want +got):\n%s", diff)
	}

	// The marketer edits the copy and the rule by hand: the draft moves, and
	// Claude's proposal does not.
	saved, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	other := &segment.Rule{Conditions: []segment.Condition{{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"Ankara"}}}}
	if _, err := e.store.UpdateDraft(t.Context(), c.ID, saved.Version, domain.Draft{
		Name: "Elle yazıldı", Rule: other, RuleDescription: "Ankara", SMSBody: "Elle", EmailSubject: "Elle", EmailBody: "Elle",
	}); err != nil {
		t.Fatalf("UpdateDraft: %v", err)
	}
	got, err = e.store.LastProposal(t.Context(), c.ID)
	if err != nil {
		t.Fatalf("LastProposal: %v", err)
	}
	if diff := cmp.Diff(ptr(claudesDraft()), got); diff != "" {
		t.Errorf("after the marketer's edit (-want +got):\n%s", diff)
	}
}

// A snapshot stored before the rule was kept has the copy and no rule: it is
// still the copy Claude proposed, and the route says the rule is unknown. Such a
// row is also from before last_proposed, so the test makes it one.
func TestLastProposal_ASnapshotStoredWithoutARuleStillGivesItsCopy(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	run := e.acquire(t, c.ID)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, run)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE composer_conversations SET last_proposed = NULL, last_proposal = '{"name":"Sepet %30","sms_body":"Selam","email_subject":"Konu","email_body":"Gövde"}'::jsonb WHERE campaign_id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.LastProposal(t.Context(), c.ID)
	if err != nil {
		t.Fatalf("LastProposal: %v", err)
	}
	if want := (&store.ProposalSnapshot{Name: "Sepet %30", SMSBody: "Selam", EmailSubject: "Konu", EmailBody: "Gövde"}); !cmp.Equal(want, got) {
		t.Errorf("LastProposal = %+v, want the old copy with no rule", got)
	}
}

func TestLastProposal_UnknownCampaignIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	_, err := e.store.LastProposal(t.Context(), uuid.New())

	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// T15 row 6: the run records, newest first, every field, and nothing that
// could hold what was said.
func TestComposeRuns_AreTheRecordsNewestFirst(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	first := e.acquire(t, c.ID)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, first)); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(time.Minute)
	second := e.acquire(t, c.ID)
	later := epoch.Add(time.Minute)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, second, func(f *store.FinishRun) {
		f.Kind, f.EndState, f.FailureCode, f.Conversation, f.Draft = "message", "failed", "llm_unavailable", nil, nil
		f.Turns, f.Repairs, f.Usage = 1, 0, llm.Usage{InputTokens: 50, OutputTokens: 0, CacheReadTokens: 1400, CacheWriteTokens: 0}
		f.StartedAt, f.FinishedAt, f.UserName = later, later.Add(2*time.Second), "Mert D."
	})); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.ComposeRuns(t.Context(), c.ID, store.MaxComposeRuns)
	if err != nil {
		t.Fatalf("ComposeRuns: %v", err)
	}

	want := []store.ComposeRun{
		{Kind: "message", EndState: "failed", FailureCode: "llm_unavailable", Turns: 1, Repairs: 0,
			Usage:     llm.Usage{InputTokens: 50, CacheReadTokens: 1400},
			StartedAt: later, FinishedAt: later.Add(2 * time.Second), UserName: "Mert D."},
		{Kind: "brief", EndState: "proposed", Turns: 3, Repairs: 1,
			Usage:     llm.Usage{InputTokens: 1100, OutputTokens: 900, CacheReadTokens: 2900, CacheWriteTokens: 400},
			StartedAt: epoch, FinishedAt: epoch.Add(8 * time.Second), UserName: "Elif K."},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestComposeRuns_ACampaignThatNeverComposedHasNoneAndAnUnknownOneIsErrNotFound(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	got, err := e.store.ComposeRuns(t.Context(), c.ID, store.MaxComposeRuns)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("ComposeRuns = %v, %v; want an empty, non-nil list", got, err)
	}
	if _, err := e.store.ComposeRuns(t.Context(), uuid.New(), store.MaxComposeRuns); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown campaign: err = %v, want ErrNotFound", err)
	}
}

func TestComposeRuns_StopsAtTheLimitKeepingTheNewest(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	for i := range 3 {
		run := e.acquire(t, c.ID)
		if _, err := e.store.FinishComposeRun(t.Context(), finish(c, run, func(f *store.FinishRun) {
			f.Turns, f.StartedAt, f.FinishedAt = i+1, epoch.Add(time.Duration(i)*time.Minute), epoch.Add(time.Duration(i)*time.Minute+time.Second)
			f.Conversation, f.Draft = nil, nil
			f.EndState = "canceled"
		})); err != nil {
			t.Fatal(err)
		}
	}

	got, err := e.store.ComposeRuns(t.Context(), c.ID, 2)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 || got[0].Turns != 3 || got[1].Turns != 2 {
		t.Errorf("turns of the runs = %v, want the two newest, 3 then 2", got)
	}
}
