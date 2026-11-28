package api_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

const (
	rawPhone      = "+905551234567"
	maskedPhone   = "+90555*****67"
	rawEmail      = "elif.kaya@example.com"
	maskedEmail   = "e***@example.com"
	smsTemplate   = "Merhaba {{first_name}}, %30 indirim seni bekliyor"
	subjectTpl    = "Sepetin seni bekliyor, {{first_name}}"
	emailBodyTpl  = "Selam {{first_name}},\n\nSepetindeki ürünler için %30 indirim."
	providerIDSMS = "SM0123456789"
)

// sendingWithCopy is a campaign with copy that has been approved and is now
// sending, so its messages exist.
func (f *fixture) sendingWithCopy(n uint) domain.Campaign {
	f.t.Helper()
	c := f.seed(n, func(c *domain.Campaign) {
		c.SMSBody, c.EmailSubject, c.EmailBody = smsTemplate, subjectTpl, emailBodyTpl
	})
	for _, step := range [][2]domain.CampaignStatus{{domain.StatusDraft, domain.StatusApproving}, {domain.StatusApproving, domain.StatusSending}} {
		err := f.env.Store.InTx(f.t.Context(), func(tx pgx.Tx) error {
			return f.env.Store.TransitionCampaign(f.t.Context(), tx, c.ID, step[0], step[1], domain.CampaignPatch{})
		})
		if err != nil {
			f.t.Fatal(err)
		}
	}
	return f.campaign(c.ID)
}

// recipient is message n of campaign c to a real-looking address, so a leak
// of either is recognisable.
func (f *fixture) recipient(c domain.Campaign, n uint, ch domain.Channel, state domain.MessageState) domain.Message {
	f.t.Helper()
	m := campaigntest.Message(c.ID, n, ch, state)
	m.Vars = map[string]string{"first_name": "Elif"}
	m.Address = rawPhone
	if ch == domain.ChannelEmail {
		m.Address = rawEmail
	}
	f.env.Insert(f.t, m)
	return m
}

type messagesJSON struct {
	Messages []messageJSON `json:"messages"`
	Next     *string       `json:"next"`
}

type messageJSON struct {
	ID         string  `json:"id"`
	Channel    string  `json:"channel"`
	State      string  `json:"state"`
	Attempts   int     `json:"attempts"`
	To         string  `json:"to"`
	FirstName  string  `json:"first_name"`
	ErrorCode  *string `json:"error_code"`
	QueuedAt   string  `json:"queued_at"`
	AcceptedAt *string `json:"accepted_at"`
	FinishedAt *string `json:"finished_at"`
}

var messageRowKeys = []string{"id", "channel", "state", "attempts", "to", "first_name", "error_code", "queued_at", "accepted_at", "finished_at"}

type detailJSON struct {
	messageJSON
	ProviderMessageID *string           `json:"provider_message_id"`
	ErrorDetail       *string           `json:"error_detail"`
	Rendered          map[string]string `json:"rendered"`
	Events            []struct {
		EventID    string `json:"event_id"`
		Status     string `json:"status"`
		Outcome    string `json:"outcome"`
		OccurredAt string `json:"occurred_at"`
		ReceivedAt string `json:"received_at"`
	} `json:"events"`
	IdempotencyKey string  `json:"idempotency_key"`
	Language       *string `json:"language"`
	CopyLanguage   *string `json:"copy_language"`
}

var detailKeys = sorted(append([]string{"provider_message_id", "error_detail", "rendered", "events", "idempotency_key", "attempt_log", "language", "copy_language"}, messageRowKeys...)...)

func idsOf(rows []messageJSON) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

