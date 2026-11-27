package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	goodSMS     = "Merhaba {{first_name}}, sepetin seni bekliyor! %30 indirim."
	goodSubject = "Sepetindeki ürünler seni bekliyor, {{first_name}}"
	goodBody    = "Merhaba {{first_name}},\n\nSepetindeki ürünler için %30 indirim seni bekliyor."
)

// patch sends a PATCH of campaign c.
func (f *fixture) patch(c uuid.UUID, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(http.MethodPatch, "/v1/campaigns/"+c.String(), body)
}

// create makes a draft through the API, the way the UI does.
func (f *fixture) create(brief string) campaignJSON {
	f.t.Helper()
	rec := f.do(http.MethodPost, "/v1/campaigns", map[string]string{"brief": brief})
	if rec.Code != http.StatusCreated {
		f.t.Fatalf("create: status %d: %s", rec.Code, rec.Body)
	}
	return decode[campaignJSON](f.t, rec)
}

func mustParse(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Row 4: a valid edit is saved with everything the server derives.
func TestPatch_SavesTheDraftWithTheNormalisedRuleAndTheFreshAudience(t *testing.T) {
	f := newFixture(t)
	created := f.create(turkishBrief)
	id := mustParse(t, created.ID)
	f.env.Clock.Advance(time.Minute)

	rec := f.patch(id, map[string]any{
		"version": 1, "name": "  Sepet hatırlatması ", "rule": istanbul("istanbul"),
		"sms_body": goodSMS, "email_subject": goodSubject, "email_body": goodBody,
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body)
	}
	got := decode[campaignJSON](t, rec)
	both := 750
	wantAudience := &domain.Audience{Total: 1000, SMS: 800, Email: 900, Both: &both, MaxFirstNameLen: domain.ChannelInts{SMS: 12, Email: 14}, NonGSMNames: &domain.ChannelInts{}}
	wantRule := istanbul("İstanbul")
	if got.Version != 2 || got.Name != "Sepet hatırlatması" || got.Status != "draft" {
		t.Errorf("version, name, status = %d, %q, %q; want 2, the trimmed name, draft", got.Version, got.Name, got.Status)
	}
	if diff := cmp.Diff(&wantRule, got.Rule); diff != "" {
		t.Errorf("the rule must be saved as the catalog spells it (-want +got):\n%s", diff)
	}
	if got.RuleDescription != "city is İstanbul" {
		t.Errorf("rule_description = %q, want %q", got.RuleDescription, "city is İstanbul")
	}
	if diff := cmp.Diff(wantAudience, got.Audience); diff != "" {
		t.Errorf("audience must be the fresh count (-want +got):\n%s", diff)
	}
	if got.SMSBody != goodSMS || got.EmailSubject != goodSubject || got.EmailBody != goodBody {
		t.Errorf("copy was changed on the way: %q, %q, %q", got.SMSBody, got.EmailSubject, got.EmailBody)
	}
	if diff := cmp.Diff([]string{"sms", "email"}, got.Channels); diff != "" {
		t.Errorf("channels (-want +got):\n%s", diff)
	}
	if got.UpdatedAt != rfc3339(epoch.Add(time.Minute)) || got.CreatedAt != rfc3339(epoch) {
		t.Errorf("updated_at, created_at = %q, %q; want the clock's now and the creation time", got.UpdatedAt, got.CreatedAt)
	}
	if diff := cmp.Diff(campaignKeys, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys of a Campaign (-want +got):\n%s", diff)
	}

	// What was counted is what was saved: the CRM saw the normalised rule.
	if diff := cmp.Diff([]segment.Rule{wantRule}, f.crm.asked()); diff != "" {
		t.Errorf("rules the CRM was asked to count (-want +got):\n%s", diff)
	}
	stored := f.campaign(id)
	if stored.Version != 2 || stored.Name != "Sepet hatırlatması" || stored.SMSBody != goodSMS || stored.RuleDescription != "city is İstanbul" {
		t.Errorf("stored campaign = %+v, want what the response says", stored)
	}
	if diff := cmp.Diff(wantAudience, stored.Audience); diff != "" {
		t.Errorf("stored audience (-want +got):\n%s", diff)
	}
	if n := metric(t, f, "campaign_api_draft_edits_total", map[string]string{"op": "patch", "result": "ok"}); n != 1 {
		t.Errorf("draft edits ok = %v, want 1", n)
	}
}

func TestPatch_AbsentFieldsStayAndAnEmptyStringTurnsAChannelOff(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)
	f.patch(id, map[string]any{"version": 1, "rule": istanbul("İstanbul"), "sms_body": goodSMS, "email_subject": goodSubject, "email_body": goodBody})

	steps := []struct {
		name         string
		body         map[string]any
		wantChannels []string
		wantSMS      string
		wantSubject  string
	}{
		{"only the name changes", map[string]any{"version": 2, "name": "Yeni ad"}, []string{"sms", "email"}, goodSMS, goodSubject},
		{"clearing the SMS turns SMS off", map[string]any{"version": 3, "sms_body": ""}, []string{"email"}, "", goodSubject},
		{"clearing both email fields turns email off", map[string]any{"version": 4, "email_subject": "", "email_body": ""}, []string{}, "", ""},
		{"writing the SMS again turns it back on", map[string]any{"version": 5, "sms_body": goodSMS}, []string{"sms"}, goodSMS, ""},
	}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			rec := f.patch(id, s.body)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
			}
			got := decode[campaignJSON](t, rec)
			if diff := cmp.Diff(s.wantChannels, got.Channels); diff != "" {
				t.Errorf("channels (-want +got):\n%s", diff)
			}
			if got.SMSBody != s.wantSMS || got.EmailSubject != s.wantSubject {
				t.Errorf("sms_body, email_subject = %q, %q; want %q, %q", got.SMSBody, got.EmailSubject, s.wantSMS, s.wantSubject)
			}
			if got.Rule == nil || got.Audience == nil {
				t.Errorf("an edit that does not mention the rule must keep it: rule %v, audience %v", got.Rule, got.Audience)
			}
		})
	}
	if stored := f.campaign(id); stored.Name != "Yeni ad" || stored.EmailBody != "" || stored.SMSBody != goodSMS {
		t.Errorf("stored campaign = name %q, sms %q, email body %q", stored.Name, stored.SMSBody, stored.EmailBody)
	}
}

