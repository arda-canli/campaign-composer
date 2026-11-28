package domain_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// allMessageStates is every state plus two values that are not states, so the
// exhaustive tables also prove that garbage never transitions anywhere.
var allMessageStates = []domain.MessageState{
	domain.StateQueued, domain.StateSending, domain.StateAccepted, domain.StateDelivered,
	domain.StateUndelivered, domain.StateFailed, domain.StateSkipped,
	"", "bogus",
}

type edge struct{ from, to domain.MessageState }

// The golden lists are written out by hand on purpose: they are the contract
// (backend-plan §3.2), and deriving them from the code under test would only
// prove the code agrees with itself.
var (
	workerEdges = []edge{
		{domain.StateQueued, domain.StateSending},
		{domain.StateSending, domain.StateQueued}, // retry or pause
		{domain.StateSending, domain.StateAccepted},
		{domain.StateSending, domain.StateFailed},
		{domain.StateQueued, domain.StateSkipped},
		// A retry after a crash finds its message in sending; if consent was
		// revoked in the meantime the worker skips it from there.
		{domain.StateSending, domain.StateSkipped},
		{domain.StateQueued, domain.StateFailed},
		// Same-state no-ops, so a retry can record its attempt.
		{domain.StateQueued, domain.StateQueued},
		{domain.StateSending, domain.StateSending},
		{domain.StateAccepted, domain.StateAccepted},
	}
	callbackEdges = []edge{
		{domain.StateQueued, domain.StateDelivered},
		{domain.StateQueued, domain.StateUndelivered},
		{domain.StateSending, domain.StateDelivered},
		{domain.StateSending, domain.StateUndelivered},
		{domain.StateAccepted, domain.StateDelivered},
		{domain.StateAccepted, domain.StateUndelivered},
	}
)

func TestCanTransition_ExhaustiveAgainstGoldenLists(t *testing.T) {
	tests := []struct {
		name  string
		actor domain.Actor
		want  []edge
	}{
		{"worker", domain.ActorWorker, workerEdges},
		{"callback", domain.ActorCallback, callbackEdges},
		{"unknown actor", domain.Actor(0), nil},
		{"out-of-range actor", domain.Actor(99), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, from := range allMessageStates {
				for _, to := range allMessageStates {
					want := slices.Contains(tc.want, edge{from, to})
					if got := domain.CanTransition(from, to, tc.actor); got != want {
						t.Errorf("CanTransition(%q, %q, %s) = %v, want %v", from, to, tc.name, got, want)
					}
				}
			}
		})
	}
}

func TestCanTransition_NothingLeavesATerminalState(t *testing.T) {
	for _, from := range allMessageStates {
		if !from.Terminal() {
			continue
		}
		for _, to := range allMessageStates {
			for _, actor := range []domain.Actor{domain.ActorWorker, domain.ActorCallback} {
				if domain.CanTransition(from, to, actor) {
					t.Errorf("terminal %q -> %q is allowed for actor %d", from, to, actor)
				}
			}
		}
	}
}

func TestTerminal(t *testing.T) {
	want := map[domain.MessageState]bool{
		domain.StateQueued: false, domain.StateSending: false, domain.StateAccepted: false,
		domain.StateDelivered: true, domain.StateUndelivered: true, domain.StateFailed: true, domain.StateSkipped: true,
		"": false, "bogus": false,
	}
	for state, terminal := range want {
		if got := state.Terminal(); got != terminal {
			t.Errorf("%q.Terminal() = %v, want %v", state, got, terminal)
		}
	}
}

func TestRank(t *testing.T) {
	want := map[domain.MessageState]int{
		domain.StateQueued: 0, domain.StateSending: 1, domain.StateAccepted: 2,
		domain.StateDelivered: 3, domain.StateUndelivered: 3, domain.StateFailed: 3, domain.StateSkipped: 3,
		"bogus": -1,
	}
	for state, rank := range want {
		if got := state.Rank(); got != rank {
			t.Errorf("%q.Rank() = %d, want %d", state, got, rank)
		}
	}
}

