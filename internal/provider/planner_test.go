package provider_test

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

func defaultPlanner(seed uint64) provider.Planner {
	return provider.Planner{Seed: seed, MinDelay: 300 * time.Millisecond, MaxDelay: 3 * time.Second, UndeliveredRate: 0.01}
}

func TestPlannerIsAPureFunctionOfSeedChannelAndKey(t *testing.T) {
	p := defaultPlanner(7)
	for i := range 200 {
		key := fmt.Sprintf("key-%d", i)
		first := p.Plan(contract.ChannelSMS, key, "+905551234567")
		// Another recipient must not change the fate: the plan is a function
		// of the key, so a replay or a different process agrees.
		if got := p.Plan(contract.ChannelSMS, key, "+905550000000"); got != first {
			t.Fatalf("Plan(%q) = %+v, then %+v for the same inputs", key, first, got)
		}
		if got := defaultPlanner(7).Plan(contract.ChannelSMS, key, ""); got != first {
			t.Fatalf("a second Planner with the same seed disagrees on %q: %+v vs %+v", key, got, first)
		}
	}
}

func TestPlannerHitsTheConfiguredRateAndDelayRange(t *testing.T) {
	const n = 20000
	p := defaultPlanner(1)
	var undelivered int
	for i := range n {
		plan := p.Plan(contract.ChannelSMS, fmt.Sprintf("camp-1:cust-%06d:sms", i), "")
		if plan.Delay < p.MinDelay || plan.Delay > p.MaxDelay {
			t.Fatalf("delay %v is outside [%v, %v]", plan.Delay, p.MinDelay, p.MaxDelay)
		}
		switch plan.Status {
		case contract.StatusUndelivered:
			undelivered++
		case contract.StatusDelivered:
		default:
			t.Fatalf("status = %q", plan.Status)
		}
	}
	share := float64(undelivered) / n
	if math.Abs(share-p.UndeliveredRate) > 0.003 {
		t.Errorf("undelivered share = %.4f, want %.2f within 0.003", share, p.UndeliveredRate)
	}
}

func TestPlannerSeedChangesOutcomes(t *testing.T) {
	a, b := defaultPlanner(1), defaultPlanner(2)
	a.UndeliveredRate, b.UndeliveredRate = 0.5, 0.5

	var statusDiffers, delayDiffers bool
	for i := range 500 {
		key := fmt.Sprintf("key-%d", i)
		pa, pb := a.Plan(contract.ChannelEmail, key, ""), b.Plan(contract.ChannelEmail, key, "")
		statusDiffers = statusDiffers || pa.Status != pb.Status
		delayDiffers = delayDiffers || pa.Delay != pb.Delay
	}
	if !statusDiffers || !delayDiffers {
		t.Errorf("a different seed must change outcomes: status differs=%v delay differs=%v", statusDiffers, delayDiffers)
	}
}

func TestPlannerChannelIsPartOfTheKey(t *testing.T) {
	p := defaultPlanner(1)
	p.UndeliveredRate = 0.5
	var differs bool
	for i := range 200 {
		key := fmt.Sprintf("key-%d", i)
		differs = differs || p.Plan(contract.ChannelSMS, key, "") != p.Plan(contract.ChannelEmail, key, "")
	}
	if !differs {
		t.Error("sms and email planned every shared key identically")
	}
}

func TestPlannerUndeliveredCodesMimicTheRealProviders(t *testing.T) {
	p := defaultPlanner(3)
	p.UndeliveredRate = 1

	smsCodes := map[string]int{}
	for i := range 400 {
		plan := p.Plan(contract.ChannelSMS, fmt.Sprintf("k%d", i), "")
		if plan.Status != contract.StatusUndelivered {
			t.Fatalf("rate 1 planned %q", plan.Status)
		}
		smsCodes[plan.ErrorCode]++
		if email := p.Plan(contract.ChannelEmail, fmt.Sprintf("k%d", i), ""); email.ErrorCode != "bounced" {
			t.Fatalf("email error code = %q, want bounced (Resend-like)", email.ErrorCode)
		}
	}
	if len(smsCodes) != 2 || smsCodes["30003"] == 0 || smsCodes["30005"] == 0 {
		t.Errorf("sms codes = %v, want both Twilio-like 30003 and 30005", smsCodes)
	}
}

