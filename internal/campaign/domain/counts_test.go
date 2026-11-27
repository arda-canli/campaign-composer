package domain_test

import (
	"testing"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

func TestNewCounts_HasEveryChannelAndStateAtZero(t *testing.T) {
	c := domain.NewCounts()

	if len(c) != 2 {
		t.Fatalf("channels = %d, want 2", len(c))
	}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		if len(c[ch]) != len(domain.AllMessageStates()) {
			t.Errorf("%s has %d states, want %d", ch, len(c[ch]), len(domain.AllMessageStates()))
		}
		for state, n := range c[ch] {
			if n != 0 {
				t.Errorf("%s/%s = %d, want 0", ch, state, n)
			}
		}
	}
}

func TestAllMessageStates_CoversTheWholeStateMachine(t *testing.T) {
	seen := map[domain.MessageState]bool{}
	for _, s := range domain.AllMessageStates() {
		if s.Rank() < 0 {
			t.Errorf("%q is not a known state", s)
		}
		seen[s] = true
	}
	if len(seen) != 7 {
		t.Errorf("distinct states = %d, want 7", len(seen))
	}
}
