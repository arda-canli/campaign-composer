package api

import (
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The JSON shapes of the API. They are the contract the Vue app is built
// against (docs/plan/tasks/T6b2-campaign-api.md), so they are written out here
// rather than derived from the domain types, and tests pin their keys.
//
// Absent values are null (a time, the rule, the audience, the approver, the
// failure reason) except the marketer's copy fields and the rule description,
// which are empty strings: they are what a text input shows.

// campaignView is a campaign in full.
type campaignView struct {
	ID              uuid.UUID             `json:"id"`
	Name            string                `json:"name"`
	Brief           string                `json:"brief"`
	Status          domain.CampaignStatus `json:"status"`
	Version         int                   `json:"version"`
	Rule            *segment.Rule         `json:"rule"`
	RuleDescription string                `json:"rule_description"`
	SMSBody         string                `json:"sms_body"`
	EmailSubject    string                `json:"email_subject"`
	EmailBody       string                `json:"email_body"`
	// Channels are the channels whose copy is non-empty.
	Channels []domain.Channel `json:"channels"`
	Audience *domain.Audience `json:"audience"`
	// ScheduledAudience is the estimate counted when the campaign was
	// scheduled; Audience is the fresh count once it starts. Null for a
	// campaign that was never scheduled.
	ScheduledAudience *domain.Audience `json:"scheduled_audience"`
	ApprovedBy        *string          `json:"approved_by"`
	ApprovedAt        *time.Time       `json:"approved_at"`
	// SendAt is when a scheduled campaign starts; null for any other.
	SendAt         *time.Time    `json:"send_at"`
	MaterializedAt *time.Time    `json:"materialized_at"`
	CompletedAt    *time.Time    `json:"completed_at"`
	FailureReason  *string       `json:"failure_reason"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
	Counts         domain.Counts `json:"counts"`
	// Composing says that a compose run holds the draft right now: the editor
	// and the approve button are off until it ends.
	Composing bool `json:"composing"`
	// Language is the language the main copy is written in, null when unknown;
	// AltCopy is the copy in the other language, null when there is none (D-024).
	Language *string         `json:"language"`
	AltCopy  *domain.AltCopy `json:"alt_copy"`
	// PendingQuestion is the question Claude asked and the marketer has not
	// answered, so a reload still shows it. It is null where nobody asked, while
	// a run is working on the answer, and in every answer that does not read it
	// (see attachPendingQuestion). It is model text, for the signed-in marketer.
	PendingQuestion *string `json:"pending_question"`
}

// newCampaignView builds the view of c. counts are the campaign's message
// counts; a draft has no messages, so its callers pass domain.NewCounts(). now
// is the API's clock, which decides whether the compose lease is still live.
func newCampaignView(c domain.Campaign, counts domain.Counts, now time.Time) campaignView {
	return campaignView{
		ID: c.ID, Name: c.Name, Brief: c.Brief, Status: c.Status, Version: c.Version,
		Rule: c.Rule, RuleDescription: c.RuleDescription,
		SMSBody: c.SMSBody, EmailSubject: c.EmailSubject, EmailBody: c.EmailBody,
		Channels: domain.EnabledChannels(c.SMSBody, c.EmailSubject, c.EmailBody),
		Language: textPtr(c.Language), AltCopy: c.AltCopy,
		Audience: c.Audience, ScheduledAudience: c.ScheduledAudience,
		ApprovedBy: textPtr(c.ApprovedBy), ApprovedAt: c.ApprovedAt, SendAt: c.SendAt, MaterializedAt: c.MaterializedAt, CompletedAt: c.CompletedAt,
		FailureReason: textPtr(c.FailureReason),
		CreatedAt:     c.CreatedAt, UpdatedAt: c.UpdatedAt, Counts: counts, Composing: c.Composing(now),
	}
}

// textPtr maps "" to JSON null.
func textPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// summaryView is a campaign in the list.
type summaryView struct {
	ID        uuid.UUID             `json:"id"`
	Name      string                `json:"name"`
	Status    domain.CampaignStatus `json:"status"`
	Audience  *domain.Audience      `json:"audience"`
	CreatedAt time.Time             `json:"created_at"`
	UpdatedAt time.Time             `json:"updated_at"`
	// Totals are the message counts per state, across both channels.
	Totals map[domain.MessageState]int `json:"totals"`
	// Composing is as on campaignView.
	Composing bool `json:"composing"`
	// FailureReason, Channels and HasRule are what the list used to leave the
	// screens to guess. The store works them out without reading the copy, so
	// the list stays light. Channels follows the rule of campaignView.channels.
	FailureReason *string          `json:"failure_reason"`
	Channels      []domain.Channel `json:"channels"`
	HasRule       bool             `json:"has_rule"`
	// SendAt is as on campaignView.
	SendAt *time.Time `json:"send_at"`
}

func newSummaryView(s domain.CampaignSummary, counts domain.Counts, now time.Time) summaryView {
	totals := make(map[domain.MessageState]int, len(domain.AllMessageStates()))
	for _, state := range domain.AllMessageStates() {
		for _, perChannel := range counts {
			totals[state] += perChannel[state]
		}
	}
	return summaryView{
		ID: s.ID, Name: s.Name, Status: s.Status, Audience: s.Audience, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
		Totals: totals, Composing: s.Composing(now),
		FailureReason: textPtr(s.FailureReason), Channels: s.Channels, HasRule: s.HasRule, SendAt: s.SendAt,
	}
}

// campaignList is the answer to GET /v1/campaigns.
type campaignList struct {
	Campaigns []summaryView `json:"campaigns"`
	// Next is the cursor of the following page (pass it as before), null on
	// the last page.
	Next *uuid.UUID `json:"next"`
}
