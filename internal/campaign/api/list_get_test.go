package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

type listJSON struct {
	Campaigns []summaryJSON `json:"campaigns"`
	Next      *string       `json:"next"`
}

type summaryJSON struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Status    string           `json:"status"`
	Audience  *domain.Audience `json:"audience"`
	CreatedAt string           `json:"created_at"`
	UpdatedAt string           `json:"updated_at"`
	Totals    map[string]int   `json:"totals"`
	Composing bool             `json:"composing"`
	// The facts the screens used to guess (T14).
	FailureReason *string  `json:"failure_reason"`
	Channels      []string `json:"channels"`
	HasRule       bool     `json:"has_rule"`
	SendAt        *string  `json:"send_at"`
}

var summaryKeys = sorted("id", "name", "status", "audience", "created_at", "updated_at", "totals", "composing",
	"failure_reason", "channels", "has_rule", "send_at")

// seedMessages gives campaign c n messages on ch in state, for customers
// numbered from first.
func (f *fixture) seedMessages(c domain.Campaign, first uint, n int, ch domain.Channel, state domain.MessageState) []domain.Message {
	f.t.Helper()
	msgs := make([]domain.Message, n)
	for i := range msgs {
		msgs[i] = campaigntest.Message(c.ID, first+uint(i), ch, state)
	}
	f.env.Insert(f.t, msgs...)
	return msgs
}

// Row 2: the list is newest first, pages by keyset, and its totals cost one query.
func TestList_NewestFirstWithKeysetPaging(t *testing.T) {
	f := newFixture(t)
	var all []string
	for n := uint(1); n <= 5; n++ {
		all = append(all, f.seed(n, nil).ID.String())
	}
	slices.Reverse(all)

	t.Run("everything fits on one page", func(t *testing.T) {
		rec := f.do(http.MethodGet, "/v1/campaigns", nil)

		got := decode[listJSON](t, rec)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
		}
		var ids []string
		for _, c := range got.Campaigns {
			ids = append(ids, c.ID)
		}
		if diff := cmp.Diff(all, ids); diff != "" {
			t.Errorf("campaigns, newest first (-want +got):\n%s", diff)
		}
		if got.Next != nil {
			t.Errorf("next = %q, want null when the last page is reached", *got.Next)
		}
	})

	t.Run("walking the pages visits every campaign once", func(t *testing.T) {
		var walked []string
		path := "/v1/campaigns?limit=2"
		for pages := 0; ; pages++ {
			if pages > 5 {
				t.Fatal("paging never ended")
			}
			got := decode[listJSON](t, f.do(http.MethodGet, path, nil))
			for _, c := range got.Campaigns {
				walked = append(walked, c.ID)
			}
			if got.Next == nil {
				break
			}
			if last := got.Campaigns[len(got.Campaigns)-1].ID; *got.Next != last {
				t.Errorf("next = %q, want the last id of the page, %q", *got.Next, last)
			}
			path = "/v1/campaigns?limit=2&before=" + url.QueryEscape(*got.Next)
		}
		if diff := cmp.Diff(all, walked); diff != "" {
			t.Errorf("walked ids (-want +got):\n%s", diff)
		}
	})

	t.Run("a page that ends exactly at the last campaign has no next", func(t *testing.T) {
		got := decode[listJSON](t, f.do(http.MethodGet, "/v1/campaigns?limit=5", nil))

		if len(got.Campaigns) != 5 || got.Next != nil {
			t.Errorf("got %d campaigns and next %v, want 5 and null", len(got.Campaigns), got.Next)
		}
	})
}

func TestList_EmptyIsAnEmptyArrayAndNullNext(t *testing.T) {
	f := newFixture(t)

	rec := f.do(http.MethodGet, "/v1/campaigns", nil)

	if got := rec.Body.String(); got != `{"campaigns":[],"next":null}`+"\n" {
		t.Errorf("body = %q, want {\"campaigns\":[],\"next\":null}", got)
	}
}