// Row 8: the message list.
func TestMessages_FilterByChannelAndStateWithTheAddressMasked(t *testing.T) {
	f := newFixture(t)
	c, other := f.sendingWithCopy(1), f.sendingWithCopy(2)
	var smsDelivered, smsFailed, emailQueued, emailDelivered []string
	for n := uint(0); n < 2; n++ {
		smsDelivered = append(smsDelivered, f.recipient(c, n, domain.ChannelSMS, domain.StateDelivered).ID.String())
		emailQueued = append(emailQueued, f.recipient(c, 10+n, domain.ChannelEmail, domain.StateQueued).ID.String())
	}
	failed := campaigntest.Message(c.ID, 20, domain.ChannelSMS, domain.StateFailed)
	failed.Address, failed.ErrorCode = rawPhone, "provider_rejected"
	f.env.Insert(t, failed)
	smsFailed = append(smsFailed, failed.ID.String())
	emailDelivered = append(emailDelivered, f.recipient(c, 30, domain.ChannelEmail, domain.StateDelivered).ID.String())
	f.recipient(other, 0, domain.ChannelSMS, domain.StateDelivered)

	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{"everything", "", slices.Concat(smsDelivered, smsFailed, emailQueued, emailDelivered)},
		{"one channel", "?channel=sms", slices.Concat(smsDelivered, smsFailed)},
		{"one state", "?state=delivered", slices.Concat(smsDelivered, emailDelivered)},
		{"a channel and a state", "?channel=email&state=queued", emailQueued},
		{"nothing matches", "?channel=email&state=failed", nil},
		// The documented URL shape has the filters present and empty.
		{"empty filters mean everything", "?channel=&state=&limit=&before=", slices.Concat(smsDelivered, smsFailed, emailQueued, emailDelivered)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/messages"+tt.query, nil)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
			}
			got := decode[messagesJSON](t, rec)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			slices.Reverse(want)
			if diff := cmp.Diff(want, idsOf(got.Messages), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("message ids, highest first (-want +got):\n%s", diff)
			}
			if got.Messages == nil {
				t.Errorf("messages must be an array, never null")
			}
			for _, banned := range []string{rawPhone, rawEmail} {
				if strings.Contains(rec.Body.String(), banned) {
					t.Errorf("the response contains the unmasked address %s: %s", banned, rec.Body)
				}
			}
		})
	}
}

func TestMessages_RowsCarryTheMaskedAddressAndTheLifecycle(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	sms := f.recipient(c, 1, domain.ChannelSMS, domain.StateQueued)
	f.recipient(c, 2, domain.ChannelEmail, domain.StateQueued)
	accepted := campaigntest.Message(c.ID, 3, domain.ChannelSMS, domain.StateQueued)
	accepted.Address = rawPhone
	f.env.Accept(t, accepted, providerIDSMS, epoch.Add(5*time.Second))
	failed := campaigntest.Message(c.ID, 4, domain.ChannelSMS, domain.StateFailed)
	failed.Address, failed.ErrorCode = rawPhone, "provider_rejected"
	f.env.Insert(t, failed)

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/messages", nil)

	got := map[string]messageJSON{}
	for _, m := range decode[messagesJSON](t, rec).Messages {
		got[m.ID] = m
	}
	if m := got[sms.ID.String()]; m.To != maskedPhone || m.FirstName != "Elif" || m.Channel != "sms" || m.State != "queued" ||
		m.QueuedAt != rfc3339(epoch) || m.ErrorCode != nil || m.AcceptedAt != nil || m.FinishedAt != nil || m.Attempts != 0 {
		t.Errorf("queued SMS row = %+v, want masked %s and no lifecycle yet", m, maskedPhone)
	}
	emailID := domain.MessageID(c.ID, campaigntest.SeqID(1_000_002), domain.ChannelEmail).String()
	if m := got[emailID]; m.To != maskedEmail || m.Channel != "email" {
		t.Errorf("email row = %+v, want masked %s", m, maskedEmail)
	}
	if m := got[accepted.ID.String()]; m.State != "accepted" || m.AcceptedAt == nil || *m.AcceptedAt != rfc3339(epoch.Add(5*time.Second)) {
		t.Errorf("accepted row = %+v, want accepted_at %s", m, rfc3339(epoch.Add(5*time.Second)))
	}
	if m := got[failed.ID.String()]; m.State != "failed" || m.ErrorCode == nil || *m.ErrorCode != "provider_rejected" || m.FinishedAt == nil {
		t.Errorf("failed row = %+v, want its error code and finish time", m)
	}
	if diff := cmp.Diff(sorted(messageRowKeys...), keysOfFirst(t, rec.Body.Bytes(), "messages")); diff != "" {
		t.Errorf("keys of a MessageRow (-want +got):\n%s", diff)
	}
}

func TestMessages_KeysetPagingWalksEveryMessageOnce(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	var all []string
	for n := uint(0); n < 7; n++ {
		all = append(all, f.recipient(c, n, domain.ChannelSMS, domain.StateQueued).ID.String())
	}
	slices.Sort(all)
	slices.Reverse(all)

	var walked []string
	path := "/v1/campaigns/" + c.ID.String() + "/messages?limit=3"
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging never ended")
		}
		got := decode[messagesJSON](t, f.do(http.MethodGet, path, nil))
		walked = append(walked, idsOf(got.Messages)...)
		if got.Next == nil {
			break
		}
		if last := got.Messages[len(got.Messages)-1].ID; *got.Next != last {
			t.Errorf("next = %q, want the last id of the page, %q", *got.Next, last)
		}
		path = "/v1/campaigns/" + c.ID.String() + "/messages?limit=3&before=" + url.QueryEscape(*got.Next)
	}

	if diff := cmp.Diff(all, walked); diff != "" {
		t.Errorf("walked ids (-want +got):\n%s", diff)
	}
}