func TestPatch_WhitespaceOnlyCopyIsStoredAsCleared(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)

	got := decode[campaignJSON](t, f.patch(id, map[string]any{"version": 1, "sms_body": " \n "}))

	if got.SMSBody != "" || len(got.Channels) != 0 {
		t.Errorf("sms_body, channels = %q, %v; want a cleared copy and no channels", got.SMSBody, got.Channels)
	}
}

func TestPatch_AnEditWithoutARuleNeedsNoCRM(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)

	rec := f.patch(id, map[string]any{"version": 1, "sms_body": goodSMS})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if got := f.crm.asked(); len(got) != 0 {
		t.Errorf("the CRM was asked to count %v for a campaign with no rule", got)
	}
	if got := decode[campaignJSON](t, rec); got.Audience != nil {
		t.Errorf("audience = %+v, want null while there is no rule", got.Audience)
	}
}

// invalidEdit is an edit the server must refuse, and the issue it must name.
type invalidEdit struct {
	name  string
	body  map[string]any
	crm   func(segment.Rule) (crmclient.Count, error)
	field string
	code  string
}

// invalidEdits are shared by PATCH and the dry-run check, which must agree on
// every one of them.
func invalidEdits() []invalidEdit {
	longName := strings.Repeat("ç", 121)
	return []invalidEdit{
		{
			"an SMS that is too long for the longest name",
			map[string]any{"rule": istanbul("İstanbul"), "sms_body": strings.Repeat("a", 150) + " {{first_name}}"},
			nil, "sms_body", "too_long_worst_case",
		},
		{
			"an SMS over 160 characters as written",
			map[string]any{"sms_body": strings.Repeat("a", 161)},
			nil, "sms_body", "too_long",
		},
		{
			"an email subject over 80 characters",
			map[string]any{"email_subject": strings.Repeat("a", 81), "email_body": "gövde"},
			nil, "email_subject", "too_long",
		},
		{
			"a variable that is not on the allow-list",
			map[string]any{"sms_body": "Merhaba {{surname}}"},
			nil, "sms_body", "unknown_variable",
		},
		{
			"a broken template",
			map[string]any{"sms_body": "Merhaba {{first_name"},
			nil, "sms_body", "malformed_template",
		},
		{
			"an email with a subject and no body",
			map[string]any{"email_subject": "Konu"},
			nil, "email_body", "empty",
		},
		{
			"a rule the catalog does not know",
			map[string]any{"rule": segment.Rule{Conditions: []segment.Condition{{Type: segment.TypeAttribute, Field: "planet", Op: segment.OpIn, Values: []string{"mars"}}}}},
			nil, "rule.conditions[0].field", "unknown_field",
		},
		{
			"a rule the CRM refuses",
			map[string]any{"rule": istanbul("İstanbul")},
			func(segment.Rule) (crmclient.Count, error) {
				return crmclient.Count{}, &crmclient.InvalidRuleError{Errors: []segment.FieldError{{Path: "conditions[0]", Code: "contradiction", Message: "no one can match this"}}}
			},
			"rule.conditions[0]", "contradiction",
		},
		{"a blank name", map[string]any{"name": "  "}, nil, "name", "empty"},
		{"a name over 120 characters", map[string]any{"name": longName}, nil, "name", "too_long"},
		{"a NUL character in the name", map[string]any{"name": "a\u0000b"}, nil, "name", "invalid"},
		{"a NUL character in the copy", map[string]any{"sms_body": "a\u0000b"}, nil, "sms_body", "invalid"},
	}
}