func TestList_TotalsSumTheChannelsAndCostOneQueryForThePage(t *testing.T) {
	f := newFixture(t)
	a, b, c := f.seed(1, nil), f.seed(2, nil), f.seed(3, nil)
	f.seedMessages(a, 0, 3, domain.ChannelSMS, domain.StateDelivered)
	f.seedMessages(a, 10, 2, domain.ChannelEmail, domain.StateDelivered)
	f.seedMessages(a, 20, 1, domain.ChannelEmail, domain.StateFailed)
	f.seedMessages(b, 0, 4, domain.ChannelSMS, domain.StateQueued)
	f.spy.reset()

	rec := f.do(http.MethodGet, "/v1/campaigns", nil)

	got := decode[listJSON](t, rec)
	byID := map[string]summaryJSON{}
	for _, s := range got.Campaigns {
		byID[s.ID] = s
	}
	wantA := map[string]int{"queued": 0, "sending": 0, "accepted": 0, "delivered": 5, "undelivered": 0, "failed": 1, "skipped": 0}
	wantB := map[string]int{"queued": 4, "sending": 0, "accepted": 0, "delivered": 0, "undelivered": 0, "failed": 0, "skipped": 0}
	wantC := map[string]int{"queued": 0, "sending": 0, "accepted": 0, "delivered": 0, "undelivered": 0, "failed": 0, "skipped": 0}
	if diff := cmp.Diff(wantA, byID[a.ID.String()].Totals); diff != "" {
		t.Errorf("totals of the first campaign (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(wantB, byID[b.ID.String()].Totals); diff != "" {
		t.Errorf("totals of the second campaign (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(wantC, byID[c.ID.String()].Totals); diff != "" {
		t.Errorf("totals of a campaign with no messages, want zeros (-want +got):\n%s", diff)
	}
	// One list query and one totals query however many campaigns are on the
	// page: no per-row counting.
	if n := f.spy.count("ListCampaigns"); n != 1 {
		t.Errorf("ListCampaigns calls = %d, want 1", n)
	}
	if n := f.spy.count("TotalsForCampaigns"); n != 1 {
		t.Errorf("TotalsForCampaigns calls = %d, want exactly 1 for the whole page", n)
	}
	if n := f.spy.count("CountsByState"); n != 0 {
		t.Errorf("CountsByState calls = %d, want 0 (that is the N+1 this avoids)", n)
	}
	if diff := cmp.Diff(summaryKeys, keysOfFirst(t, rec.Body.Bytes(), "campaigns")); diff != "" {
		t.Errorf("keys of a CampaignSummary (-want +got):\n%s", diff)
	}
}

func TestList_SummaryCarriesTheAudienceAndTheStatus(t *testing.T) {
	f := newFixture(t)
	aud := domain.Audience{Total: 10, SMS: 6, Email: 8, MaxFirstNameLen: domain.ChannelInts{SMS: 9, Email: 11}}
	c := f.seed(1, func(c *domain.Campaign) { c.Audience = &aud })

	got := decode[listJSON](t, f.do(http.MethodGet, "/v1/campaigns", nil)).Campaigns[0]

	if got.Status != "draft" || got.Name != c.Name || got.CreatedAt != rfc3339(epoch) {
		t.Errorf("summary = %+v, want the campaign's name, draft and created_at", got)
	}
	if diff := cmp.Diff(&aud, got.Audience); diff != "" {
		t.Errorf("audience (-want +got):\n%s", diff)
	}
}

// T14 row 1: the list says why a campaign failed, which channels it uses (the
// rule of the detail view's channels) and whether it has a rule.
func TestList_SummaryCarriesTheFailureReasonTheChannelsAndHasRule(t *testing.T) {
	f := newFixture(t)
	rule := istanbul("İstanbul")
	f.seed(1, nil)
	f.seed(2, func(c *domain.Campaign) { c.Rule, c.SMSBody = &rule, "Merhaba {{first_name}}" })
	failed := f.seed(3, func(c *domain.Campaign) { c.Rule, c.EmailSubject, c.EmailBody = &rule, "Konu", "Gövde" })
	done := f.seed(4, func(c *domain.Campaign) {
		c.Rule, c.SMSBody, c.EmailSubject, c.EmailBody = &rule, "Merhaba", "Konu", "Gövde"
	})
	reason := "audience could not be materialised"
	move := func(id uuid.UUID, patch domain.CampaignPatch, steps ...domain.CampaignStatus) {
		from := domain.StatusDraft
		for i, to := range steps {
			p := domain.CampaignPatch{}
			if i == len(steps)-1 {
				p = patch
			}
			if err := f.env.Store.InTx(t.Context(), func(tx pgx.Tx) error {
				return f.env.Store.TransitionCampaign(t.Context(), tx, id, from, to, p)
			}); err != nil {
				t.Fatal(err)
			}
			from = to
		}
	}
	move(failed.ID, domain.CampaignPatch{FailureReason: &reason}, domain.StatusApproving, domain.StatusFailed)
	move(done.ID, domain.CampaignPatch{}, domain.StatusApproving, domain.StatusSending, domain.StatusCompleted)

	rec := f.do(http.MethodGet, "/v1/campaigns", nil)

	got := decode[listJSON](t, rec).Campaigns
	type facts struct {
		Status        string
		FailureReason *string
		Channels      []string
		HasRule       bool
	}
	var have []facts
	for _, c := range got {
		have = append(have, facts{c.Status, c.FailureReason, c.Channels, c.HasRule})
	}
	want := []facts{
		{"completed", nil, []string{"sms", "email"}, true},
		{"failed", &reason, []string{"email"}, true},
		{"draft", nil, []string{"sms"}, true},
		{"draft", nil, []string{}, false},
	}
	if diff := cmp.Diff(want, have); diff != "" {
		t.Errorf("failure_reason, channels and has_rule, newest first (-want +got):\n%s", diff)
	}
	// An empty channel list is [], not null, and no failure is null: the same
	// shape rules as the detail view.
	if body := rec.Body.String(); !strings.Contains(body, `"channels":[]`) || !strings.Contains(body, `"failure_reason":null`) {
		t.Errorf("body = %s, want an empty channels array and a null failure_reason", body)
	}
	// None of the copy, the brief or the rule travels in the list.
	for _, leak := range []string{"Merhaba", "Gövde", "Konu", "brief of", `"rule"`, `"sms_body"`} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the list carries %q: it must hold neither the copy, the brief nor the rule", leak)
		}
	}
}