// The only way back in the state machine is the worker's sending->queued;
// every other edge must move strictly forward in rank. This is the property
// the store's forward-only guarantee rests on.
func TestCanTransition_OnlyForwardExceptTheWorkersRetryEdge(t *testing.T) {
	for _, actor := range []domain.Actor{domain.ActorWorker, domain.ActorCallback} {
		for _, from := range allMessageStates {
			for _, to := range allMessageStates {
				if !domain.CanTransition(from, to, actor) || from == to {
					continue
				}
				backward := to.Rank() < from.Rank()
				isRetryEdge := actor == domain.ActorWorker && from == domain.StateSending && to == domain.StateQueued
				if backward && !isRetryEdge {
					t.Errorf("%q -> %q goes backwards for actor %d", from, to, actor)
				}
				if to.Rank() == from.Rank() {
					t.Errorf("%q -> %q does not advance rank", from, to)
				}
			}
		}
	}
}

func TestAllowedFrom_MatchesCanTransition(t *testing.T) {
	for _, actor := range []domain.Actor{domain.ActorWorker, domain.ActorCallback} {
		for _, to := range allMessageStates {
			var want []domain.MessageState
			for _, from := range allMessageStates {
				if domain.CanTransition(from, to, actor) {
					want = append(want, from)
				}
			}
			got := domain.AllowedFrom(to, actor)
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("AllowedFrom(%q, %d) = %v, want %v", to, actor, got, want)
			}
		}
	}
}

func TestCampaignStatus_CanBecome(t *testing.T) {
	statuses := []domain.CampaignStatus{
		domain.StatusDraft, domain.StatusApproving, domain.StatusSending, domain.StatusCompleted, domain.StatusFailed,
		domain.StatusScheduled, "", "bogus",
	}
	allowed := map[[2]domain.CampaignStatus]bool{
		{domain.StatusDraft, domain.StatusApproving}:   true,
		{domain.StatusApproving, domain.StatusSending}: true,
		{domain.StatusApproving, domain.StatusFailed}:  true,
		{domain.StatusSending, domain.StatusCompleted}: true,
		// A campaign that ends up with nothing to send (everyone opted out
		// since approval) has no sending phase: materialisation completes it.
		{domain.StatusApproving, domain.StatusCompleted}: true,
		// Scheduled sending (D-023): a send time promotes it, the marketer
		// can take it back, and nothing else leaves it.
		{domain.StatusDraft, domain.StatusScheduled}:     true,
		{domain.StatusScheduled, domain.StatusApproving}: true,
		{domain.StatusScheduled, domain.StatusDraft}:     true,
	}
	for _, from := range statuses {
		for _, to := range statuses {
			want := allowed[[2]domain.CampaignStatus{from, to}]
			if got := from.CanBecome(to); got != want {
				t.Errorf("%q.CanBecome(%q) = %v, want %v", from, to, got, want)
			}
		}
	}
}

func TestChannel_Valid(t *testing.T) {
	for ch, want := range map[domain.Channel]bool{domain.ChannelSMS: true, domain.ChannelEmail: true, "": false, "push": false} {
		if got := ch.Valid(); got != want {
			t.Errorf("%q.Valid() = %v, want %v", ch, got, want)
		}
	}
}

// goldenCampaign and goldenCustomer are fixed so the expected IDs below were
// computed independently (Python's uuid.uuid5) rather than by this code.
var (
	goldenCampaign = uuid.MustParse("01900000-0000-7000-8000-000000000001")
	goldenCustomer = uuid.MustParse("01900000-0000-7000-8000-0000000000aa")
)

func TestNamespace_IsTheDocumentedConstant(t *testing.T) {
	// Changing the namespace re-keys every message and defeats idempotency
	// across a deploy, so the value is pinned here.
	if got, want := domain.Namespace.String(), "77a14681-7f75-541f-9f7b-0c6366d523f3"; got != want {
		t.Fatalf("Namespace = %s, want %s", got, want)
	}
}

func TestMessageID_MatchesGoldenValues(t *testing.T) {
	tests := []struct {
		customer uuid.UUID
		channel  domain.Channel
		want     string
	}{
		{goldenCustomer, domain.ChannelSMS, "a5a76d14-da74-51f5-a5a8-674b08b14d50"},
		{goldenCustomer, domain.ChannelEmail, "77cfd2d1-b627-54d8-acc7-42964902952a"},
		{uuid.MustParse("01900000-0000-7000-8000-0000000000ab"), domain.ChannelSMS, "262477bd-6a47-54aa-832b-e0ad0ab1db87"},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("%s/%s", tc.customer, tc.channel), func(t *testing.T) {
			got := domain.MessageID(goldenCampaign, tc.customer, tc.channel)

			if got.String() != tc.want {
				t.Errorf("MessageID = %s, want %s", got, tc.want)
			}
			if got.Version() != 5 {
				t.Errorf("version = %d, want 5", got.Version())
			}
		})
	}
}

