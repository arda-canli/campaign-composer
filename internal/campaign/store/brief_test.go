package store_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// T16 row 9, in the store: the brief is the marketer's until Claude has drafted
// from it.
func TestUpdateDraft_TheBriefChangesBeforeAnyConversation(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	brief := "a new brief"

	got, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "campaign", Brief: &brief})

	if err != nil {
		t.Fatal(err)
	}
	if got.Brief != brief || got.Version != c.Version+1 {
		t.Errorf("brief = %q, version = %d; want the new brief and the next version", got.Brief, got.Version)
	}
}

func TestUpdateDraft_WithoutABriefTheBriefIsLeftAlone(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	got, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "renamed"})

	if err != nil || got.Brief != c.Brief {
		t.Errorf("brief = %q, %v; want %q unchanged", got.Brief, err, c.Brief)
	}
}

// Once Claude has a conversation, the brief is part of what it answered, and
// changing it would leave the proposal describing a brief that is not there.
func TestUpdateDraft_TheBriefIsLockedOnceThereIsAConversation(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), claudeAsks("Hangi gün?", claudesDraft()))); err != nil {
		t.Fatal(err)
	}
	cur, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	brief := "a new brief"

	_, err = e.store.UpdateDraft(t.Context(), c.ID, cur.Version, domain.Draft{Name: "renamed", Brief: &brief})

	if !errors.Is(err, store.ErrBriefLocked) || !errors.Is(err, store.ErrConflict) {
		t.Fatalf("err = %v, want ErrBriefLocked, which is a conflict", err)
	}
	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.Brief != c.Brief || got.Name != cur.Name || got.Version != cur.Version {
		t.Errorf("campaign = %q / %q at version %d; want nothing applied", got.Brief, got.Name, got.Version)
	}
	// The same edit without the brief is fine: only the brief is locked.
	if _, err := e.store.UpdateDraft(t.Context(), c.ID, cur.Version, domain.Draft{Name: "renamed"}); err != nil {
		t.Errorf("an edit that leaves the brief alone: %v", err)
	}
}

// A run that failed before anything was said leaves no conversation, so the
// brief is still the marketer's.
func TestUpdateDraft_TheBriefStaysEditableAfterAFailedFirstRun(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	failed := func(f *store.FinishRun) { f.EndState, f.Conversation, f.Draft = "failed", nil, nil }
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), failed)); err != nil {
		t.Fatal(err)
	}
	brief := "a new brief"

	if _, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: c.Name, Brief: &brief}); err != nil {
		t.Errorf("UpdateDraft after a failed first run: %v", err)
	}
}

// A run in flight is the more specific answer.
func TestUpdateDraft_AnEditedBriefWhileARunHoldsTheCampaignIsRefusedForTheRun(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.acquire(t, c.ID)
	brief := "a new brief"

	_, err := e.store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: c.Name, Brief: &brief})

	wantLeaseError(t, err, store.LeaseComposing)
}

func TestHasConversation(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	has := func(id uuid.UUID, want bool) {
		t.Helper()
		got, err := e.store.HasConversation(t.Context(), id)
		if err != nil || got != want {
			t.Errorf("HasConversation = %v, %v; want %v", got, err, want)
		}
	}
	has(c.ID, false)
	has(uuid.New(), false)

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID))); err != nil {
		t.Fatal(err)
	}

	has(c.ID, true)
}
