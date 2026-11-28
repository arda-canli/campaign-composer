package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
)

const (
	defaultMessageLimit = 50
	maxMessageLimit     = 200
)

// messageRow is one message in a list.
type messageRow struct {
	ID       uuid.UUID           `json:"id"`
	Channel  domain.Channel      `json:"channel"`
	State    domain.MessageState `json:"state"`
	Attempts int                 `json:"attempts"`
	// To is the recipient's address, masked: the marketer sees who it was
	// without the screen, the network and the logs ever holding the address.
	To         string     `json:"to"`
	FirstName  string     `json:"first_name"`
	ErrorCode  *string    `json:"error_code"`
	QueuedAt   time.Time  `json:"queued_at"`
	AcceptedAt *time.Time `json:"accepted_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

func newMessageRow(m domain.Message) messageRow {
	return messageRow{
		ID: m.ID, Channel: m.Channel, State: m.State, Attempts: m.Attempts,
		To: maskAddress(m), FirstName: m.Vars[content.VarFirstName], ErrorCode: textPtr(m.ErrorCode),
		QueuedAt: m.QueuedAt, AcceptedAt: m.AcceptedAt, FinishedAt: m.FinishedAt,
	}
}

// maskAddress hides a recipient's address the way the logs do.
func maskAddress(m domain.Message) string {
	if m.Channel == domain.ChannelEmail {
		return logging.MaskEmail(m.Address)
	}
	return logging.MaskPhone(m.Address)
}

// messageList is the answer to GET /v1/campaigns/{id}/messages.
type messageList struct {
	Messages []messageRow `json:"messages"`
	Next     *uuid.UUID   `json:"next"`
}

// listMessages pages through a campaign's messages, optionally only one
// channel and/or state.
func (a *API) listMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	q := r.URL.Query()
	var fe fieldErrors
	channel := domain.Channel(q.Get("channel"))
	if channel != "" && !channel.Valid() {
		fe.add("channel", fieldInvalid, "channel must be sms or email")
	}
	state := domain.MessageState(q.Get("state"))
	if state != "" && !validState(state) {
		fe.add("state", fieldInvalid, "state must be one of %s", joinStates())
	}
	limit := pageLimit(q, "limit", defaultMessageLimit, maxMessageLimit, &fe)
	before := pageCursor(q, &fe)
	if fe.reject(w, r) {
		return
	}

	ctx := r.Context()
	// An unknown campaign is a 404, not an empty list.
	if _, err := a.store.GetCampaign(ctx, id); err != nil {
		a.storeFailure(w, r, "list messages", "campaign", err)
		return
	}
	rows, err := a.store.ListMessages(ctx, id, channel, state, limit+1, before)
	if err != nil {
		a.storeFailure(w, r, "list messages", "campaign", err)
		return
	}
	var next *uuid.UUID
	if len(rows) > limit {
		rows = rows[:limit]
		next = &rows[limit-1].ID
	}
	out := messageList{Messages: make([]messageRow, len(rows)), Next: next}
	for i, m := range rows {
		out.Messages[i] = newMessageRow(m)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func validState(s domain.MessageState) bool {
	for _, known := range domain.AllMessageStates() {
		if s == known {
			return true
		}
	}
	return false
}

func joinStates() string {
	states := domain.AllMessageStates()
	names := make([]string, len(states))
	for i, s := range states {
		names[i] = string(s)
	}
	return strings.Join(names, ", ")
}

// messageDetail is one message with its rendered text and timeline.
type messageDetail struct {
	messageRow
	ProviderMessageID *string `json:"provider_message_id"`
	ErrorDetail       *string `json:"error_detail"`
	// Rendered is the text this recipient gets, from the campaign's templates.
	Rendered renderedView `json:"rendered"`
	// Events are the delivery reports we received, oldest first.
	Events []eventView `json:"events"`
	// IdempotencyKey is the key the send carried to the provider: the
	// message's id.
	IdempotencyKey uuid.UUID `json:"idempotency_key"`
	// Language is the recipient's language, null when it was not recorded;
	// CopyLanguage is the language of the copy they were sent (D-024), which is
	// the campaign's own when there is no alternate for them, null when that is
	// unknown too.
	Language     *string `json:"language"`
	CopyLanguage *string `json:"copy_language"`
	// AttemptLog is every call made to the messaging service for this message,
	// in order (D-020). It is not called attempts: that key is the row's
	// counter, and the screens already read it as a number.
	AttemptLog []attemptRecordView `json:"attempt_log"`
}

// renderedView holds the fields of the message's channel.
type renderedView struct {
	SMSBody      *string `json:"sms_body,omitempty"`
	EmailSubject *string `json:"email_subject,omitempty"`
	EmailBody    *string `json:"email_body,omitempty"`
}

type eventView struct {
	EventID    string              `json:"event_id"`
	Status     domain.MessageState `json:"status"`
	Outcome    string              `json:"outcome"`
	OccurredAt time.Time           `json:"occurred_at"`
	ReceivedAt time.Time           `json:"received_at"`
}

// getMessage shows one message: who, what they were sent and what happened.
func (a *API) getMessage(w http.ResponseWriter, r *http.Request) {
	campaignID, ok := parseID(r.PathValue("id"))
	messageID, ok2 := parseID(r.PathValue("mid"))
	if !ok || !ok2 {
		notFound(w, r, "message")
		return
	}
	ctx := r.Context()
	m, err := a.store.GetMessage(ctx, messageID)
	if err != nil {
		a.storeFailure(w, r, "get message", "message", err)
		return
	}
	// A message under another campaign's id is not found: the URL names the
	// campaign, and answering would confirm the message exists elsewhere.
	if m.CampaignID != campaignID {
		notFound(w, r, "message")
		return
	}
	c, err := a.store.GetCampaign(ctx, campaignID)
	if err != nil {
		a.storeFailure(w, r, "get message", "message", err)
		return
	}
	records, err := a.store.DeliveryEventsFor(ctx, messageID)
	if err != nil {
		a.storeFailure(w, r, "get message", "message", err)
		return
	}
	attempts, err := a.store.AttemptsFor(ctx, messageID)
	if err != nil {
		a.storeFailure(w, r, "get message", "message", err)
		return
	}

	detail := messageDetail{
		messageRow:        newMessageRow(m),
		ProviderMessageID: textPtr(m.ProviderMessageID),
		ErrorDetail:       textPtr(maskIn(m.ErrorDetail, m)),
		Rendered:          a.render(c, m),
		Language:          textPtr(m.Language),
		CopyLanguage:      textPtr(domain.CopyFor(c, m.Language, m.Channel).Language),
		Events:            eventViews(records),
		IdempotencyKey:    m.ID,
		AttemptLog:        attemptViews(attempts),
	}
	httpx.WriteJSON(w, http.StatusOK, detail)
}

// maskIn masks the message's address wherever text, a provider's error message
// for instance, quotes it.
func maskIn(text string, m domain.Message) string {
	if m.Address == "" {
		return text
	}
	return strings.ReplaceAll(text, m.Address, maskAddress(m))
}

// render renders the campaign's templates of the message's channel for this
// recipient, exactly as the send worker does from the same stored variables. A
// template that does not parse (approval validates them all, so this means data
// changed behind its back) leaves its field out: the rest of the timeline is
// still worth showing.
func (a *API) render(c domain.Campaign, m domain.Message) renderedView {
	var out renderedView
	one := func(src string) *string {
		tpl, issues := content.Parse(src, a.vars)
		if len(issues) > 0 {
			return nil
		}
		text := tpl.Render(m.Vars)
		return &text
	}
	// The copy this recipient is sent: the sender chooses with the same function.
	cp := domain.CopyFor(c, m.Language, m.Channel)
	if m.Channel == domain.ChannelSMS {
		out.SMSBody = one(cp.SMSBody)
	} else {
		out.EmailSubject, out.EmailBody = one(cp.EmailSubject), one(cp.EmailBody)
	}
	return out
}

// attemptRecordView is one call to the messaging service.
type attemptRecordView struct {
	Attempt    int                   `json:"attempt"`
	Outcome    domain.AttemptOutcome `json:"outcome"`
	HTTPStatus *int                  `json:"http_status"`
	ErrorCode  *string               `json:"error_code"`
	Label      string                `json:"label"`
	StartedAt  time.Time             `json:"started_at"`
	DurationMS int64                 `json:"duration_ms"`
}

func attemptViews(attempts []domain.Attempt) []attemptRecordView {
	out := make([]attemptRecordView, len(attempts))
	for i, a := range attempts {
		v := attemptRecordView{
			Attempt: a.Number, Outcome: a.Outcome, ErrorCode: textPtr(a.ErrorCode), Label: AttemptLabel(a),
			StartedAt: a.StartedAt, DurationMS: a.Duration.Milliseconds(),
		}
		if a.HTTPStatus != 0 {
			status := a.HTTPStatus
			v.HTTPStatus = &status
		}
		out[i] = v
	}
	return out
}

func eventViews(records []store.DeliveryEventRecord) []eventView {
	out := make([]eventView, len(records))
	for i, rec := range records {
		out[i] = eventView{EventID: rec.EventID, Status: rec.Status, Outcome: rec.Outcome, OccurredAt: rec.OccurredAt, ReceivedAt: rec.ReceivedAt}
	}
	return out
}
