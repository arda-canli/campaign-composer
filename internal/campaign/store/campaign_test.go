package store_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func ptr[T any](v T) *T { return &v }

func sampleRule() *segment.Rule {
	days := 30
	return &segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: &days},
	}}
}

func sampleAudience() *domain.Audience {
	// 65 is above the bound sms + email - total (60): the audience holds people
	// with no consent, so the overlap is stored as counted.
	return &domain.Audience{Total: 120, SMS: 80, Email: 100, Both: ptr(65), MaxFirstNameLen: domain.ChannelInts{SMS: 11, Email: 14}}
}

func TestCreateCampaign_RoundTripsEveryField(t *testing.T) {
	e := newEnv(t)
	in := domain.Campaign{
		ID:              seqID(1),
		Name:            "Cart reminder",
		Brief:           "remind Istanbul cart abandoners",
		Rule:            sampleRule(),
		RuleDescription: "Istanbul customers who added to cart in 30 days",
		SMSBody:         "Hi {{first_name}}, 30% off!",
		EmailSubject:    "Your cart misses you",
		EmailBody:       "Hello {{first_name}}",
		Audience:        sampleAudience(),
	}

	if err := e.store.CreateCampaign(t.Context(), in); err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}
	got, err := e.store.GetCampaign(t.Context(), in.ID)
	if err != nil {
		t.Fatalf("GetCampaign: %v", err)
	}

	want := in
	want.Status = domain.StatusDraft
	want.Version = 1
	want.MaterializeCursor = json.RawMessage(`{}`)
	want.CreatedAt, want.UpdatedAt = epoch, epoch
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("campaign mismatch (-want +got):\n%s", diff)
	}
}

func TestCreateCampaign_MinimalDraftHasNoOptionalFields(t *testing.T) {
	e := newEnv(t)

	got := e.createDraft(t, 1)

	if got.Rule != nil || got.Audience != nil || got.ApprovedAt != nil || got.MaterializedAt != nil || got.CompletedAt != nil {
		t.Errorf("optional fields should be nil: %+v", got)
	}
	if got.SMSBody != "" || got.EmailSubject != "" || got.EmailBody != "" || got.RuleDescription != "" || got.ApprovedBy != "" || got.FailureReason != "" {
		t.Errorf("optional text should be empty: %+v", got)
	}
	if got.Status != domain.StatusDraft || got.Version != 1 {
		t.Errorf("status/version = %s/%d, want draft/1", got.Status, got.Version)
	}
}

func TestCreateCampaign_DuplicateAndNonDraftAreRejected(t *testing.T) {
	e := newEnv(t)
	e.createDraft(t, 1)

	if err := e.store.CreateCampaign(t.Context(), domain.Campaign{ID: seqID(1), Name: "n", Brief: "b"}); err == nil {
		t.Error("a duplicate id was accepted")
	}
	err := e.store.CreateCampaign(t.Context(), domain.Campaign{ID: seqID(2), Name: "n", Brief: "b", Status: domain.StatusSending})
	if err == nil {
		t.Error("a campaign can only be created as a draft")
	}
}

func TestGetCampaign_UnknownIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	_, err := e.store.GetCampaign(t.Context(), uuid.New())

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestListCampaigns_PagesNewestFirstByKeyset(t *testing.T) {
	e := newEnv(t)
	for n := 1; n <= 5; n++ {
		e.createDraft(t, n)
	}

	page1, err := e.store.ListCampaigns(t.Context(), 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	last := page1[len(page1)-1].ID
	page2, err := e.store.ListCampaigns(t.Context(), 2, &last)
	if err != nil {
		t.Fatal(err)
	}
	last = page2[len(page2)-1].ID
	page3, err := e.store.ListCampaigns(t.Context(), 2, &last)
	if err != nil {
		t.Fatal(err)
	}

	var got []uuid.UUID
	for _, page := range [][]domain.CampaignSummary{page1, page2, page3} {
		for _, c := range page {
			got = append(got, c.ID)
		}
	}
	want := []uuid.UUID{seqID(5), seqID(4), seqID(3), seqID(2), seqID(1)}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("listing order (-want +got):\n%s", diff)
	}
	if len(page1) != 2 || len(page2) != 2 || len(page3) != 1 {
		t.Errorf("page sizes = %d, %d, %d; want 2, 2, 1", len(page1), len(page2), len(page3))
	}
}

