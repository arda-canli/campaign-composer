package domain

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// Campaign is a marketer's campaign: the brief, what Claude proposed, and
// where sending stands. Text fields that are not set yet are empty strings;
// the store maps them to SQL NULL.
type Campaign struct {
	// ID is a UUIDv7, so IDs sort by creation time.
	ID     uuid.UUID
	Name   string
	Brief  string
	Status CampaignStatus

	// Rule is the normalised audience rule, nil until one is proposed.
	Rule            *segment.Rule
	RuleDescription string

	SMSBody      string
	EmailSubject string
	EmailBody    string

	// Language is the language the primary copy is written in ("tr" or "en"),
	// or "" when unknown (a campaign from before languages were recorded).
	Language string
	// AltCopy is the optional copy in the other language, nil when there is
	// none. It never enables a channel: EnabledChannels looks at the primary
	// copy only.
	AltCopy *AltCopy

	// Audience is the last count shown to the marketer, nil until counted.
	Audience *Audience
	// ScheduledAudience is the estimate taken when the campaign was scheduled,
	// kept beside the fresh count that replaces Audience when it starts, so
	// the report can show both. Nil unless the campaign was scheduled.
	ScheduledAudience *Audience

	ApprovedBy string
	ApprovedAt *time.Time

	// MaterializeCursor is owned by the materialise job: its progress per
	// channel, as JSON. It is never nil after a read.
	MaterializeCursor json.RawMessage
	MaterializedAt    *time.Time
	CompletedAt       *time.Time
	FailureReason     string

	// SendAt is when a scheduled campaign is due to start, nil for one that is
	// not scheduled. ScheduleID names that scheduling: the materialise jobs
	// carry it, so a job left over from an earlier scheduling is told apart.
	// Both stay set while the campaign is approving (the second channel's job
	// needs the id) and are cleared when it goes back to a draft.
	SendAt     *time.Time
	ScheduleID *uuid.UUID

	// ComposeLeaseUntil is when the lease of a compose run on this draft
	// lapses unless renewed; nil when no run has ever held it. The value of a
	// finished run is cleared, but a lease that lapsed by itself stays here, in
	// the past. A reader asks Composing, not whether the field is set.
	ComposeLeaseUntil *time.Time

	// Version is bumped by every draft edit and every status change, so an
	// editor holding a stale copy is refused instead of overwriting.
	Version   int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Composing reports whether a compose run holds the campaign at now. The lease
// is live up to and including its deadline, the same boundary the store uses to
// refuse a competing run or a manual edit, so "composing" is never reported
// false at an instant when an edit is still refused.
func (c Campaign) Composing(now time.Time) bool { return leaseLive(c.ComposeLeaseUntil, now) }

// Composing is Campaign.Composing for the list view.
func (s CampaignSummary) Composing(now time.Time) bool { return leaseLive(s.ComposeLeaseUntil, now) }

func leaseLive(until *time.Time, now time.Time) bool { return until != nil && !until.Before(now) }

// EnabledChannels lists the channels that have copy, SMS first. A channel is on
// as soon as any of its fields has text, which is how approval decides too, so
// a half-written email is an unfinished email that approval reports and not a
// campaign quietly sent on SMS alone. The list is never nil: JSON null would
// force every consumer to guard it.
//
// The campaign list works out the same rule in SQL (store.listCampaignsQuery),
// and a store test pins the two to agree.
func EnabledChannels(smsBody, emailSubject, emailBody string) []Channel {
	out := []Channel{}
	if strings.TrimSpace(smsBody) != "" {
		out = append(out, ChannelSMS)
	}
	if strings.TrimSpace(emailSubject) != "" || strings.TrimSpace(emailBody) != "" {
		out = append(out, ChannelEmail)
	}
	return out
}

// Audience is the size of the audience at the moment it was counted.
type Audience struct {
	Total int `json:"total"`
	SMS   int `json:"sms"`
	Email int `json:"email"`
	// Both is how many consented to both channels, as the CRM counted it. It
	// is nil for an audience stored before the overlap was counted: unknown is
	// not zero, and it cannot be worked out from the other numbers, because
	// the audience also holds people with no consent at all.
	Both *int `json:"both"`
	// MaxFirstNameLen is the longest first name in the audience per channel,
	// which the worst-case length check (C1) needs.
	MaxFirstNameLen ChannelInts `json:"max_first_name_len"`
	// NonGSMNames is how many of the consented people per channel have a first
	// name with a character outside GSM-7, whose SMS is therefore UCS-2. It is
	// nil for an audience stored before the CRM counted them: unknown is not
	// zero, and a reader sizing an SMS assumes the safer UCS-2.
	NonGSMNames *ChannelInts `json:"non_gsm_names"`
	// Languages splits the consented audience by language, as the CRM counted
	// it. It is nil, and "null" on the wire, for an audience stored before the
	// CRM reported it (or counted by a CRM that did not send it): unknown is
	// not "nobody speaks anything", and a reader must not treat it as empty.
	Languages []LanguageCount `json:"languages"`
}

// LanguageCount is one language's share of an audience.
type LanguageCount struct {
	Language string `json:"language"`
	Total    int    `json:"total"`
	SMS      int    `json:"sms"`
	Email    int    `json:"email"`
}

// ChannelInts holds one number per channel.
type ChannelInts struct {
	SMS   int `json:"sms"`
	Email int `json:"email"`
}

// CampaignSummary is the list view of a campaign.
type CampaignSummary struct {
	ID       uuid.UUID
	Name     string
	Status   CampaignStatus
	Audience *Audience
	// FailureReason is as on Campaign.
	FailureReason string
	// SendAt is as on Campaign.
	SendAt *time.Time
	// Channels are the channels with copy (SMS first), worked out where the
	// copy is stored so the list never carries the texts. Never nil.
	Channels []Channel
	// HasRule says an audience rule is saved. Audience is the count of it, and
	// says nothing about a rule that was never counted.
	HasRule bool
	// ComposeLeaseUntil is as on Campaign.
	ComposeLeaseUntil *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Draft is what an edit of a draft campaign may change. UpdateDraft replaces
// all of these at once, so a caller edits by reading the campaign, changing
// the fields it means to and writing the whole draft back; the version check
// makes that read-modify-write safe.
type Draft struct {
	Name            string
	Rule            *segment.Rule
	RuleDescription string
	SMSBody         string
	EmailSubject    string
	EmailBody       string
	// Language and AltCopy are as on Campaign. Like the other copy fields they
	// are replaced as a whole: a nil AltCopy clears a stored one.
	Language string
	AltCopy  *AltCopy
	Audience *Audience
	// Brief, when set, replaces the campaign's brief. It applies only while
	// Claude has not drafted from it (the campaign has no conversation).
	Brief *string
}

// CampaignPatch is what a status transition may set along the way. A nil or
// empty field leaves the stored value alone.
type CampaignPatch struct {
	ApprovedBy        *string
	ApprovedAt        *time.Time
	Audience          *Audience
	MaterializeCursor json.RawMessage
	MaterializedAt    *time.Time
	CompletedAt       *time.Time
	FailureReason     *string
	// ClearFailureReason sets the failure reason to NULL (FailureReason wins
	// when both are given). A nil FailureReason leaves the stored one alone, so
	// this is the only way a transition can drop a reason left by a schedule
	// that could not start.
	ClearFailureReason bool
}