func TestMessageID_IsDeterministicAndDistinguishesEveryInput(t *testing.T) {
	base := domain.MessageID(goldenCampaign, goldenCustomer, domain.ChannelSMS)

	if again := domain.MessageID(goldenCampaign, goldenCustomer, domain.ChannelSMS); again != base {
		t.Errorf("same inputs gave %s then %s", base, again)
	}
	otherCampaign := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	otherCustomer := uuid.MustParse("01900000-0000-7000-8000-0000000000ab")
	for name, id := range map[string]uuid.UUID{
		"other channel":  domain.MessageID(goldenCampaign, goldenCustomer, domain.ChannelEmail),
		"other customer": domain.MessageID(goldenCampaign, otherCustomer, domain.ChannelSMS),
		"other campaign": domain.MessageID(otherCampaign, goldenCustomer, domain.ChannelSMS),
	} {
		if id == base {
			t.Errorf("%s collides with the base ID", name)
		}
	}
}

func TestMessageID_DoesNotConfuseCampaignAndCustomer(t *testing.T) {
	// Swapping the two UUIDs must not produce the same key; the separator and
	// the field order are part of the identity.
	if a, b := domain.MessageID(goldenCampaign, goldenCustomer, domain.ChannelSMS), domain.MessageID(goldenCustomer, goldenCampaign, domain.ChannelSMS); a == b {
		t.Errorf("swapped campaign and customer collide: %s", a)
	}
}

func TestActor_Valid(t *testing.T) {
	for actor, want := range map[domain.Actor]bool{domain.ActorWorker: true, domain.ActorCallback: true, 0: false, 99: false, -1: false} {
		if got := actor.Valid(); got != want {
			t.Errorf("Actor(%d).Valid() = %v, want %v", actor, got, want)
		}
	}
}

func TestCampaign_ComposingIsTrueUpToAndIncludingTheLeaseDeadline(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		lease *time.Time
		want  bool
	}{
		{"never leased", nil, false},
		{"a lease in the future", ptrTime(now.Add(time.Second)), true},
		{"a lease whose deadline is now", ptrTime(now), true},
		{"a lease that lapsed a nanosecond ago", ptrTime(now.Add(-time.Nanosecond)), false},
		{"a long lapsed lease", ptrTime(now.Add(-time.Hour)), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := domain.Campaign{ComposeLeaseUntil: tc.lease}
			s := domain.CampaignSummary{ComposeLeaseUntil: tc.lease}

			if got := c.Composing(now); got != tc.want {
				t.Errorf("Campaign.Composing = %v, want %v", got, tc.want)
			}
			if got := s.Composing(now); got != tc.want {
				t.Errorf("CampaignSummary.Composing = %v, want %v", got, tc.want)
			}
		})
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// The rule is the one the detail view always had (T14 moved it here so the
// live snapshot can use it too): a channel is on as soon as any of its fields
// has text, so a half-written email is an email, and the list is never nil.
func TestEnabledChannels(t *testing.T) {
	tests := []struct {
		name               string
		sms, subject, body string
		want               []domain.Channel
	}{
		{"nothing", "", "", "", []domain.Channel{}},
		{"sms only", "Hi", "", "", []domain.Channel{domain.ChannelSMS}},
		{"email subject only", "", "Subject", "", []domain.Channel{domain.ChannelEmail}},
		{"email body only", "", "", "Body", []domain.Channel{domain.ChannelEmail}},
		{"both, sms first", "Hi", "Subject", "Body", []domain.Channel{domain.ChannelSMS, domain.ChannelEmail}},
		{"whitespace is no text", " \t\n", " ", "　", []domain.Channel{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := domain.EnabledChannels(tc.sms, tc.subject, tc.body)

			if got == nil || !slices.Equal(got, tc.want) {
				t.Errorf("EnabledChannels = %#v, want %#v", got, tc.want)
			}
		})
	}
}
