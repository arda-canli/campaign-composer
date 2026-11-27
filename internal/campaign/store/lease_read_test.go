package store_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// The API tells the marketer a draft is being composed, and approval refuses
// while it is, so every read of a campaign must carry the lease.

func TestGetCampaign_CarriesTheComposeLease(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if c.ComposeLeaseUntil != nil {
		t.Fatalf("a draft nobody composed has a lease until %s", c.ComposeLeaseUntil)
	}
	run := e.acquire(t, c.ID)

	got, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	want := e.clock.Now().Add(leaseFor)
	if got.ComposeLeaseUntil == nil || !got.ComposeLeaseUntil.Equal(want) {
		t.Fatalf("ComposeLeaseUntil = %v, want %s", got.ComposeLeaseUntil, want)
	}
	if got.ComposeLeaseUntil.Location() != time.UTC {
		t.Errorf("ComposeLeaseUntil is in %s, want UTC like every other time of a campaign", got.ComposeLeaseUntil.Location())
	}

	if err := e.store.ReleaseComposeLease(t.Context(), c.ID, run); err != nil {
		t.Fatal(err)
	}
	if got, err = e.store.GetCampaign(t.Context(), c.ID); err != nil || got.ComposeLeaseUntil != nil {
		t.Errorf("after the lease was given back: %v (err %v), want nil", got.ComposeLeaseUntil, err)
	}
}

func TestGetCampaignForUpdate_CarriesTheComposeLease(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.acquire(t, c.ID)

	var got domain.Campaign
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		var err error
		got, err = e.store.GetCampaignForUpdate(t.Context(), tx, c.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	if want := e.clock.Now().Add(leaseFor); got.ComposeLeaseUntil == nil || !got.ComposeLeaseUntil.Equal(want) {
		t.Errorf("ComposeLeaseUntil = %v, want %s: approval decides on this read", got.ComposeLeaseUntil, want)
	}
}

func TestListCampaigns_SummariesCarryTheComposeLease(t *testing.T) {
	e := newEnv(t)
	composing := e.createDraft(t, 1)
	idle := e.createDraft(t, 2)
	e.acquire(t, composing.ID)

	got, err := e.store.ListCampaigns(t.Context(), 10, nil)
	if err != nil {
		t.Fatal(err)
	}

	until := map[uuid.UUID]*time.Time{}
	for _, s := range got {
		until[s.ID] = s.ComposeLeaseUntil
	}
	if want := e.clock.Now().Add(leaseFor); until[composing.ID] == nil || !until[composing.ID].Equal(want) {
		t.Errorf("the composing campaign's summary has lease %v, want %s", until[composing.ID], want)
	}
	if until[idle.ID] != nil {
		t.Errorf("the idle campaign's summary has lease %v, want nil", until[idle.ID])
	}
}