func TestListCampaigns_SummaryCarriesTheListFields(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if _, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "renamed", Audience: sampleAudience()}); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.ListCampaigns(t.Context(), 10, nil)
	if err != nil {
		t.Fatal(err)
	}

	want := []domain.CampaignSummary{{ID: c.ID, Name: "renamed", Status: domain.StatusDraft, Audience: sampleAudience(), Channels: []domain.Channel{}, CreatedAt: epoch, UpdatedAt: epoch}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("summary (-want +got):\n%s", diff)
	}
}

// T14 row 1: the list says why a campaign failed, which channels it uses and
// whether it has a rule, which the screens had been guessing from other fields.
func TestListCampaigns_SummaryCarriesTheFailureTheChannelsAndWhetherThereIsARule(t *testing.T) {
	e := newEnv(t)
	noRule := e.createDraft(t, 1)

	smsOnly := e.createDraft(t, 2)
	if _, err := e.store.UpdateDraft(t.Context(), smsOnly.ID, smsOnly.Version,
		domain.Draft{Name: "sms only", Rule: sampleRule(), SMSBody: "Hi {{first_name}}"}); err != nil {
		t.Fatal(err)
	}

	failed := e.createDraft(t, 3)
	if _, err := e.store.UpdateDraft(t.Context(), failed.ID, failed.Version,
		domain.Draft{Name: "failed", Rule: sampleRule(), EmailSubject: "Subject", EmailBody: "Body"}); err != nil {
		t.Fatal(err)
	}
	reason := "audience could not be materialised"
	e.transition(t, failed.ID, domain.CampaignPatch{FailureReason: &reason}, domain.StatusApproving, domain.StatusFailed)

	done := e.createDraft(t, 4)
	if _, err := e.store.UpdateDraft(t.Context(), done.ID, done.Version,
		domain.Draft{Name: "done", Rule: sampleRule(), SMSBody: "Hi", EmailSubject: "Subject", EmailBody: "Body"}); err != nil {
		t.Fatal(err)
	}
	e.transition(t, done.ID, domain.CampaignPatch{}, domain.StatusApproving, domain.StatusSending, domain.StatusCompleted)

	got, err := e.store.ListCampaigns(t.Context(), 10, nil)
	if err != nil {
		t.Fatal(err)
	}

	type facts struct {
		ID      uuid.UUID
		Status  domain.CampaignStatus
		Failure string
		Chans   []domain.Channel
		HasRule bool
	}
	var have []facts
	for _, c := range got {
		have = append(have, facts{c.ID, c.Status, c.FailureReason, c.Channels, c.HasRule})
	}
	want := []facts{
		{done.ID, domain.StatusCompleted, "", []domain.Channel{domain.ChannelSMS, domain.ChannelEmail}, true},
		{failed.ID, domain.StatusFailed, reason, []domain.Channel{domain.ChannelEmail}, true},
		{smsOnly.ID, domain.StatusDraft, "", []domain.Channel{domain.ChannelSMS}, true},
		{noRule.ID, domain.StatusDraft, "", []domain.Channel{}, false},
	}
	if diff := cmp.Diff(want, have); diff != "" {
		t.Errorf("failure, channels and rule per campaign, newest first (-want +got):\n%s", diff)
	}
}