func TestPlannerRateZeroNeverFailsAndDeliveredHasNoCode(t *testing.T) {
	p := defaultPlanner(1)
	p.UndeliveredRate = 0
	for i := range 2000 {
		plan := p.Plan(contract.ChannelSMS, fmt.Sprintf("k%d", i), "")
		if plan.Status != contract.StatusDelivered || plan.ErrorCode != "" {
			t.Fatalf("plan = %+v, want delivered without a code", plan)
		}
	}
}

func TestPlannerDelayIsFixedWhenMinEqualsMax(t *testing.T) {
	p := provider.Planner{Seed: 1, MinDelay: time.Second, MaxDelay: time.Second}
	if got := p.Plan(contract.ChannelSMS, "k", "").Delay; got != time.Second {
		t.Errorf("Delay = %v, want 1s", got)
	}
	// A misordered range must not panic or go negative; the minimum wins.
	p.MaxDelay = time.Millisecond
	if got := p.Plan(contract.ChannelSMS, "k", "").Delay; got != time.Second {
		t.Errorf("Delay with MaxDelay < MinDelay = %v, want MinDelay", got)
	}
}

func TestPlannerMagicRecipientsAlwaysEndUndeliveredWithAKnownCode(t *testing.T) {
	p := defaultPlanner(1)
	p.UndeliveredRate = 0 // the random fate would be delivered for every key
	p.Magic = true

	tests := []struct {
		name    string
		channel contract.Channel
		to      string
		want    string // error code, "" for delivered
	}{
		{"sms +90500 ending 0001", contract.ChannelSMS, "+905001230001", "30003"},
		{"another +90500 number ending 0001", contract.ChannelSMS, "+9050099990001", "30003"},
		{"email bounce@", contract.ChannelEmail, "bounce@example.com", "bounced"},
		{"email bounce@ is case-insensitive", contract.ChannelEmail, "Bounce@Example.COM", "bounced"},
		{"sms +90500 ending 0002 is ordinary", contract.ChannelSMS, "+905001230002", ""},
		{"sms +90500 ending 00010 is ordinary", contract.ChannelSMS, "+9050012300010", ""},
		// The crm seed generates +90555 numbers, a thousandth of them ending
		// 0000 or 0001. They must stay ordinary, or a load test would fail
		// customers it never meant to.
		{"seed-shaped +90555 ending 0001 is ordinary", contract.ChannelSMS, "+905551230001", ""},
		{"seed-shaped +90555 ending 0000 is ordinary", contract.ChannelSMS, "+905551230000", ""},
		{"a foreign number ending 0001 is ordinary", contract.ChannelSMS, "+441234560001", ""},
		{"+90501 is not the reserved prefix", contract.ChannelSMS, "+905010000001", ""},
		{"email bounce2@ is ordinary", contract.ChannelEmail, "bounce2@example.com", ""},
		{"email xbounce@ is ordinary", contract.ChannelEmail, "xbounce@example.com", ""},
		{"a reserved sms number on the email channel is not magic", contract.ChannelEmail, "+905001230001", ""},
		{"an email bounce@ on the sms channel is not magic", contract.ChannelSMS, "bounce@example.com", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan := p.Plan(tc.channel, "camp-1:cust-000001:"+string(tc.channel), tc.to)

			wantStatus := contract.StatusDelivered
			if tc.want != "" {
				wantStatus = contract.StatusUndelivered
			}
			if plan.Status != wantStatus || plan.ErrorCode != tc.want {
				t.Errorf("Plan(%s) = %q %q, want %q %q", tc.to, plan.Status, plan.ErrorCode, wantStatus, tc.want)
			}
			if plan.Delay < p.MinDelay || plan.Delay > p.MaxDelay {
				t.Errorf("delay %v is outside [%v, %v]: magic must keep the realistic delay", plan.Delay, p.MinDelay, p.MaxDelay)
			}
		})
	}
}

func TestPlannerIgnoresMagicRecipientsUnlessEnabled(t *testing.T) {
	p := defaultPlanner(1)
	p.UndeliveredRate = 0
	if plan := p.Plan(contract.ChannelSMS, "k", "+905001230001"); plan.Status != contract.StatusDelivered {
		t.Errorf("Magic off: plan = %+v, want delivered", plan)
	}
}