func TestList_RefusesALimitOrCursorOutOfRange(t *testing.T) {
	f := newFixture(t)
	f.seed(1, nil)
	tests := []struct {
		query, field, code string
	}{
		{"limit=0", "limit", "out_of_range"},
		{"limit=-1", "limit", "out_of_range"},
		{"limit=51", "limit", "out_of_range"},
		{"limit=abc", "limit", "invalid"},
		{"before=not-a-uuid", "before", "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			p := wantProblem(t, f.do(http.MethodGet, "/v1/campaigns?"+tt.query, nil), http.StatusUnprocessableEntity, "invalid_request")

			if len(p.Errors) != 1 || p.Errors[0].Field != tt.field || p.Errors[0].Code != tt.code {
				t.Errorf("errors = %+v, want one error on %s with code %s", p.Errors, tt.field, tt.code)
			}
		})
	}
	for _, query := range []string{"limit=1", "limit=50"} {
		if rec := f.do(http.MethodGet, "/v1/campaigns?"+query, nil); rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", query, rec.Code)
		}
	}
}

// Row 3: one campaign in full.
func TestList_EmptyParametersMeanNotGiven(t *testing.T) {
	f := newFixture(t)
	f.seed(1, nil)

	rec := f.do(http.MethodGet, "/v1/campaigns?limit=&before=", nil)

	if got := decode[listJSON](t, rec); rec.Code != http.StatusOK || len(got.Campaigns) != 1 {
		t.Errorf("status = %d, %d campaigns; want 200 and the one campaign", rec.Code, len(got.Campaigns))
	}
}

