package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
)

// What a compose run leaves behind is readable through the api process, wired
// as it is under compose: Claude's last proposal is the one the stream showed
// and survives the marketer's edit, and the run is on record without a word of
// what was said.
func TestComposeRecords_TheProposalAndTheRunsOfARealRun(t *testing.T) {
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{cartAbandoner("ayse", "Ayşe")}, bystanders()...)})
	s.login()
	c := s.createCampaign(exampleBrief)

	type proposal struct {
		Name            string          `json:"name"`
		Rule            json.RawMessage `json:"rule"`
		RuleDescription string          `json:"rule_description"`
		SMSBody         string          `json:"sms_body"`
		EmailSubject    string          `json:"email_subject"`
		EmailBody       string          `json:"email_body"`
	}
	type proposalAnswer struct {
		Proposal *proposal `json:"proposal"`
	}
	if before := getJSON[proposalAnswer](s, "/v1/campaigns/"+c.ID+"/proposal"); before.Proposal != nil {
		t.Fatalf("a campaign that never composed has the proposal %+v, want null", before.Proposal)
	}

	run := s.open(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose", map[string]string{"brief": exampleBrief})
	frames := run.until(t, "the end of the compose run", func(f frame) bool { return f.event == "done" })
	var streamed struct {
		proposal
		Description string `json:"description"`
	}
	for _, f := range frames {
		if f.event == "proposal" {
			if err := json.Unmarshal([]byte(f.data), &streamed); err != nil {
				t.Fatalf("proposal event: %v\n%s", err, f.data)
			}
		}
	}
	want := proposal{
		Name: streamed.Name, Rule: streamed.Rule, RuleDescription: streamed.Description,
		SMSBody: streamed.SMSBody, EmailSubject: streamed.EmailSubject, EmailBody: streamed.EmailBody,
	}
	if want.Name == "" || len(want.Rule) == 0 || want.RuleDescription == "" || want.SMSBody == "" {
		t.Fatalf("the proposal event = %+v, want a whole proposal", streamed)
	}

	got := getJSON[proposalAnswer](s, "/v1/campaigns/"+c.ID+"/proposal")
	if got.Proposal == nil || !jsonEqual(t, want.Rule, got.Proposal.Rule) {
		t.Fatalf("proposal = %+v, want the streamed one %+v", got.Proposal, want)
	}
	got.Proposal.Rule = want.Rule // compared above, byte for byte would only compare spellings
	if diff := cmp.Diff(&want, got.Proposal); diff != "" {
		t.Errorf("the proposal route against the proposal event (-event +route):\n%s", diff)
	}

	// The marketer edits the SMS; the draft moves and Claude's proposal does not.
	draft := getJSON[campaignView](s, "/v1/campaigns/"+c.ID)
	status, body := s.call(http.MethodPatch, "/v1/campaigns/"+c.ID, map[string]any{"version": draft.Version, "sms_body": "Merhaba {{first_name}}, elle yazdım."})
	if status != http.StatusOK {
		t.Fatalf("PATCH = %d: %s", status, body)
	}
	after := getJSON[proposalAnswer](s, "/v1/campaigns/"+c.ID+"/proposal")
	if after.Proposal == nil || after.Proposal.SMSBody != want.SMSBody {
		t.Errorf("after the marketer's edit the proposal is %+v, want Claude's SMS %q", after.Proposal, want.SMSBody)
	}

	runs := getJSON[struct {
		Runs []struct {
			Kind        string  `json:"kind"`
			End         string  `json:"end"`
			FailureCode *string `json:"failure_code"`
			Turns       int     `json:"turns"`
			User        string  `json:"user"`
		} `json:"runs"`
	}](s, "/v1/campaigns/"+c.ID+"/runs")
	if len(runs.Runs) != 1 || runs.Runs[0].Kind != "brief" || runs.Runs[0].End != "proposed" || runs.Runs[0].FailureCode != nil ||
		runs.Runs[0].Turns < 2 || runs.Runs[0].User != demoName {
		t.Errorf("runs = %+v, want the one brief run that proposed, by %q", runs.Runs, demoName)
	}
	_, raw := s.call(http.MethodGet, "/v1/campaigns/"+c.ID+"/runs", nil)
	for _, private := range []string{exampleBrief, want.SMSBody, want.EmailBody} {
		if strings.Contains(string(raw), private) {
			t.Errorf("the runs carry %q: %s", private, raw)
		}
	}
}

// jsonEqual compares two JSON documents by what they say.
func jsonEqual(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("not JSON: %s", a)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("not JSON: %s", b)
	}
	return cmp.Equal(x, y)
}
