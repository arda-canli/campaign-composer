package contract_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

// The wire format is the contract between three binaries, so the tests pin
// the JSON, not just the Go types.

func TestSendRequestWireFormat(t *testing.T) {
	tests := []struct {
		name string
		req  contract.SendRequest
		want string
	}{
		{
			name: "sms",
			req:  contract.SendRequest{To: "+905551234567", Body: "Merhaba", Tags: map[string]string{"campaign_id": "c1"}},
			want: `{"to":"+905551234567","body":"Merhaba","tags":{"campaign_id":"c1"}}`,
		},
		{
			name: "email omits empty fields",
			req:  contract.SendRequest{To: "elif@example.com", Subject: "Hi", Text: "Body", HTML: "<p>Body</p>"},
			// encoding/json escapes < and >; the request hash relies on this
			// being stable, so it is pinned here.
			want: `{"to":"elif@example.com","subject":"Hi","text":"Body","html":"` + `\u003cp\u003eBody\u003c/p\u003e` + `"}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("json = %s\nwant   %s", got, tc.want)
			}
			var back contract.SendRequest
			if err := json.Unmarshal(got, &back); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tc.req, back); diff != "" {
				t.Errorf("round trip (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSendResponseWireFormat(t *testing.T) {
	at := time.Date(2026, 11, 26, 9, 30, 0, 123456000, time.UTC)
	got, err := json.Marshal(contract.SendResponse{ID: "sms_1", Status: contract.StatusAccepted, IdempotencyKey: "k", AcceptedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"id":"sms_1","status":"accepted","idempotency_key":"k","accepted_at":"2026-11-26T09:30:00.123456Z"}`
	if string(got) != want {
		t.Errorf("json = %s\nwant   %s", got, want)
	}
}

func TestMessageWireFormat(t *testing.T) {
	at := time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC)
	m := contract.Message{
		ID: "email_1", IdempotencyKey: "k", Channel: "email", Status: "accepted", To: "e***@example.com",
		AcceptedAt: at, UpdatedAt: at,
	}
	got, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"id":"email_1","idempotency_key":"k","channel":"email","status":"accepted","to":"e***@example.com",` +
		`"accepted_at":"2026-11-26T09:30:00Z","updated_at":"2026-11-26T09:30:00Z"}`
	if string(got) != want {
		t.Errorf("json = %s\nwant   %s", got, want)
	}

	m.ErrorCode = "mailbox_full"
	got, _ = json.Marshal(m)
	var fields map[string]any
	if err := json.Unmarshal(got, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["error_code"] != "mailbox_full" {
		t.Errorf("error_code = %v, want it present once set", fields["error_code"])
	}
}

func TestCallbackEventWireFormat(t *testing.T) {
	at := time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC)
	got, err := json.Marshal(contract.CallbackEvent{
		EventID: "e1", MessageID: "k", ProviderMessageID: "sms_1", Channel: contract.ChannelSMS,
		Status: contract.StatusUndelivered, ErrorCode: "unreachable", OccurredAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"event_id":"e1","message_id":"k","provider_message_id":"sms_1","channel":"sms","status":"undelivered",` +
		`"error_code":"unreachable","occurred_at":"2026-11-26T09:30:00Z"}`
	if string(got) != want {
		t.Errorf("json = %s\nwant   %s", got, want)
	}
}

func TestChannelValid(t *testing.T) {
	for ch, want := range map[contract.Channel]bool{
		contract.ChannelSMS: true, contract.ChannelEmail: true, "": false, "fax": false, "SMS": false,
	} {
		if got := ch.Valid(); got != want {
			t.Errorf("Channel(%q).Valid() = %v, want %v", ch, got, want)
		}
	}
}

func TestHeaderNamesMatchTheContract(t *testing.T) {
	if contract.HeaderIdempotencyKey != "Idempotency-Key" ||
		contract.HeaderReplayed != "Idempotent-Replayed" ||
		contract.HeaderRetryAfter != "Retry-After" {
		t.Error("header constants drifted from the contract")
	}
}