// A channel is on when its copy has text, and the API decides that with
// strings.TrimSpace on the detail view. The list decides it in SQL, so the two
// must agree on what counts as blank, including the Unicode spaces a plain
// btrim would keep.
func TestListCampaigns_AChannelIsOnExactlyWhenItsCopyHasTextByGosTrimSpace(t *testing.T) {
	copies := []string{
		"Merhaba", "  Merhaba  ", " ", "\t\r\n", "\v\f",
		"\u00a0", "\u0085", "\u1680", "\u2003", "\u2028", "\u202f", "\u205f", "\u3000",
		// Not White_Space for Go, so text: a zero-width space and a BOM.
		"\u200b", "\ufeff",
	}
	e := newEnv(t)
	var drafts []domain.Campaign
	for i, text := range copies {
		c := e.createDraft(t, i+1)
		if _, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "n", SMSBody: text}); err != nil {
			t.Fatal(err)
		}
		drafts = append(drafts, c)
	}

	got, err := e.store.ListCampaigns(t.Context(), len(copies), nil)
	if err != nil {
		t.Fatal(err)
	}

	byID := map[uuid.UUID]domain.CampaignSummary{}
	for _, c := range got {
		byID[c.ID] = c
	}
	for i, text := range copies {
		want := []domain.Channel{}
		if strings.TrimSpace(text) != "" {
			want = []domain.Channel{domain.ChannelSMS}
		}
		if diff := cmp.Diff(want, byID[drafts[i].ID].Channels); diff != "" {
			t.Errorf("channels for sms copy %q (-want +got):\n%s", text, diff)
		}
	}
}

// The list is read for every page of the campaigns screen, so it must not
// carry the copy: the booleans are worked out in SQL and the texts, the brief
// and the rule stay in the table. The columns of the answer are what the
// client receives, so they are what this pins.
func TestListCampaigns_TheStatementReturnsNoCopyBriefOrRule(t *testing.T) {
	e := newEnv(t)
	for _, before := range []bool{false, true} {
		args := []any{10}
		if before {
			args = append(args, seqID(9))
		}

		rows, err := e.pool.Query(t.Context(), store.ListCampaignsQuery(before), args...)
		if err != nil {
			t.Fatal(err)
		}
		var cols []string
		for _, f := range rows.FieldDescriptions() {
			cols = append(cols, f.Name)
		}
		rows.Close()

		want := []string{"id", "name", "status", "audience", "compose_lease_until", "failure_reason", "send_at", "has_rule", "has_sms", "has_email", "created_at", "updated_at"}
		if diff := cmp.Diff(want, cols); diff != "" {
			t.Errorf("columns of the list statement (before cursor %v) (-want +got):\n%s", before, diff)
		}
	}
}

func TestListCampaigns_LimitIsBounded(t *testing.T) {
	e := newEnv(t)
	for n := 1; n <= 3; n++ {
		e.createDraft(t, n)
	}

	for _, limit := range []int{0, -5, 1_000_000} {
		got, err := e.store.ListCampaigns(t.Context(), limit, nil)
		if err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
		if len(got) != 3 {
			t.Errorf("limit %d returned %d campaigns, want all 3 (default or capped limit)", limit, len(got))
		}
	}
}

func TestUpdateDraft_ReplacesTheDraftAndBumpsTheVersion(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.clock.Advance(time.Minute)
	d := domain.Draft{
		Name: "Renamed", Rule: sampleRule(), RuleDescription: "desc", SMSBody: "sms",
		EmailSubject: "subject", EmailBody: "body", Audience: sampleAudience(),
	}

	got, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, d)
	if err != nil {
		t.Fatalf("UpdateDraft: %v", err)
	}

	want := c
	want.Name, want.Rule, want.RuleDescription, want.SMSBody = d.Name, d.Rule, d.RuleDescription, d.SMSBody
	want.EmailSubject, want.EmailBody, want.Audience = d.EmailSubject, d.EmailBody, d.Audience
	want.Version, want.UpdatedAt = 2, epoch.Add(time.Minute)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("returned campaign (-want +got):\n%s", diff)
	}
	stored, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(got, stored); diff != "" {
		t.Errorf("stored differs from returned (-returned +stored):\n%s", diff)
	}
}

