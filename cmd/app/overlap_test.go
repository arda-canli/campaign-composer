package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
)

// abandoner is a customer the example brief reaches, with the consents given.
func abandoner(key, first string, consents map[string]bool) crmtest.Customer {
	c := cartAbandoner(key, first)
	c.Consents = consents
	return c
}

// The overlap of the two channels is one number the CRM counts, and every layer
// carries it as it is: the compose stream, the stored draft, the campaign the
// UI reads and the funnel's steps. Nothing in between works it out.
//
// The audience here is one person of each consent combination, so the true
// overlap is 1 while the lower bound a client could derive, sms + email - total
// = 2 + 2 - 4, is 0: a layer that derived it would show the bound and fail.
func TestOverlap_TheCrmsCountReachesEveryLayer(t *testing.T) {
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{
		abandoner("ayse", "Ayşe", map[string]bool{"sms": true, "email": true}),
		abandoner("bora", "Bora", map[string]bool{"sms": true}),
		abandoner("cem", "Cem", map[string]bool{"email": true}),
		abandoner("dilek", "Dilek", nil),
	}, bystanders()...)})
	s.login()
	created := s.createCampaign(exampleBrief)

	run := s.open(http.MethodPost, "/v1/campaigns/"+created.ID+"/compose", map[string]string{"brief": exampleBrief})
	frames := run.until(t, "the end of the compose run", func(f frame) bool { return f.event == "done" })

	type counted struct {
		Total int  `json:"total"`
		SMS   int  `json:"sms"`
		Email int  `json:"email"`
		Both  *int `json:"both"`
	}
	want := counted{Total: 4, SMS: 2, Email: 2, Both: intPtr(1)}
	var streamed, proposed counted
	for _, f := range frames {
		switch f.event {
		case "audience":
			if err := json.Unmarshal([]byte(f.data), &streamed); err != nil {
				t.Fatalf("audience event: %v\n%s", err, f.data)
			}
		case "proposal":
			var p struct {
				Count counted `json:"count"`
			}
			if err := json.Unmarshal([]byte(f.data), &p); err != nil {
				t.Fatalf("proposal event: %v\n%s", err, f.data)
			}
			proposed = p.Count
		}
	}
	if diff := cmp.Diff(want, streamed); diff != "" {
		t.Errorf("the audience event (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(want, proposed); diff != "" {
		t.Errorf("the proposal event's count (-want +got):\n%s", diff)
	}

	// The saved draft, as the campaign API serves it.
	got := getJSON[struct {
		Audience *counted `json:"audience"`
	}](s, "/v1/campaigns/"+created.ID)
	if diff := cmp.Diff(&want, got.Audience); diff != "" {
		t.Errorf("the campaign's audience (-want +got):\n%s", diff)
	}

	// The funnel counts the rule again, and its last step is the audience.
	fun := getJSON[funnelAnswer](s, "/v1/campaigns/"+created.ID+"/funnel")
	last := fun.Steps[len(fun.Steps)-1]
	if last.Total != 4 || last.Both == nil || *last.Both != 1 {
		t.Errorf("the funnel's last step = %+v, want the audience with its overlap of 1", last)
	}
	if fun.Steps[0].Both != nil {
		t.Errorf("the funnel's first step has an overlap of %d: the CRM was not asked about everyone", *fun.Steps[0].Both)
	}

	// An audience saved before the overlap was counted is unknown, not zero.
	if _, err := s.pool.Exec(t.Context(), `UPDATE campaigns SET audience = '{"total":4,"sms":2,"email":2,"max_first_name_len":{"sms":5,"email":5}}'::jsonb WHERE id = $1`, created.ID); err != nil {
		t.Fatal(err)
	}
	old := getJSON[struct {
		Audience *counted `json:"audience"`
	}](s, "/v1/campaigns/"+created.ID)
	if old.Audience == nil || old.Audience.Total != 4 || old.Audience.Both != nil {
		t.Errorf("an audience stored without an overlap reads as %+v, want the numbers it has and a null overlap", old.Audience)
	}
}

func intPtr(n int) *int { return &n }
