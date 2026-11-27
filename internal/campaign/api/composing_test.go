package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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

// The editor and the approve button are disabled while Claude writes, so a
// refusal during a run is "wait", not "reload": it has its own code, the one
// the compose route answers with, and the detail says why.
func TestComposing_APatchOrAnApproveDuringARunIs409Composing(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.startRun(c.ID)
	// What the real approval service returns while a run holds the draft.
	f.approver.script(func(approveCall) (domain.Campaign, error) {
		return domain.Campaign{}, fmt.Errorf("approve: %w", &store.LeaseError{Reason: store.LeaseComposing})
	})

	approve := f.do(http.MethodPost, "/v1/campaigns/"+c.ID.String()+"/approve", map[string]any{"version": c.Version})
	patch := f.do(http.MethodPatch, "/v1/campaigns/"+c.ID.String(), map[string]any{"version": c.Version, "name": "renamed"})

	for name, rec := range map[string]*httptest.ResponseRecorder{"approve": approve, "patch": patch} {
		p := wantProblem(t, rec, http.StatusConflict, "composing")
		if want := "Claude is drafting this campaign right now"; p.Detail != want {
			t.Errorf("%s detail = %q, want %q", name, p.Detail, want)
		}
	}
	if got := f.campaign(c.ID); got.Name != c.Name || got.Version != c.Version {
		t.Errorf("a refused edit changed the campaign: %+v", got)
	}
}

// Only a live lease is "composing". The other refusals keep the code that tells
// the marketer to reload: a stale version, a campaign that is no longer a draft
// and the other reasons a lease can be refused.
func TestComposing_OtherConflictsKeepTheConflictCode(t *testing.T) {
	for _, reason := range []string{store.LeaseNotDraft, store.LeaseRunLimit, store.LeaseLost} {
		t.Run("approve, lease reason "+reason, func(t *testing.T) {
			f := newFixture(t)
			c := f.seed(1, nil)
			f.approver.script(func(approveCall) (domain.Campaign, error) {
				return domain.Campaign{}, fmt.Errorf("approve: %w", &store.LeaseError{Reason: reason})
			})

			rec := f.do(http.MethodPost, "/v1/campaigns/"+c.ID.String()+"/approve", map[string]any{"version": c.Version})

			wantProblem(t, rec, http.StatusConflict, "conflict")
		})
	}

	t.Run("patch with a stale version while a run holds the draft", func(t *testing.T) {
		f := newFixture(t)
		c := f.seed(1, nil)
		f.startRun(c.ID)

		rec := f.do(http.MethodPatch, "/v1/campaigns/"+c.ID.String(), map[string]any{"version": c.Version + 1, "name": "renamed"})

		wantProblem(t, rec, http.StatusConflict, "conflict")
	})

	t.Run("patch once the lease has lapsed", func(t *testing.T) {
		f := newFixture(t)
		c := f.seed(1, nil)
		until := f.startRun(c.ID)
		// A millisecond, not a nanosecond: the database compares at microseconds.
		f.env.Clock.Set(until.Add(time.Millisecond))

		rec := f.do(http.MethodPatch, "/v1/campaigns/"+c.ID.String(), map[string]any{"version": c.Version, "name": "renamed"})

		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH after the lease lapsed = %d: %s", rec.Code, rec.Body)
		}
	})
}