func TestGet_ReturnsTheFullCampaignWithZeroFilledCounts(t *testing.T) {
	f := newFixture(t)
	rule := istanbul("İstanbul")
	aud := domain.Audience{Total: 10, SMS: 6, Email: 8, MaxFirstNameLen: domain.ChannelInts{SMS: 9, Email: 11}}
	c := f.seed(1, func(c *domain.Campaign) {
		c.Rule, c.RuleDescription, c.Audience = &rule, "city is İstanbul", &aud
		c.SMSBody, c.EmailSubject, c.EmailBody = "Merhaba {{first_name}}", "Sepetin seni bekliyor", "Gövde"
	})

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String(), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[campaignJSON](t, rec)
	if got.ID != c.ID.String() || got.Name != c.Name || got.Brief != c.Brief || got.Status != "draft" || got.Version != 1 {
		t.Errorf("identity fields = %+v", got)
	}
	if diff := cmp.Diff(&rule, got.Rule); diff != "" {
		t.Errorf("rule (-want +got):\n%s", diff)
	}
	if got.RuleDescription != "city is İstanbul" || got.SMSBody != "Merhaba {{first_name}}" ||
		got.EmailSubject != "Sepetin seni bekliyor" || got.EmailBody != "Gövde" {
		t.Errorf("description and copy = %q, %q, %q, %q", got.RuleDescription, got.SMSBody, got.EmailSubject, got.EmailBody)
	}
	if diff := cmp.Diff([]string{"sms", "email"}, got.Channels); diff != "" {
		t.Errorf("channels (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(&aud, got.Audience); diff != "" {
		t.Errorf("audience (-want +got):\n%s", diff)
	}
	for _, ch := range []string{"sms", "email"} {
		for _, s := range stateNames {
			if n, ok := got.Counts[ch][s]; !ok || n != 0 {
				t.Errorf("counts[%s][%s] = %d, present %v; want a present zero", ch, s, n, ok)
			}
		}
	}
	if diff := cmp.Diff(campaignKeys, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys of a Campaign (-want +got):\n%s", diff)
	}
}

func TestGet_CountsAndLifecycleFieldsOfASendingCampaign(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.seedMessages(c, 0, 3, domain.ChannelSMS, domain.StateDelivered)
	f.seedMessages(c, 10, 2, domain.ChannelEmail, domain.StateAccepted)
	approvedAt, materializedAt := epoch.Add(time.Minute), epoch.Add(2*time.Minute)
	approver, failure := demoName, "audience could not be materialised"
	err := f.env.Store.InTx(t.Context(), func(tx pgx.Tx) error {
		if err := f.env.Store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving,
			domain.CampaignPatch{ApprovedBy: &approver, ApprovedAt: &approvedAt}); err != nil {
			return err
		}
		return f.env.Store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusApproving, domain.StatusFailed,
			domain.CampaignPatch{MaterializedAt: &materializedAt, FailureReason: &failure})
	})
	if err != nil {
		t.Fatal(err)
	}

	got := decode[campaignJSON](t, f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String(), nil))

	if got.Status != "failed" || got.ApprovedBy == nil || *got.ApprovedBy != demoName || got.FailureReason == nil || *got.FailureReason != failure {
		t.Errorf("lifecycle = status %q, approved_by %v, failure_reason %v", got.Status, got.ApprovedBy, got.FailureReason)
	}
	if got.ApprovedAt == nil || *got.ApprovedAt != rfc3339(approvedAt) || got.MaterializedAt == nil || *got.MaterializedAt != rfc3339(materializedAt) {
		t.Errorf("approved_at, materialized_at = %v, %v; want %s, %s", got.ApprovedAt, got.MaterializedAt, rfc3339(approvedAt), rfc3339(materializedAt))
	}
	if got.CompletedAt != nil {
		t.Errorf("completed_at = %q, want null", *got.CompletedAt)
	}
	if got.Counts["sms"]["delivered"] != 3 || got.Counts["email"]["accepted"] != 2 || got.Counts["sms"]["accepted"] != 0 {
		t.Errorf("counts = %v, want sms delivered 3, email accepted 2", got.Counts)
	}
}

func TestGet_UnknownOrMalformedIDIsNotFound(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{uuid.NewString(), "not-a-uuid", "123", "00000000-0000-0000-0000-00000000000g", "{" + uuid.NewString() + "}"} {
		t.Run(id, func(t *testing.T) {
			f.spy.reset()

			wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+url.PathEscape(id), nil), http.StatusNotFound, "not_found")
		})
	}
}