func TestMessages_RefusesBadFiltersAndUnknownCampaigns(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	base := "/v1/campaigns/" + c.ID.String() + "/messages"

	for _, tt := range []struct{ query, field, code string }{
		{"?channel=fax", "channel", "invalid"},
		{"?state=lost", "state", "invalid"},
		{"?limit=0", "limit", "out_of_range"},
		{"?limit=201", "limit", "out_of_range"},
		{"?limit=x", "limit", "invalid"},
		{"?before=zzz", "before", "invalid"},
	} {
		p := wantProblem(t, f.do(http.MethodGet, base+tt.query, nil), http.StatusUnprocessableEntity, "invalid_request")
		if len(p.Errors) != 1 || p.Errors[0].Field != tt.field || p.Errors[0].Code != tt.code {
			t.Errorf("%s: errors = %+v, want one on %s with code %s", tt.query, p.Errors, tt.field, tt.code)
		}
	}
	if rec := f.do(http.MethodGet, base+"?limit=200", nil); rec.Code != http.StatusOK {
		t.Errorf("limit=200: status = %d, want 200", rec.Code)
	}
	wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+uuid.NewString()+"/messages", nil), http.StatusNotFound, "not_found")
	wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/not-a-uuid/messages", nil), http.StatusNotFound, "not_found")
}

// Row 8: one message's timeline.
func TestMessageDetail_RendersForTheRecipientAndListsEventsOldestFirst(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	m := campaigntest.Message(c.ID, 1, domain.ChannelSMS, domain.StateQueued)
	m.Address, m.Vars = rawPhone, map[string]string{"first_name": "Şebnem"}
	f.env.Accept(t, m, providerIDSMS, epoch.Add(5*time.Second))
	// The delivered report arrives first and wins; the undelivered one claims
	// an earlier moment but arrives later, so it is stale. Oldest first is by
	// when it happened.
	delivered := store.DeliveryEvent{EventID: "evt_1_delivered", ProviderMessageID: providerIDSMS, MessageID: m.ID, Channel: m.Channel,
		Status: domain.StateDelivered, OccurredAt: epoch.Add(30 * time.Second)}
	undelivered := store.DeliveryEvent{EventID: "evt_1_undelivered", ProviderMessageID: providerIDSMS, MessageID: m.ID, Channel: m.Channel,
		Status: domain.StateUndelivered, ErrorCode: "30003", OccurredAt: epoch.Add(10 * time.Second)}
	f.env.Clock.Set(epoch.Add(time.Minute))
	f.applyEvent(delivered)
	f.env.Clock.Set(epoch.Add(2 * time.Minute))
	f.applyEvent(undelivered)

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/messages/"+m.ID.String(), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[detailJSON](t, rec)
	if got.ID != m.ID.String() || got.IdempotencyKey != m.ID.String() {
		t.Errorf("id, idempotency_key = %q, %q; want both %q", got.ID, got.IdempotencyKey, m.ID)
	}
	if got.To != maskedPhone || got.FirstName != "Şebnem" || got.State != "delivered" || got.Channel != "sms" {
		t.Errorf("row part = %+v", got.messageJSON)
	}
	if got.ProviderMessageID == nil || *got.ProviderMessageID != providerIDSMS || got.ErrorDetail != nil {
		t.Errorf("provider_message_id, error_detail = %v, %v", got.ProviderMessageID, got.ErrorDetail)
	}
	if diff := cmp.Diff(map[string]string{"sms_body": "Merhaba Şebnem, %30 indirim seni bekliyor"}, got.Rendered); diff != "" {
		t.Errorf("rendered for this recipient (-want +got):\n%s", diff)
	}
	type event = struct {
		EventID    string `json:"event_id"`
		Status     string `json:"status"`
		Outcome    string `json:"outcome"`
		OccurredAt string `json:"occurred_at"`
		ReceivedAt string `json:"received_at"`
	}
	wantEvents := []event{
		{"evt_1_undelivered", "undelivered", "stale", rfc3339(epoch.Add(10 * time.Second)), rfc3339(epoch.Add(2 * time.Minute))},
		{"evt_1_delivered", "delivered", "applied", rfc3339(epoch.Add(30 * time.Second)), rfc3339(epoch.Add(time.Minute))},
	}
	if diff := cmp.Diff(wantEvents, got.Events); diff != "" {
		t.Errorf("events, oldest first (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(detailKeys, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys of a MessageDetail (-want +got):\n%s", diff)
	}
	if strings.Contains(rec.Body.String(), rawPhone) {
		t.Errorf("the detail contains the unmasked number: %s", rec.Body)
	}
}

