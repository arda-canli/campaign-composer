package content

import (
	"fmt"
	"strings"
)

// Issue codes. They are part of the API surface the frontend switches on.
const (
	// CodeEmpty marks a field with no text.
	CodeEmpty = "empty"
	// CodeTooLong marks a field over its limit when rendered with fallbacks.
	CodeTooLong = "too_long"
	// CodeUnknownVariable marks a {{name}} that is not in the catalog.
	CodeUnknownVariable = "unknown_variable"
	// CodeMalformedTemplate marks broken "{{" / "}}" syntax.
	CodeMalformedTemplate = "malformed_template"
	// CodeTooLongWorstCase marks a field that fits today but would exceed the
	// limit for a recipient with the longest known value.
	CodeTooLongWorstCase = "too_long_worst_case"
)

// Field names used in Issue.Field; they match the Draft JSON keys.
const (
	FieldSMSBody      = "sms_body"
	FieldEmailSubject = "email_subject"
	FieldEmailBody    = "email_body"
)

// Issue is one problem found in a draft.
type Issue struct {
	// Field is the draft field the issue belongs to (empty from Parse).
	Field string `json:"field"`
	// Code is one of the Code* constants.
	Code string `json:"code"`
	// Message is a human-readable explanation for the marketer.
	Message string `json:"message"`
	// Offset is the rune offset in the field's source text. It is only
	// meaningful for unknown_variable and malformed_template; other codes
	// leave it 0.
	Offset int `json:"offset"`
	// Limit and Actual are the allowed and found lengths, in characters, for
	// the length codes; they are 0 otherwise.
	Limit  int `json:"limit"`
	Actual int `json:"actual"`
}

// Limits are the maximum lengths, in characters (runes after NFC).
//
// A zero Limits is not "unlimited": every non-empty field would exceed a
// limit of 0, so a forgotten configuration fails closed.
type Limits struct {
	SMSBody      int
	EmailSubject int
	EmailBody    int
}

// DefaultLimits returns the limits from the example brief: SMS at most 160
// characters and email subject at most 80, plus a sanity cap on the email
// body.
//
// Turkish networks reserve 5 characters, so 155 (GSM-7) or 65 (UCS-2) is a
// safer target for real delivery; the spec's limit is 160 and that is what we
// enforce. AnalyzeSMS reports the encoding and part count as extra detail.
func DefaultLimits() Limits {
	return Limits{SMSBody: 160, EmailSubject: 80, EmailBody: 5000}
}

// Draft is the copy for one campaign: an SMS and an email.
type Draft struct {
	SMSBody      string `json:"sms_body"`
	EmailSubject string `json:"email_subject"`
	EmailBody    string `json:"email_body"`
}

// MaxLens gives the longest known value, in characters, of each variable for
// a particular audience, e.g. {"first_name": 14}. The marketer's draft is
// then checked against the worst recipient instead of an average one.
type MaxLens map[string]int

// Validate parses the three fields of d and checks their lengths, returning
// every issue found, ordered by field (SMS body, subject, email body) and
// then by offset. It returns nil when the draft is valid.
//
// A field with whitespace only is "empty". A field whose template does not
// parse reports only its syntax issues: its length is not meaningful yet.
// Otherwise the length rendered with every variable at its fallback is
// checked ("too_long"), and then, if worst is non-nil, the length with every
// variable at its longest known value ("too_long_worst_case"). A variable
// missing from a non-nil worst is sized by the catalog's MaxLen. A nil worst
// skips the worst-case check. An issue reports one number, the larger of the
// two: a field over the limit even with the fallbacks is "too_long" and, when
// the longest values make it longer still, says how long.
func Validate(d Draft, vars map[string]Var, lim Limits, worst MaxLens) []Issue {
	var issues []Issue
	issues = append(issues, checkField(FieldSMSBody, d.SMSBody, lim.SMSBody, vars, worst)...)
	issues = append(issues, checkField(FieldEmailSubject, d.EmailSubject, lim.EmailSubject, vars, worst)...)
	issues = append(issues, checkField(FieldEmailBody, d.EmailBody, lim.EmailBody, vars, worst)...)
	return issues
}

// ValidateChannels is Validate for a campaign that uses only some channels,
// with the longest first name of each channel's own audience: sms_body is
// sized with smsMax, email_subject and email_body with emailMax. A field of a
// channel that is not selected is not looked at, so a draft may leave it
// blank or half-written. The issues come in the same order as Validate's.
//
// Compose-time validation and approval both call this, so the composer never
// proposes copy that approval then refuses, and neither is stricter than the
// people actually reached on each channel warrant.
func ValidateChannels(d Draft, vars map[string]Var, lim Limits, sms, email bool, smsMax, emailMax int) []Issue {
	var issues []Issue
	if sms {
		worst := MaxLens{VarFirstName: smsMax}
		issues = append(issues, checkField(FieldSMSBody, d.SMSBody, lim.SMSBody, vars, worst)...)
	}
	if email {
		worst := MaxLens{VarFirstName: emailMax}
		issues = append(issues, checkField(FieldEmailSubject, d.EmailSubject, lim.EmailSubject, vars, worst)...)
		issues = append(issues, checkField(FieldEmailBody, d.EmailBody, lim.EmailBody, vars, worst)...)
	}
	return issues
}