// Row 5: an edit the server refuses changes nothing and says why.
func TestPatch_InvalidEditsAreRefusedWithIssuesAndSaveNothing(t *testing.T) {
	for _, tt := range invalidEdits() {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.crm != nil {
				f.crm.script(tt.crm)
			}
			before := f.create("brief")
			id := mustParse(t, before.ID)
			f.spy.reset()
			body := map[string]any{"version": 1}
			for k, v := range tt.body {
				body[k] = v
			}

			p := wantProblem(t, f.patch(id, body), http.StatusUnprocessableEntity, "invalid_draft")

			if !hasIssue(p.Issues, tt.field, tt.code) {
				t.Errorf("issues = %+v, want one on %s with code %s", p.Issues, tt.field, tt.code)
			}
			if p.Warnings == nil || p.Issues == nil {
				t.Errorf("issues and warnings must be arrays, never null: %+v", p)
			}
			if n := f.spy.count("UpdateDraft"); n != 0 {
				t.Errorf("UpdateDraft was called %d times for a refused edit", n)
			}
			after := f.campaign(id)
			if after.Version != 1 || rfc3339(after.UpdatedAt) != before.UpdatedAt {
				t.Errorf("nothing may change: version = %d, updated_at = %s, want 1 and %s", after.Version, rfc3339(after.UpdatedAt), before.UpdatedAt)
			}
			if after.SMSBody != "" || after.EmailSubject != "" || after.Rule != nil || after.Name != before.Name {
				t.Errorf("a refused edit changed the stored campaign: %+v", after)
			}
			if n := metric(t, f, "campaign_api_draft_edits_total", map[string]string{"op": "patch", "result": "invalid"}); n != 1 {
				t.Errorf("draft edits invalid = %v, want 1", n)
			}
		})
	}
}

func hasIssue(issues []issueJSON, field, code string) bool {
	for _, i := range issues {
		if i.Field == field && i.Code == code {
			return true
		}
	}
	return false
}

