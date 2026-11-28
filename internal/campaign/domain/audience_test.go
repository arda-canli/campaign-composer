package domain_test

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// An audience is stored as jsonb and served as it is, so its JSON is both the
// storage format and the wire shape. Audiences stored before the overlap was
// counted have no "both" key: they must read as unknown (nil), never as 0,
// which would claim that nobody has consented to both channels.
func TestAudience_BothIsNullUntilCounted(t *testing.T) {
	two := 2
	zero := 0

	tests := []struct {
		name     string
		stored   string
		wantBoth *int
	}{
		{"stored before the overlap was counted", `{"total":10,"sms":6,"email":8,"max_first_name_len":{"sms":9,"email":11}}`, nil},
		{"a null overlap", `{"total":10,"sms":6,"email":8,"both":null,"max_first_name_len":{"sms":9,"email":11}}`, nil},
		{"an overlap of two", `{"total":10,"sms":6,"email":8,"both":2,"max_first_name_len":{"sms":9,"email":11}}`, &two},
		{"an overlap that is really zero is not unknown", `{"total":10,"sms":6,"email":8,"both":0,"max_first_name_len":{"sms":9,"email":11}}`, &zero},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got domain.Audience
			if err := json.Unmarshal([]byte(tc.stored), &got); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if diff := cmp.Diff(tc.wantBoth, got.Both); diff != "" {
				t.Errorf("Both (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAudience_MarshalsBothAsAnExplicitNull(t *testing.T) {
	two := 2
	for _, tc := range []struct {
		name string
		both *int
		want string
	}{
		{"unknown", nil, `{"total":10,"sms":6,"email":8,"both":null,"max_first_name_len":{"sms":9,"email":11},"non_gsm_names":null,"languages":null}`},
		{"counted", &two, `{"total":10,"sms":6,"email":8,"both":2,"max_first_name_len":{"sms":9,"email":11},"non_gsm_names":null,"languages":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := domain.Audience{Total: 10, SMS: 6, Email: 8, Both: tc.both, MaxFirstNameLen: domain.ChannelInts{SMS: 9, Email: 11}}

			got, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("JSON = %s, want %s", got, tc.want)
			}
		})
	}
}

// Audiences stored before the CRM counted names with letters outside GSM-7 have
// no "non_gsm_names" key. They must read as unknown (nil), never as {0, 0},
// which would claim that no name forces UCS-2 and let a worst case be sized
// with plain letters.
func TestAudience_NonGSMNamesIsNullUntilCounted(t *testing.T) {
	counted := domain.ChannelInts{SMS: 3, Email: 0}
	tests := []struct {
		name   string
		stored string
		want   *domain.ChannelInts
	}{
		{"stored before the names were checked", `{"total":10,"sms":6,"email":8,"both":2,"max_first_name_len":{"sms":9,"email":11}}`, nil},
		{"a null count", `{"total":10,"sms":6,"email":8,"both":2,"max_first_name_len":{"sms":9,"email":11},"non_gsm_names":null,"languages":null}`, nil},
		{"counted", `{"total":10,"sms":6,"email":8,"both":2,"max_first_name_len":{"sms":9,"email":11},"non_gsm_names":{"sms":3,"email":0}}`, &counted},
		{"none is not unknown", `{"total":10,"sms":6,"email":8,"both":2,"max_first_name_len":{"sms":9,"email":11},"non_gsm_names":{"sms":0,"email":0}}`, &domain.ChannelInts{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got domain.Audience
			if err := json.Unmarshal([]byte(tc.stored), &got); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if diff := cmp.Diff(tc.want, got.NonGSMNames); diff != "" {
				t.Errorf("NonGSMNames (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAudience_MarshalsNonGSMNamesAsTheCRMCountedThem(t *testing.T) {
	a := domain.Audience{Total: 10, SMS: 6, Email: 8, MaxFirstNameLen: domain.ChannelInts{SMS: 9, Email: 11}, NonGSMNames: &domain.ChannelInts{SMS: 3, Email: 1}}

	got, err := json.Marshal(a)

	if err != nil {
		t.Fatal(err)
	}
	const want = `{"total":10,"sms":6,"email":8,"both":null,"max_first_name_len":{"sms":9,"email":11},"non_gsm_names":{"sms":3,"email":1},"languages":null}`
	if string(got) != want {
		t.Errorf("JSON = %s, want %s", got, want)
	}
}