// keysOfFirst returns the keys of the first element of the array under key.
func keysOfFirst(t *testing.T, raw []byte, key string) []string {
	t.Helper()
	var doc map[string][]map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc[key]) == 0 {
		t.Fatalf("no %q array in %s (%v)", key, raw, err)
	}
	keys := make([]string, 0, len(doc[key][0]))
	for k := range doc[key][0] {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// audienceKeys is the audience as the UI reads it. Both and non_gsm_names are
// always present: null says "not counted", which the screens must tell apart
// from zero.
var audienceKeys = sorted("total", "sms", "email", "both", "max_first_name_len", "non_gsm_names", "languages")

// An audience stored before the overlap was counted has no "both" in its jsonb.
// It must come back as an explicit null in the detail and in the list: unknown,
// never zero, which would tell the marketer that nobody can be reached on both
// channels.
func TestGet_AnAudienceStoredBeforeTheOverlapWasCountedReadsAsNull(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, func(c *domain.Campaign) {
		c.Audience = &domain.Audience{Total: 10, SMS: 6, Email: 8, MaxFirstNameLen: domain.ChannelInts{SMS: 9, Email: 11}}
	})
	_, err := f.env.Pool.Exec(t.Context(), `UPDATE campaigns SET audience = '{"total":10,"sms":6,"email":8,"max_first_name_len":{"sms":9,"email":11}}'::jsonb WHERE id = $1`, c.ID)
	if err != nil {
		t.Fatal(err)
	}

	detail := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String(), nil)
	list := f.do(http.MethodGet, "/v1/campaigns", nil)

	for name, rec := range map[string]*httptest.ResponseRecorder{"detail": detail, "list": list} {
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d; body: %s", name, rec.Code, rec.Body)
		}
	}
	want := &domain.Audience{Total: 10, SMS: 6, Email: 8, Both: nil, MaxFirstNameLen: domain.ChannelInts{SMS: 9, Email: 11}}
	if diff := cmp.Diff(want, decode[campaignJSON](t, detail).Audience); diff != "" {
		t.Errorf("detail audience (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(want, decode[listJSON](t, list).Campaigns[0].Audience); diff != "" {
		t.Errorf("list audience (-want +got):\n%s", diff)
	}
	for name, body := range map[string][]byte{"detail": detail.Body.Bytes(), "list": list.Body.Bytes()} {
		if !strings.Contains(string(body), `"both":null`) {
			t.Errorf("%s: the audience has no explicit \"both\":null: %s", name, body)
		}
	}
}

// The same for the names with letters outside GSM-7, which the CRM counts since
// T17: an older audience reads as unknown (null), not as "no such names", which
// would let an SMS be sized in GSM-7 when its recipients' names make it UCS-2.
func TestGet_AnAudienceStoredBeforeTheNamesWereCheckedReadsAsNull(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	_, err := f.env.Pool.Exec(t.Context(), `UPDATE campaigns SET audience = '{"total":10,"sms":6,"email":8,"both":4,"max_first_name_len":{"sms":9,"email":11}}'::jsonb WHERE id = $1`, c.ID)
	if err != nil {
		t.Fatal(err)
	}

	detail := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String(), nil)
	list := f.do(http.MethodGet, "/v1/campaigns", nil)

	for name, rec := range map[string]*httptest.ResponseRecorder{"detail": detail, "list": list} {
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d; body: %s", name, rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), `"non_gsm_names":null`) {
			t.Errorf("%s: the audience has no explicit \"non_gsm_names\":null: %s", name, rec.Body)
		}
	}
	if got := decode[campaignJSON](t, detail).Audience; got == nil || got.NonGSMNames != nil {
		t.Errorf("audience = %+v, want NonGSMNames nil (unknown)", got)
	}
}

func TestGet_ACountedAudienceCarriesItsOverlap(t *testing.T) {
	f := newFixture(t)
	both := 4
	c := f.seed(1, func(c *domain.Campaign) {
		c.Audience = &domain.Audience{Total: 10, SMS: 6, Email: 8, Both: &both, MaxFirstNameLen: domain.ChannelInts{SMS: 9, Email: 11}}
	})

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String(), nil)

	var doc struct {
		Audience map[string]json.RawMessage `json:"audience"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(doc.Audience))
	for k := range doc.Audience {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if diff := cmp.Diff(audienceKeys, keys); diff != "" {
		t.Errorf("keys of an Audience (-want +got):\n%s", diff)
	}
	if got := decode[campaignJSON](t, rec).Audience; got == nil || got.Both == nil || *got.Both != 4 {
		t.Errorf("audience = %+v, want an overlap of 4", got)
	}
}