func TestPatch_ReportsEveryProblemAtOnce(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)
	badRule := segment.Rule{Conditions: []segment.Condition{{Type: segment.TypeAttribute, Field: "planet", Op: segment.OpIn, Values: []string{"mars"}}}}

	p := wantProblem(t, f.patch(id, map[string]any{
		"version": 1, "rule": badRule, "sms_body": "Merhaba {{surname}}", "email_subject": strings.Repeat("a", 81), "email_body": "gövde",
	}), http.StatusUnprocessableEntity, "invalid_draft")

	for _, want := range []issueJSON{
		{Field: "rule.conditions[0].field", Code: "unknown_field"},
		{Field: "sms_body", Code: "unknown_variable"},
		{Field: "email_subject", Code: "too_long"},
	} {
		if !hasIssue(p.Issues, want.Field, want.Code) {
			t.Errorf("issues = %+v, want one on %s with code %s", p.Issues, want.Field, want.Code)
		}
	}
	for _, i := range p.Issues {
		if i.Message == "" {
			t.Errorf("issue %+v has no message", i)
		}
	}
}

func TestPatch_AnInvalidRuleNeverReachesTheCRM(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)
	badRule := segment.Rule{Conditions: []segment.Condition{{Type: "sql", Op: "in"}}}

	wantProblem(t, f.patch(id, map[string]any{"version": 1, "rule": badRule}), http.StatusUnprocessableEntity, "invalid_draft")

	if got := f.crm.asked(); len(got) != 0 {
		t.Errorf("the CRM was asked about a rule the catalog refused: %v", got)
	}
}

func TestPatch_StaleVersionAndNonDraftAreConflicts(t *testing.T) {
	t.Run("a stale version", func(t *testing.T) {
		f := newFixture(t)
		id := mustParse(t, f.create("brief").ID)
		f.patch(id, map[string]any{"version": 1, "name": "ilk"})

		wantProblem(t, f.patch(id, map[string]any{"version": 1, "name": "ikinci"}), http.StatusConflict, "conflict")

		if got := f.campaign(id); got.Name != "ilk" || got.Version != 2 {
			t.Errorf("a stale edit changed the campaign: name %q, version %d", got.Name, got.Version)
		}
		if n := metric(t, f, "campaign_api_draft_edits_total", map[string]string{"op": "patch", "result": "conflict"}); n != 1 {
			t.Errorf("draft edits conflict = %v, want 1", n)
		}
	})

	t.Run("a stale edit is refused before it is validated or counted", func(t *testing.T) {
		f := newFixture(t)
		id := mustParse(t, f.create("brief").ID)
		f.patch(id, map[string]any{"version": 1, "name": "ilk"})
		asked := len(f.crm.asked())

		// The body is invalid too, but the marketer must learn first that
		// they are editing an old copy: fixing the copy would not help.
		wantProblem(t, f.patch(id, map[string]any{"version": 1, "rule": istanbul("İstanbul"), "sms_body": "Merhaba {{surname}}"}), http.StatusConflict, "conflict")

		if got := len(f.crm.asked()); got != asked {
			t.Errorf("the CRM was asked to count for an edit that was already stale (%d calls before, %d after)", asked, got)
		}
	})

	t.Run("a campaign that is no longer a draft", func(t *testing.T) {
		f := newFixture(t)
		c := f.seed(1, nil)
		err := f.env.Store.InTx(t.Context(), func(tx pgx.Tx) error {
			return f.env.Store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
		})
		if err != nil {
			t.Fatal(err)
		}
		approving := f.campaign(c.ID)

		wantProblem(t, f.patch(c.ID, map[string]any{"version": approving.Version, "name": "late"}), http.StatusConflict, "conflict")

		if got := f.campaign(c.ID); got.Name != c.Name {
			t.Errorf("an edit of an approving campaign changed its name to %q", got.Name)
		}
	})

	t.Run("an edit that lands between the read and the write", func(t *testing.T) {
		f := newFixture(t)
		c := f.seed(1, nil)
		f.spy.mu.Lock()
		f.spy.afterGetOnce = func() {
			if _, err := f.env.Store.UpdateDraft(t.Context(), c.ID, 1, domain.Draft{Name: "someone else"}); err != nil {
				t.Errorf("the competing edit failed: %v", err)
			}
		}
		f.spy.mu.Unlock()

		wantProblem(t, f.patch(c.ID, map[string]any{"version": 1, "name": "mine"}), http.StatusConflict, "conflict")

		if got := f.campaign(c.ID); got.Name != "someone else" {
			t.Errorf("name = %q, want the competing edit to stand", got.Name)
		}
	})
}

