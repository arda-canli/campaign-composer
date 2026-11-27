package api_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// Row 4 (API half): the UI disables the editor and the approve button while
// Claude is writing, so every campaign the API returns says whether a compose
// run holds it, on the API's clock.

func (f *fixture) startRun(id uuid.UUID) time.Time {
	f.t.Helper()
	until := f.env.Clock.Now().Add(45 * time.Second)
	if err := f.env.Store.AcquireComposeLease(f.t.Context(), id, uuid.New(), until); err != nil {
		f.t.Fatalf("AcquireComposeLease: %v", err)
	}
	return until
}

func (f *fixture) composing(id uuid.UUID) bool {
	f.t.Helper()
	rec := f.do(http.MethodGet, "/v1/campaigns/"+id.String(), nil)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("GET campaign = %d: %s", rec.Code, rec.Body)
	}
	return decode[campaignJSON](f.t, rec).Composing
}

func TestComposing_ACampaignIsComposingWhileARunHoldsItsLease(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)

	if f.composing(c.ID) {
		t.Fatal("composing = true for a draft nobody is composing")
	}
	until := f.startRun(c.ID)
	if !f.composing(c.ID) {
		t.Error("composing = false while a run holds the lease")
	}

	// The lease is live up to and including its deadline, like the store's
	// refusal of an edit, so the flag never says "free" while an edit is
	// still refused.
	f.env.Clock.Set(until)
	if !f.composing(c.ID) {
		t.Error("composing = false at the lease's deadline, where an edit is still refused")
	}
	f.env.Clock.Set(until.Add(time.Nanosecond))
	if f.composing(c.ID) {
		t.Error("composing = true after the lease lapsed (a crashed run must not freeze the draft)")
	}
}

func TestComposing_TheListSaysWhichCampaignsAreBeingComposed(t *testing.T) {
	f := newFixture(t)
	busy, idle := f.seed(1, nil), f.seed(2, nil)
	f.startRun(busy.ID)

	got := decode[listJSON](t, f.do(http.MethodGet, "/v1/campaigns", nil))

	flags := map[string]bool{}
	for _, c := range got.Campaigns {
		flags[c.ID] = c.Composing
	}
	if !flags[busy.ID.String()] || flags[idle.ID.String()] {
		t.Errorf("composing flags = %v, want only %s", flags, busy.ID)
	}
}

func TestComposing_APatchOrAnApproveDuringARunIs409(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.startRun(c.ID)
	// What the real approval service returns while a run holds the draft.
	f.approver.script(func(approveCall) (domain.Campaign, error) {
		return domain.Campaign{}, fmt.Errorf("approve: %w", &store.LeaseError{Reason: store.LeaseComposing})
	})

	approve := f.do(http.MethodPost, "/v1/campaigns/"+c.ID.String()+"/approve", map[string]any{"version": c.Version})
	patch := f.do(http.MethodPatch, "/v1/campaigns/"+c.ID.String(), map[string]any{"version": c.Version, "name": "renamed"})

	wantProblem(t, approve, http.StatusConflict, "conflict")
	wantProblem(t, patch, http.StatusConflict, "conflict")
	if got := f.campaign(c.ID); got.Name != c.Name || got.Version != c.Version {
		t.Errorf("a refused edit changed the campaign: %+v", got)
	}
}
