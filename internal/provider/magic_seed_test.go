package provider_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/crm/seed"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// The SMS magic numbers live under +90500 so the crm seed can never produce
// one by accident. The seed writes every phone as "+90555" followed by seven
// digits (internal/crm/seed: fmt.Sprintf("+90555%07d", ...)), which covers
// numbers ending 0000 and 0001 about once in ten thousand customers: 1 in a
// 5,000-customer population, 10 in 100,000. If the seed ever moves into the
// +90500 range, or the magic prefix changes, this test fails before a load
// test starts failing customers it never meant to.
func TestSeedGeneratedNumbersAreNeverMagic(t *testing.T) {
	var ending0000, ending0001 []string
	for c := range seed.Generate(seed.Options{Customers: 100000, Seed: 42, Now: time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)}) {
		if !strings.HasPrefix(c.Phone, "+90555") {
			t.Fatalf("seed phone %q is not under +90555: the reserved +90500 prefix no longer keeps the two apart", c.Phone)
		}
		switch {
		case strings.HasSuffix(c.Phone, "0000"):
			ending0000 = append(ending0000, c.Phone)
		case strings.HasSuffix(c.Phone, "0001"):
			ending0001 = append(ending0001, c.Phone)
		}
	}
	if len(ending0000) == 0 || len(ending0001) == 0 {
		t.Fatalf("the seed produced %d numbers ending 0000 and %d ending 0001: the test needs both to mean anything", len(ending0000), len(ending0001))
	}

	planner := provider.Planner{Seed: 1, MinDelay: time.Second, MaxDelay: time.Second, UndeliveredRate: 0, Magic: true}
	f := newMockService(t, contract.ChannelSMS, mockSetup{})
	for i, phone := range append(ending0000, ending0001...) {
		if plan := planner.Plan(contract.ChannelSMS, fmt.Sprintf("k%d", i), phone); plan.Status != contract.StatusDelivered {
			t.Errorf("seed number %s is planned %+v, want an ordinary delivery", phone, plan)
		}
		res, err := f.svc.Send(t.Context(), fmt.Sprintf("k%d", i), contract.SendRequest{To: phone, Body: "Merhaba"})
		if err != nil || res.Replayed {
			t.Errorf("sending to seed number %s = %+v, %v; want a normal acceptance", phone, res, err)
		}
	}
	if got := f.metric("provider_magic_total", map[string]string{"kind": "invalid_recipient"}) +
		f.metric("provider_magic_total", map[string]string{"kind": "undeliverable"}); got != 0 {
		t.Errorf("provider_magic_total = %v for seed numbers, want 0", got)
	}
}