func TestPatch_UnknownOrMalformedCampaignIsNotFound(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		wantProblem(t, f.do(http.MethodPatch, "/v1/campaigns/"+id, map[string]any{"version": 1, "name": "x"}), http.StatusNotFound, "not_found")
	}
}

func TestPatch_CRMFailureIsServiceUnavailableAndSavesNothing(t *testing.T) {
	failures := []struct {
		name string
		err  error
	}{
		{"unreachable", &crmclient.UnavailableError{Err: errors.New("dial tcp 10.1.2.3:8070: connection refused")}},
		{"refusing our token", &crmclient.RequestError{Status: 401, Code: "unauthorized", Detail: "bad token 10.1.2.3"}},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.script(func(segment.Rule) (crmclient.Count, error) { return crmclient.Count{}, tt.err })
			id := mustParse(t, f.create("brief").ID)

			rec := f.patch(id, map[string]any{"version": 1, "rule": istanbul("İstanbul"), "sms_body": goodSMS})

			wantProblem(t, rec, http.StatusServiceUnavailable, "unavailable")
			if strings.Contains(rec.Body.String(), "10.1.2.3") {
				t.Errorf("the response leaks the CRM's error text: %s", rec.Body)
			}
			if got := f.campaign(id); got.Version != 1 || got.SMSBody != "" || got.Rule != nil {
				t.Errorf("a failed count changed the campaign: %+v", got)
			}
			if n := metric(t, f, "campaign_api_draft_edits_total", map[string]string{"op": "patch", "result": "unavailable"}); n != 1 {
				t.Errorf("draft edits unavailable = %v, want 1", n)
			}
		})
	}
}

func TestPatch_RefusesMalformedRequests(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)
	tests := []struct {
		name       string
		body       any
		want       int
		code       string
		field, why string
	}{
		{"no version", `{"name":"x"}`, http.StatusUnprocessableEntity, "invalid_request", "version", "required"},
		{"version 0", `{"version":0}`, http.StatusUnprocessableEntity, "invalid_request", "version", "out_of_range"},
		{"an unknown field", `{"version":1,"status":"sending"}`, http.StatusBadRequest, "invalid_request", "", ""},
		{"a field of the wrong type", `{"version":"1"}`, http.StatusBadRequest, "invalid_request", "", ""},
		{"a rule with an unknown key", `{"version":1,"rule":{"conditions":[],"sql":"drop"}}`, http.StatusBadRequest, "invalid_request", "", ""},
		{"no body", nil, http.StatusUnsupportedMediaType, "invalid_request", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := wantProblem(t, f.patch(id, tt.body), tt.want, tt.code)

			if tt.field != "" && (len(p.Errors) != 1 || p.Errors[0].Field != tt.field || p.Errors[0].Code != tt.why) {
				t.Errorf("errors = %+v, want one on %s with code %s", p.Errors, tt.field, tt.why)
			}
		})
	}
	if got := f.campaign(id); got.Version != 1 {
		t.Errorf("a malformed request changed the campaign: version %d", got.Version)
	}
}

func metric(t *testing.T, f *fixture, name string, labels map[string]string) float64 {
	t.Helper()
	return campaigntest.Metric(t, f.reg, name, labels)
}