func (f *fixture) applyEvent(ev store.DeliveryEvent) {
	f.t.Helper()
	if _, err := f.env.Store.ApplyDeliveryEvent(f.t.Context(), ev); err != nil {
		f.t.Fatalf("ApplyDeliveryEvent: %v", err)
	}
}

func TestMessageDetail_EmailRendersSubjectAndBodyAndAnEmptyTimelineIsAnArray(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	m := f.recipient(c, 1, domain.ChannelEmail, domain.StateQueued)

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/messages/"+m.ID.String(), nil)

	got := decode[detailJSON](t, rec)
	want := map[string]string{"email_subject": "Sepetin seni bekliyor, Elif", "email_body": "Selam Elif,\n\nSepetindeki ürünler için %30 indirim."}
	if diff := cmp.Diff(want, got.Rendered); diff != "" {
		t.Errorf("rendered (-want +got):\n%s", diff)
	}
	if got.Events == nil || len(got.Events) != 0 || !strings.Contains(rec.Body.String(), `"events":[]`) {
		t.Errorf("events = %v, want an empty array: %s", got.Events, rec.Body)
	}
	if got.To != maskedEmail {
		t.Errorf("to = %q, want %q", got.To, maskedEmail)
	}
}

func TestMessageDetail_ErrorDetailNeverCarriesTheAddress(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	m := campaigntest.Message(c.ID, 1, domain.ChannelSMS, domain.StateFailed)
	m.Address, m.ErrorCode, m.ErrorDetail = rawPhone, "provider_rejected", "provider says: "+rawPhone+" is not a valid mobile number"
	f.env.Insert(t, m)

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/messages/"+m.ID.String(), nil)

	got := decode[detailJSON](t, rec)
	if got.ErrorDetail == nil || *got.ErrorDetail != "provider says: "+maskedPhone+" is not a valid mobile number" {
		t.Errorf("error_detail = %v, want the provider's text with the number masked", got.ErrorDetail)
	}
	if strings.Contains(rec.Body.String(), rawPhone) {
		t.Errorf("the response contains the unmasked number: %s", rec.Body)
	}
}

func TestMessageDetail_AnotherCampaignsMessageIsNotFound(t *testing.T) {
	f := newFixture(t)
	mine, theirs := f.sendingWithCopy(1), f.sendingWithCopy(2)
	f.recipient(mine, 1, domain.ChannelSMS, domain.StateQueued)
	foreign := f.recipient(theirs, 1, domain.ChannelSMS, domain.StateQueued)

	for name, path := range map[string]string{
		"a message of another campaign": "/v1/campaigns/" + mine.ID.String() + "/messages/" + foreign.ID.String(),
		"an unknown message":            "/v1/campaigns/" + mine.ID.String() + "/messages/" + uuid.NewString(),
		"a malformed message id":        "/v1/campaigns/" + mine.ID.String() + "/messages/nope",
		"a malformed campaign id":       "/v1/campaigns/nope/messages/" + foreign.ID.String(),
	} {
		t.Run(name, func(t *testing.T) {
			rec := f.do(http.MethodGet, path, nil)

			wantProblem(t, rec, http.StatusNotFound, "not_found")
			if strings.Contains(rec.Body.String(), foreign.ID.String()) && name == "a message of another campaign" {
				t.Errorf("the 404 must not confirm the message exists elsewhere: %s", rec.Body)
			}
		})
	}
}

func TestMessageDetail_ACampaignWhoseCopyNoLongerParsesStillShowsTheTimeline(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	m := f.recipient(c, 1, domain.ChannelSMS, domain.StateQueued)
	// Approval validates every template, so this is data changed behind its back.
	if _, err := f.env.Pool.Exec(t.Context(), `UPDATE campaigns SET sms_body = 'Merhaba {{first_name' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/messages/"+m.ID.String(), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body)
	}
	if got := decode[detailJSON](t, rec); len(got.Rendered) != 0 || !strings.Contains(rec.Body.String(), `"rendered":{}`) {
		t.Errorf("rendered = %v, want an empty object when the copy does not parse", got.Rendered)
	}
}
