package provider_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// The app reads GET /v1/stats as contract.Stats. The two types are written
// separately (the provider owns the meaning, the contract is what a client
// imports), so this test is what keeps their JSON from drifting: every key the
// service writes must be known to the client's type, and every key of the
// client's type must be one the service writes.
func TestStatsJSONMatchesTheContract(t *testing.T) {
	// Every field distinct and non-zero, so a renamed or swapped key shows.
	produced := provider.Stats{
		Accepted:            1,
		Replays:             provider.ReplayStats{Idempotent: 2, AfterAckLost: 3},
		Rejected:            map[string]int64{"invalid_recipient": 4},
		RateLimited:         provider.RateLimitStats{Limiter: 5, Random: 6},
		Faults:              provider.FaultStats{FiveXX: 7, AckLost: 8},
		DuplicateRecipients: 9,
		MaxPerRecipient:     10,
		MaxInAnySecond:      11,
	}
	wire, err := json.Marshal(produced)
	if err != nil {
		t.Fatal(err)
	}

	dec := json.NewDecoder(bytes.NewReader(wire))
	dec.DisallowUnknownFields()
	var got contract.Stats
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("the contract type does not know a key the service writes: %v\n%s", err, wire)
	}
	back, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}

	var want, have any
	if err := json.Unmarshal(wire, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(back, &have); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, have); diff != "" {
		t.Errorf("round trip through the contract type changed the JSON (-service +contract):\n%s", diff)
	}
}