func TestUpdateDraft_ClearsFieldsLeftEmpty(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	c2, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "n", SMSBody: "sms", Rule: sampleRule()})
	if err != nil {
		t.Fatal(err)
	}

	got, err := e.store.UpdateDraft(t.Context(), c.ID, c2.Version, domain.Draft{Name: "n"})

	if err != nil {
		t.Fatal(err)
	}
	if got.SMSBody != "" || got.Rule != nil {
		t.Errorf("a replaced draft must not keep old values: %+v", got)
	}
}

func TestUpdateDraft_StaleVersionIsErrConflict(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if _, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "first"}); err != nil {
		t.Fatal(err)
	}

	_, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "second, from a stale copy"})

	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.Name != "first" {
		t.Errorf("the stale write went through: name = %q", got.Name)
	}
}

func TestUpdateDraft_OnlyDraftsAreEditable(t *testing.T) {
	for _, status := range []domain.CampaignStatus{domain.StatusApproving, domain.StatusSending, domain.StatusCompleted, domain.StatusFailed} {
		t.Run(string(status), func(t *testing.T) {
			e := newEnv(t)
			c := e.createDraft(t, 1)
			if _, err := e.pool.Exec(t.Context(), "UPDATE campaigns SET status = $2 WHERE id = $1", c.ID, string(status)); err != nil {
				t.Fatal(err)
			}

			_, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "edited"})

			if !errors.Is(err, store.ErrConflict) {
				t.Fatalf("err = %v, want ErrConflict", err)
			}
		})
	}
}

func TestUpdateDraft_UnknownCampaignIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	_, err := e.store.UpdateDraft(t.Context(), uuid.New(), 1, domain.Draft{Name: "x"})

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestUpdateDraft_ConcurrentEditsOneWins(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	const editors = 8
	errs := make([]error, editors)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range editors {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "editor"})
		}()
	}
	close(start)
	wg.Wait()

	var won, conflicts int
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, store.ErrConflict):
			conflicts++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if won != 1 || conflicts != editors-1 {
		t.Errorf("won = %d, conflicts = %d; want 1 and %d", won, conflicts, editors-1)
	}
}

func TestTransitionCampaign_AppliesThePatchAndBumpsTheVersion(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.clock.Advance(time.Hour)
	approvedAt := epoch.Add(time.Hour)
	patch := domain.CampaignPatch{
		ApprovedBy: ptr("marketer@example.com"), ApprovedAt: &approvedAt, Audience: sampleAudience(),
		MaterializeCursor: json.RawMessage(`{"sms":"abc"}`),
	}

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, patch)
	})
	if err != nil {
		t.Fatalf("TransitionCampaign: %v", err)
	}

	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	want := c
	want.Status, want.Version, want.UpdatedAt = domain.StatusApproving, 2, approvedAt
	want.ApprovedBy, want.ApprovedAt, want.Audience = "marketer@example.com", &approvedAt, sampleAudience()
	want.MaterializeCursor = json.RawMessage(`{"sms": "abc"}`) // jsonb normalises spacing
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("campaign (-want +got):\n%s", diff)
	}
}

func TestTransitionCampaign_EmptyPatchLeavesOtherFieldsAlone(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	c, _ = e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "keep me", Audience: sampleAudience()})

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})

	if err != nil {
		t.Fatal(err)
	}
	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.Name != "keep me" || got.Audience == nil || got.ApprovedAt != nil {
		t.Errorf("an empty patch changed other fields: %+v", got)
	}
}