func checkField(field, text string, limit int, vars map[string]Var, worst MaxLens) []Issue {
	label := strings.ReplaceAll(field, "_", " ")
	if strings.TrimSpace(text) == "" {
		return []Issue{{Field: field, Code: CodeEmpty, Message: label + " must not be empty"}}
	}

	tpl, issues := Parse(text, vars)
	if len(issues) > 0 {
		for i := range issues {
			issues[i].Field = field
		}
		return issues
	}

	// One measure. Rendering with fallbacks is never longer than the worst case,
	// so when either is over the limit the worst case is the number to report:
	// the counters show it, and a repair sized to the smaller one would fail
	// again. The plain wording stays for a field that is as long for everyone.
	fallbackN := tpl.RenderedLen(nil)
	n, worstCase := fallbackN, false
	if worst != nil {
		if w := tpl.maxLenWith(worst); w > n {
			n, worstCase = w, true
		}
	}
	if n <= limit {
		return nil
	}
	// The code says how bad it is, not which number is reported: with the
	// fallback name already over the limit it is the plain too_long.
	code := CodeTooLongWorstCase
	if fallbackN > limit {
		code = CodeTooLong
	}
	message := fmt.Sprintf("%s is %d characters, over the limit of %d", label, n, limit)
	if worstCase {
		message = fmt.Sprintf("%s could reach %d characters for the recipients with the longest values, over the limit of %d", label, n, limit)
	}
	return []Issue{{Field: field, Code: code, Message: message, Limit: limit, Actual: n}}
}

// Codes and field names for the alternate-language copy (D-024).
const (
	// CodeCopyMismatch marks copy that does not fit the channels: a channel in
	// use without its text, or text for a channel that is not in use.
	CodeCopyMismatch = "copy_mismatch"
	// CodeInvalid marks a value outside its allowed set.
	CodeInvalid = "invalid"

	FieldAltLanguage     = "alt_language"
	FieldAltSMSBody      = "alt_sms_body"
	FieldAltEmailSubject = "alt_email_subject"
	FieldAltEmailBody    = "alt_email_body"
)

// Alt is a campaign's copy in the other language.
type Alt struct {
	Language     string
	SMSBody      string
	EmailSubject string
	EmailBody    string
}

// ValidateAlt checks the alternate-language copy the way the primary copy is
// checked. The alternate must be written for exactly the channels in use
// (copy_mismatch, as the composer's proposal check reports for the primary),
// and each text passes the same length and variable rules as ValidateChannels,
// sized with the audience's longest first names. Its language must be tr or en
// and, once the primary's is known, differ from it. An alternate with every
// field empty is no alternate and has no issues; whether one is required is the
// caller's decision.
//
// The copy-mismatch rule is replicated from composer/proposal (which imports
// content, so it cannot be shared the other way round without a cycle); a
// parity test in that package pins the two.
func ValidateAlt(a Alt, primaryLanguage string, vars map[string]Var, lim Limits, sms, email bool, smsMax, emailMax int) []Issue {
	if a == (Alt{}) {
		return nil
	}
	var issues []Issue
	switch {
	case a.Language != "tr" && a.Language != "en":
		issues = append(issues, Issue{Field: FieldAltLanguage, Code: CodeInvalid, Message: `alt language must be "tr" or "en"`})
	case a.Language == primaryLanguage:
		issues = append(issues, Issue{Field: FieldAltLanguage, Code: CodeInvalid, Message: "alt language must differ from the language of the main copy"})
	}

	fields := []struct {
		name, text, what string
		selected         bool
		limit            int
		worst            MaxLens
	}{
		{FieldAltSMSBody, a.SMSBody, "the SMS text", sms, lim.SMSBody, MaxLens{VarFirstName: smsMax}},
		{FieldAltEmailSubject, a.EmailSubject, "the email subject", email, lim.EmailSubject, MaxLens{VarFirstName: emailMax}},
		{FieldAltEmailBody, a.EmailBody, "the email body", email, lim.EmailBody, MaxLens{VarFirstName: emailMax}},
	}
	for _, f := range fields {
		empty := strings.TrimSpace(f.text) == ""
		switch {
		case f.selected && empty:
			issues = append(issues, Issue{Field: f.name, Code: CodeCopyMismatch, Message: fmt.Sprintf("%s is empty but its channel is in use; write %s", f.name, f.what)})
		case !f.selected && !empty:
			issues = append(issues, Issue{Field: f.name, Code: CodeCopyMismatch, Message: f.name + " must be empty because its channel is not in use"})
		case f.selected:
			issues = append(issues, checkField(f.name, f.text, f.limit, vars, f.worst)...)
		}
	}
	return issues
}
