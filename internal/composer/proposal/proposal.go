// Package proposal validates what Claude sends to propose_campaign (AI1).
//
// Claude's output is untrusted: even a strict tool schema leaves bounds,
// business rules and the numbers that depend on the audience unchecked, and
// with eager input streaming the provider does not validate the input at
// all. Validate is the one place where a proposal becomes something the
// system may act on. It checks everything, collects every problem so that
// one repair round trip can fix them all, and returns only what the backend
// itself computed: the normalised rule, a fresh audience count and the
// worst-case lengths. Nothing Claude says about the audience is believed.
package proposal

import (
	"context"
	"errors"
	"fmt"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// Input is the strict decode target of propose_campaign.
type Input struct {
	Name            string       `json:"name"`
	Rule            segment.Rule `json:"rule"`
	AudienceSummary string       `json:"audience_summary"`
	Channels        []string     `json:"channels"`
	Language        string       `json:"language"`
	SMSBody         string       `json:"sms_body"`
	EmailSubject    string       `json:"email_subject"`
	EmailBody       string       `json:"email_body"`
	// The alternate copy (D-024): for the customers whose language is not
	// Language. AltLanguage is "" when there is none, and then the three texts
	// are empty too.
	AltLanguage     string `json:"alt_language"`
	AltSMSBody      string `json:"alt_sms_body"`
	AltEmailSubject string `json:"alt_email_subject"`
	AltEmailBody    string `json:"alt_email_body"`
}

// Issue is a problem Claude can fix. Message is written for Claude, so it
// says what is wrong with numbers and what would be right.
type Issue struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Warning is something only the marketer needs to know. Warnings are never
// sent back to Claude: the proposal is fine, but a human should look twice.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Issue codes. The content codes (content.Code*) and the segment codes
// (segment.Code*) are used as they are.
const (
	// CodeInvalidJSONField marks a field of the wrong JSON type.
	CodeInvalidJSONField = "invalid_json_field"
	// CodeUnknownField marks a field the schema does not have.
	CodeUnknownField = "unknown_field"
	// CodeTooLong marks a text over its bound.
	CodeTooLong = "too_long"
	// CodeRequired marks a field that must not be empty.
	CodeRequired = "required"
	// CodeInvalid marks a value outside its allowed set, or data that does
	// not belong.
	CodeInvalid = "invalid"
	// CodeChannels marks a channel list that is empty or names a channel we
	// do not have.
	CodeChannels = "channels"
	// CodeCopyMismatch marks copy that does not match the channels: a
	// selected channel without its text, or text for a channel not selected.
	CodeCopyMismatch = "copy_mismatch"
	// CodeMissingLanguageCopy marks an audience with consented customers in a
	// language that neither the primary nor the alternate copy covers.
	CodeMissingLanguageCopy = "missing_language_copy"
	// CodePrimaryLanguage marks a main copy whose language is not the one the
	// audience's languages call for.
	CodePrimaryLanguage = "primary_language"
	// CodeAudienceEmpty marks a rule that reaches nobody on the selected
	// channels.
	CodeAudienceEmpty = "audience_empty"
)

// Warning codes.
const (
	// WarnBriefCityNotInRule marks a brief that names a city the rule does
	// not restrict to.
	WarnBriefCityNotInRule = "brief_city_not_in_rule"
	// WarnTinyAudience marks an audience of fewer than tinyAudience people.
	WarnTinyAudience = "tiny_audience"
	// WarnAltLanguageUnused marks an alternate copy for a language nobody in
	// the audience speaks.
	WarnAltLanguageUnused = "alt_language_unused"
	// WarnSMSUCS2 marks an SMS that is sent as UCS-2.
	WarnSMSUCS2 = "sms_ucs2"
)

// Proposal is a validated proposal. It is only ever returned whole when
// there were no issues; with issues the zero Proposal comes back, so that an
// unvalidated one cannot be used by mistake.
type Proposal struct {
	// Input is normalised: the rule as the validator normalised it, the
	// channels deduplicated in the order sms, email, and the copy of a
	// channel that is not selected emptied.
	Input
	// AltCopy is the validated alternate copy, nil when AltLanguage is "".
	AltCopy *domain.AltCopy
	// Description is segment.Describe of the normalised rule.
	Description string
	// Count is the fresh audience count from the CRM, never Claude's.
	Count crmclient.Count
	// WorstCase holds the worst-case rendered length, in characters, of
	// sms_body and email_subject, the two texts the case limits: they are
	// sized with the longest first name among the audience. The email body's
	// cap is a sanity bound and is not shown.
	WorstCase map[string]int
	// SMS is the encoding and part count of the worst-case SMS, when sms is
	// selected: sized for the longest first name, and as UCS-2 when some
	// recipients' names have a character outside GSM-7 (or it is not known).
	SMS      *content.SMSInfo
	Warnings []Warning
}

// Counter sizes an audience. *crmclient.Client implements it.
type Counter interface {
	Count(ctx context.Context, r segment.Rule) (crmclient.Count, error)
}

// ErrInvalidJSON means the bytes are not a JSON object at all (truncated by
// eager streaming, say). Repairing it with issues is pointless: the caller
// re-issues the request and never appends the turn to the history.
type ErrInvalidJSON struct{ Err error }

// Error implements error.
func (e *ErrInvalidJSON) Error() string {
	return "proposal: the input is not a JSON object: " + e.Err.Error()
}

// Unwrap returns the underlying cause.
func (e *ErrInvalidJSON) Unwrap() error { return e.Err }

// Validate checks the input of propose_campaign. raw is the exact bytes
// received; brief is the marketer's text, used for warnings only.
//
// It returns, in this order of precedence:
//   - an *ErrInvalidJSON when raw is not a JSON object;
//   - any error from the Counter other than a rule the CRM rejected, most
//     importantly *crmclient.UnavailableError, which fails the run: asking
//     Claude to repair a proposal cannot fix a CRM that is down;
//   - otherwise the issues, every one of them, for Claude to repair, or the
//     validated Proposal when there are none.
//
// The steps run in order, and a step that needs the result of an earlier one
// is skipped when that failed: a rule is counted only when it validates, and
// the copy is measured only when the count succeeded, because the worst case
// depends on the audience.
func Validate(ctx context.Context, raw []byte, cat segment.Catalog, crm Counter, brief string) (Proposal, []Issue, error) {
	in, bad, issues, err := decode(raw)
	if err != nil {
		return Proposal{}, nil, err
	}
	r := &run{issues: issues, bad: bad}

	selected := r.bounds(in)

	rule, ruleOK := r.rule(in, cat)
	var count crmclient.Count
	counted := false
	if ruleOK {
		count, err = crm.Count(ctx, rule)
		var invalid *crmclient.InvalidRuleError
		switch {
		case err == nil:
			counted = true
		case errors.As(err, &invalid):
			r.ruleErrors(invalid.Errors)
		default:
			return Proposal{}, nil, err
		}
	}

	var worst map[string]int
	var sms *content.SMSInfo
	var names content.NamesEffect
	if counted {
		r.audience(selected, count)
		worst, sms, names = r.content(in, selected, count)
		r.languageCoverage(in, selected, count)
	}

	if len(r.issues) > 0 {
		return Proposal{}, r.issues, nil
	}

	in.Rule = rule
	in.Channels = selected.names()
	if !selected.sms {
		in.SMSBody = ""
	}
	if !selected.email {
		in.EmailSubject, in.EmailBody = "", ""
	}
	p := Proposal{
		Input:       in,
		AltCopy:     altCopy(in),
		Description: segment.Describe(rule, cat),
		Count:       count,
		WorstCase:   worst,
		SMS:         sms,
		Warnings:    warnings(brief, cat, rule, selected, count, sms, names),
	}
	if altUnused(in, selected, count) {
		p.Warnings = append(p.Warnings, Warning{
			Code:    WarnAltLanguageUnused,
			Message: fmt.Sprintf("The copy in %q is not used: nobody on the selected channels speaks it.", in.AltLanguage),
		})
	}
	return p, nil, nil
}

// run collects the issues of one Validate call.
type run struct {
	issues []Issue
	// bad holds the fields whose JSON had the wrong type. Their value is
	// meaningless, so the checks that would only repeat the problem skip them.
	bad map[string]bool
}

func (r *run) add(field, code, format string, args ...any) {
	r.issues = append(r.issues, Issue{Field: field, Code: code, Message: fmt.Sprintf(format, args...)})
}