func TestTransitionCampaign_TerminalFieldsAreSetByTheirTransitions(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	now := epoch
	steps := []struct {
		from, to domain.CampaignStatus
		patch    domain.CampaignPatch
	}{
		{domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{}},
		{domain.StatusApproving, domain.StatusSending, domain.CampaignPatch{MaterializedAt: &now}},
		{domain.StatusSending, domain.StatusCompleted, domain.CampaignPatch{CompletedAt: &now}},
	}
	for _, s := range steps {
		err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			return e.store.TransitionCampaign(t.Context(), tx, c.ID, s.from, s.to, s.patch)
		})
		if err != nil {
			t.Fatalf("%s -> %s: %v", s.from, s.to, err)
		}
	}

	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.Status != domain.StatusCompleted || got.MaterializedAt == nil || got.CompletedAt == nil || got.Version != 4 {
		t.Errorf("campaign = %+v, want completed with both timestamps and version 4", got)
	}

	f := e.createDraft(t, 2)
	for _, s := range []struct{ from, to domain.CampaignStatus }{{domain.StatusDraft, domain.StatusApproving}, {domain.StatusApproving, domain.StatusFailed}} {
		patch := domain.CampaignPatch{}
		if s.to == domain.StatusFailed {
			patch.FailureReason = ptr("crm rejected the rule")
		}
		err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			return e.store.TransitionCampaign(t.Context(), tx, f.ID, s.from, s.to, patch)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	failed, _ := e.store.GetCampaign(t.Context(), f.ID)
	if failed.Status != domain.StatusFailed || failed.FailureReason != "crm rejected the rule" {
		t.Errorf("failed campaign = %+v", failed)
	}
}

func TestTransitionCampaign_IsGuardedByTheCurrentStatus(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	// The campaign is a draft, so a caller that believes it is approving
	// (and wants sending) must be refused, not applied.
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusApproving, domain.StatusSending, domain.CampaignPatch{})
	})

	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.Status != domain.StatusDraft || got.Version != 1 {
		t.Errorf("a refused transition changed the campaign: %+v", got)
	}
}

func TestTransitionCampaign_ForbiddenEdgeNeverReachesTheDatabase(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusCompleted, domain.CampaignPatch{})
	})

	if !errors.Is(err, store.ErrInvalidTransition) {
		t.Fatalf("err = %v, want ErrInvalidTransition", err)
	}
}

func TestTransitionCampaign_UnknownCampaignIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, uuid.New(), domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestTransitionCampaign_RollsBackWithItsTransaction(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	boom := errors.New("boom")

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if err := e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{}); err != nil {
			return err
		}
		return boom
	})

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.Status != domain.StatusDraft {
		t.Errorf("status = %s, want draft: the transition must roll back with its transaction", got.Status)
	}
}

func TestTransitionCampaign_ConcurrentApprovalsOneWins(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	const approvers = 5
	errs := make([]error, approvers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range approvers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
				return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
			})
		}()
	}
	close(start)
	wg.Wait()

	var won, conflicts int
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, store.ErrConflict):
			conflicts++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if won != 1 || conflicts != approvers-1 {
		t.Errorf("won = %d, conflicts = %d; want 1 and %d", won, conflicts, approvers-1)
	}
}

func TestInTx(t *testing.T) {
	boom := errors.New("boom")
	insert := func(id uuid.UUID) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), `INSERT INTO campaigns (id, name, brief, status, created_at, updated_at) VALUES ($1, 'n', 'b', 'draft', now(), now())`, id)
			return err
		}
	}
	exists := func(e env, id uuid.UUID) bool {
		var n int
		if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM campaigns WHERE id = $1", id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}

	t.Run("commits when fn succeeds", func(t *testing.T) {
		e := newEnv(t)
		id := uuid.New()
		if err := e.store.InTx(t.Context(), insert(id)); err != nil {
			t.Fatal(err)
		}
		if !exists(e, id) {
			t.Error("the row was not committed")
		}
	})

	t.Run("rolls back and returns the error when fn fails", func(t *testing.T) {
		e := newEnv(t)
		id := uuid.New()
		err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			if err := insert(id)(tx); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
		if exists(e, id) {
			t.Error("the row survived a failed transaction")
		}
	})

	t.Run("rolls back and re-panics when fn panics", func(t *testing.T) {
		e := newEnv(t)
		id := uuid.New()
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Error("the panic was swallowed")
				}
			}()
			_ = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
				if err := insert(id)(tx); err != nil {
					return err
				}
				panic("kaboom")
			})
		}()
		if exists(e, id) {
			t.Error("the row survived a panicking transaction")
		}
		// The connection must be back in the pool, usable and idle.
		if err := e.pool.Ping(t.Context()); err != nil {
			t.Errorf("pool unusable after a panic: %v", err)
		}
	})
}
