// Package contract defines the wire types of the app <-> CRM contract (U4).
// The CRM's HTTP API implements it and the app's typed client (crmclient)
// calls it, so both depend on this one package instead of each declaring its
// own copy of the JSON. A real CRM that replaces ours would implement the same
// shapes.
package contract

import (
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The two channels a customer can consent to.
const (
	ChannelSMS   = "sms"
	ChannelEmail = "email"
)

// Limits on what one call may ask for. They bound the work a query does and
// how much personal data one answer carries; the CRM's store enforces the same
// numbers independently.
const (
	MaxSampleLimit = 10
	MaxFindLimit   = 5
	MaxExportLimit = 1000
	MaxConsentIDs  = 100
	MinQueryRunes  = 2
	MaxQueryRunes  = 100
)

// Error codes carried in problem documents (httpx.Problem.Code). The app
// reacts to these, so they are part of the contract.
const (
	CodeUnauthorized   = "unauthorized"
	CodeInvalidRequest = "invalid_request"
	// CodeInvalidRule marks a 422 whose Errors are segment.FieldErrors
	// (Field carries the rule path, e.g. "conditions[0].values[0]").
	CodeInvalidRule = "invalid_rule"
	CodeNotFound    = "not_found"
	CodeUnavailable = "unavailable"
	CodeInternal    = "internal"
)

// Codes of the per-field errors of an invalid_request problem.
const (
	FieldRequired   = "required"
	FieldOutOfRange = "out_of_range"
	FieldInvalid    = "invalid"
	FieldTooMany    = "too_many"
	FieldTooShort   = "too_short"
	FieldTooLong    = "too_long"
)

// Schema is the answer to GET /v1/audience/schema: what Claude may segment
// on, today's date for relative windows, and the scale of the customer base.
type Schema struct {
	Catalog segment.Catalog `json:"catalog"`
	// ToolSchema is the strict JSON schema of the "rule" property of Claude's
	// tools, generated from Catalog.
	ToolSchema map[string]any `json:"tool_schema"`
	// Today is the CRM's current date (UTC) as YYYY-MM-DD.
	Today     string `json:"today"`
	Customers int    `json:"customers"`
}

// RuleRequest is the body of POST /v1/audience/count.
type RuleRequest struct {
	Rule segment.Rule `json:"rule"`
}

// ChannelInts holds one number per channel.
type ChannelInts struct {
	SMS   int `json:"sms"`
	Email int `json:"email"`
}

// Count is the answer to POST /v1/audience/count: the rule as the CRM
// normalised it, in words, and how many people it reaches.
type Count struct {
	Rule        segment.Rule `json:"rule"`
	Description string       `json:"description"`
	// Total is the whole audience; SMS and Email are those of it who have
	// consented to that channel, and Both those who have consented to both.
	// Both is counted, not worked out: the audience includes people with no
	// consent at all, so sms + email - total is only a lower bound of it.
	Total int `json:"total"`
	SMS   int `json:"sms"`
	Email int `json:"email"`
	Both  int `json:"both"`
	// MaxFirstNameLen is the longest first name, in characters, among the
	// customers consented on each channel: the worst case the content limits
	// must hold for.
	MaxFirstNameLen ChannelInts `json:"max_first_name_len"`
	// NonGSMNames is how many of the customers consented on each channel have
	// a first name with a character outside the GSM-7 alphabet (ç, ğ, ı, İ,
	// ş...): an SMS to them is UCS-2, at 70 characters per part, whatever the
	// template says. The CRM always sends it. A pointer, so that an answer
	// without it (a CRM that predates the field) is told from "none": nil is
	// unknown, and a reader assumes the safer UCS-2.
	NonGSMNames *ChannelInts `json:"non_gsm_names"`
	// Languages splits the audience by language: only the languages present,
	// the largest first, then by language; the totals, SMS and Email add up to
	// the fields above. The CRM always sends it, an empty audience as []. A
	// reader that gets nil (a CRM that predates the field) has no language
	// information: unknown, not "nobody".
	Languages []LanguageCount `json:"languages"`
}

// LanguageCount is how many of the audience speak Language (Total), and how
// many of those have consented to SMS and to email.
type LanguageCount struct {
	Language string `json:"language"`
	Total    int    `json:"total"`
	SMS      int    `json:"sms"`
	Email    int    `json:"email"`
}

// SampleRequest is the body of POST /v1/audience/sample. Limit is 1 to
// MaxSampleLimit; the same Seed gives the same customers.
type SampleRequest struct {
	Rule  segment.Rule `json:"rule"`
	Limit int          `json:"limit"`
	Seed  string       `json:"seed,omitempty"`
}

// Customer is a customer as Claude may see them: email and phone masked, and
// only the last name's initial.
type Customer struct {
	ID           uuid.UUID `json:"id"`
	FirstName    string    `json:"first_name"`
	LastInitial  string    `json:"last_initial"`
	City         string    `json:"city"`
	District     string    `json:"district,omitempty"`
	Email        string    `json:"email"` // masked
	Phone        string    `json:"phone"` // masked
	SMSConsent   bool      `json:"sms_consent"`
	EmailConsent bool      `json:"email_consent"`
	// Language is the customer's language (tr or en); omitted when unknown.
	Language     string     `json:"language,omitempty"`
	LastCartAdd  *time.Time `json:"last_cart_add"`
	LastPurchase *time.Time `json:"last_purchase"`
}

// Customers is the answer to POST /v1/audience/sample and GET /v1/customers.
type Customers struct {
	Customers []Customer `json:"customers"`
}

// ExportRequest is the body of POST /v1/audience/export. After is the Next of
// the previous page, absent for the first.
type ExportRequest struct {
	Rule    segment.Rule `json:"rule"`
	Channel string       `json:"channel"`
	After   *uuid.UUID   `json:"after,omitempty"`
	Limit   int          `json:"limit"`
}

// Recipient is one send target: Address is the unmasked phone number (sms) or
// email address (email).
type Recipient struct {
	ID        uuid.UUID `json:"id"`
	FirstName string    `json:"first_name"`
	Address   string    `json:"address"`
	Language  string    `json:"language"`
}

// ExportPage is the answer to POST /v1/audience/export. Next is the cursor of
// the following page and null on the last one. A page that is exactly Limit
// long gets a Next even if nothing follows; that page then comes back empty.
type ExportPage struct {
	Recipients []Recipient `json:"recipients"`
	Next       *uuid.UUID  `json:"next"`
}

// ConsentCheckRequest is the body of POST /v1/consents/check: at most
// MaxConsentIDs customers.
type ConsentCheckRequest struct {
	Channel     string      `json:"channel"`
	CustomerIDs []uuid.UUID `json:"customer_ids"`
}

// ConsentCheckResponse lists those of the asked customers who have consent on
// the channel right now, in the order asked.
type ConsentCheckResponse struct {
	Consented []uuid.UUID `json:"consented"`
}

// ConsentPatch is the body of PATCH /v1/customers/{id}/consents. At least one
// channel must be set; an absent channel is left as it is.
type ConsentPatch struct {
	SMS   *bool `json:"sms,omitempty"`
	Email *bool `json:"email,omitempty"`
}

// ConsentState is a customer's consent on both channels, the answer to a
// ConsentPatch.
type ConsentState struct {
	SMS   bool `json:"sms"`
	Email bool `json:"email"`
}
