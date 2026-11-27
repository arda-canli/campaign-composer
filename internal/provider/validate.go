package provider

import (
	"fmt"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// Limits of the contract. SMS is 1600 runes because that is what Twilio
// accepts; the 160-character product rule (C1) is enforced by the app before
// it ever calls us.
const (
	smsBodyMaxRunes   = 1600
	emailSubjectMax   = 200
	emailTextMaxRunes = 100000
	emailHTMLMaxBytes = 500000
	emailAddressMax   = 254 // RFC 5321: 256 octets of path minus the angle brackets
	e164MinDigits     = 8
	e164MaxDigits     = 15
	tagsMax           = 10
	tagKeyMax         = 40
	tagValueMaxRunes  = 200
	idempotencyKeyMax = 255
)

// Codes of the per-field errors in a problem document's "errors" list.
const (
	fieldCodeRequired   = "required"
	fieldCodeNotAllowed = "not_allowed"
	fieldCodeTooLong    = "too_long"
	fieldCodeInvalid    = "invalid"
	fieldCodeBadChar    = "invalid_character"
	fieldCodeTooMany    = "too_many"
)

// RejectError is a request the service refuses on purpose: the Code is one of
// the contract's error codes and Fields say which parts of the request were
// wrong. Callers map it to a problem document with Status.
type RejectError struct {
	Code   string
	Detail string
	Fields []httpx.FieldError
	// HTTPStatus overrides the status Status derives from Code. Only the
	// mock's magic recipients set it: they imitate a provider that answers
	// 400 where the service itself answers 422.
	HTTPStatus int
}

// Error implements error.
func (e *RejectError) Error() string { return e.Code + ": " + e.Detail }

// Status is the HTTP status the rejection is answered with: 400 for a missing
// or malformed Idempotency-Key header, 422 for everything else (the request
// was understood but cannot be processed).
func (e *RejectError) Status() int {
	if e.HTTPStatus != 0 {
		return e.HTTPStatus
	}
	switch e.Code {
	case contract.CodeKeyRequired, contract.CodeKeyInvalid:
		return http.StatusBadRequest
	default:
		return http.StatusUnprocessableEntity
	}
}

// ValidateKey checks an Idempotency-Key: 1 to 255 characters from
// [A-Za-z0-9._:-]. The charset keeps keys safe to log and to use in URLs.
func ValidateKey(key string) error {
	if key == "" {
		return &RejectError{Code: contract.CodeKeyRequired, Detail: contract.HeaderIdempotencyKey + " header is required"}
	}
	if len(key) > idempotencyKeyMax || !allBytes(key, isKeyByte) {
		return &RejectError{
			Code:   contract.CodeKeyInvalid,
			Detail: fmt.Sprintf("%s must be 1 to %d characters from A-Z a-z 0-9 . _ : -", contract.HeaderIdempotencyKey, idempotencyKeyMax),
		}
	}
	return nil
}

// Validate checks req against the contract for channel ch. The checks run in
// three stages and stop at the first stage that finds a problem, reporting
// every problem of that stage together:
//
//  1. Shape: fields required or not allowed on this channel, NUL characters,
//     tags. Code invalid_request.
//  2. Recipient. Code invalid_recipient.
//  3. Length limits. Code content_too_long.
//
// It returns nil or a *RejectError.
func Validate(ch contract.Channel, req contract.SendRequest) error {
	var shape, limits []httpx.FieldError
	switch ch {
	case contract.ChannelSMS:
		shape, limits = validateSMS(req)
	case contract.ChannelEmail:
		shape, limits = validateEmail(req)
	default:
		return &RejectError{Code: contract.CodeInvalidRequest, Detail: fmt.Sprintf("unknown channel %q", ch)}
	}
	shape = append(shape, validateTags(req.Tags)...)
	if len(shape) > 0 {
		return reject(contract.CodeInvalidRequest, shape)
	}

	if field := validateRecipient(ch, req.To); field != nil {
		return reject(contract.CodeInvalidRecipient, []httpx.FieldError{*field})
	}

	if len(limits) > 0 {
		return reject(contract.CodeContentTooLong, limits)
	}
	return nil
}

func reject(code string, fields []httpx.FieldError) *RejectError {
	detail := "one field is invalid"
	if len(fields) > 1 {
		detail = fmt.Sprintf("%d fields are invalid", len(fields))
	}
	return &RejectError{Code: code, Detail: detail, Fields: fields}
}

func validateSMS(req contract.SendRequest) (shape, limits []httpx.FieldError) {
	shape = append(shape, notAllowed(contract.ChannelSMS,
		namedValue{"subject", req.Subject}, namedValue{"text", req.Text}, namedValue{"html", req.HTML})...)
	switch {
	case req.Body == "":
		shape = append(shape, fieldErr("body", fieldCodeRequired, "is required for sms"))
	case strings.ContainsRune(req.Body, 0):
		shape = append(shape, nulErr("body"))
	case utf8.RuneCountInString(req.Body) > smsBodyMaxRunes:
		limits = append(limits, fieldErr("body", fieldCodeTooLong, fmt.Sprintf("must be at most %d characters", smsBodyMaxRunes)))
	}
	return shape, limits
}

func validateEmail(req contract.SendRequest) (shape, limits []httpx.FieldError) {
	shape = append(shape, notAllowed(contract.ChannelEmail, namedValue{"body", req.Body})...)

	switch {
	case req.Subject == "":
		shape = append(shape, fieldErr("subject", fieldCodeRequired, "is required for email"))
	case strings.ContainsRune(req.Subject, 0):
		shape = append(shape, nulErr("subject"))
	case utf8.RuneCountInString(req.Subject) > emailSubjectMax:
		limits = append(limits, fieldErr("subject", fieldCodeTooLong, fmt.Sprintf("must be at most %d characters", emailSubjectMax)))
	}
	switch {
	case req.Text == "":
		shape = append(shape, fieldErr("text", fieldCodeRequired, "is required for email"))
	case strings.ContainsRune(req.Text, 0):
		shape = append(shape, nulErr("text"))
	case utf8.RuneCountInString(req.Text) > emailTextMaxRunes:
		limits = append(limits, fieldErr("text", fieldCodeTooLong, fmt.Sprintf("must be at most %d characters", emailTextMaxRunes)))
	}
	switch {
	case strings.ContainsRune(req.HTML, 0):
		shape = append(shape, nulErr("html"))
	case len(req.HTML) > emailHTMLMaxBytes:
		limits = append(limits, fieldErr("html", fieldCodeTooLong, fmt.Sprintf("must be at most %d bytes", emailHTMLMaxBytes)))
	}
	return shape, limits
}

// namedValue is a request field and its value, for checks that run over
// several fields in a fixed order.
type namedValue struct{ name, value string }

// notAllowed reports each non-empty field, in the order given, as not allowed
// on channel ch.
func notAllowed(ch contract.Channel, fields ...namedValue) []httpx.FieldError {
	var out []httpx.FieldError
	for _, f := range fields {
		if f.value != "" {
			out = append(out, fieldErr(f.name, fieldCodeNotAllowed, "is not allowed on "+string(ch)+" messages"))
		}
	}
	return out
}

func validateRecipient(ch contract.Channel, to string) *httpx.FieldError {
	if to == "" {
		f := fieldErr("to", fieldCodeRequired, "is required")
		return &f
	}
	valid, want := validE164(to), "an E.164 phone number such as +905551234567"
	if ch == contract.ChannelEmail {
		valid, want = validEmailAddress(to), "an email address without a display name"
	}
	if valid {
		return nil
	}
	f := fieldErr("to", fieldCodeInvalid, "must be "+want)
	return &f
}

// validE164 accepts "+" followed by 8 to 15 digits, the first not 0 (no
// country code starts with 0).
func validE164(s string) bool {
	digits, ok := strings.CutPrefix(s, "+")
	if !ok || len(digits) < e164MinDigits || len(digits) > e164MaxDigits || digits[0] == '0' {
		return false
	}
	return allBytes(digits, func(b byte) bool { return b >= '0' && b <= '9' })
}

// validEmailAddress accepts a bare RFC 5322 addr-spec. net/mail also parses
// display names, comments and angle brackets, so the parsed address must equal
// the input exactly: anything that parsed into something other than itself
// carried extra syntax we do not want in a recipient field.
func validEmailAddress(s string) bool {
	if len(s) > emailAddressMax {
		return false
	}
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Name == "" && addr.Address == s
}

// validateTags checks the free-form labels. Problems here are invalid_request
// (metadata mistakes), never content_too_long.
func validateTags(tags map[string]string) []httpx.FieldError {
	if len(tags) == 0 {
		return nil
	}
	var out []httpx.FieldError
	if len(tags) > tagsMax {
		out = append(out, fieldErr("tags", fieldCodeTooMany, fmt.Sprintf("must have at most %d entries", tagsMax)))
	}
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		field := "tags." + k
		v := tags[k]
		switch {
		case !validTagKey(k):
			out = append(out, fieldErr(field, fieldCodeInvalid, fmt.Sprintf("key must be 1 to %d characters from a-z 0-9 _", tagKeyMax)))
		case strings.ContainsRune(v, 0):
			out = append(out, nulErr(field))
		case utf8.RuneCountInString(v) > tagValueMaxRunes:
			out = append(out, fieldErr(field, fieldCodeTooLong, fmt.Sprintf("value must be at most %d characters", tagValueMaxRunes)))
		}
	}
	return out
}

func validTagKey(k string) bool {
	return k != "" && len(k) <= tagKeyMax && allBytes(k, func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_'
	})
}

func isKeyByte(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	}
	return b == '.' || b == '_' || b == ':' || b == '-'
}

func allBytes(s string, ok func(byte) bool) bool {
	for i := 0; i < len(s); i++ {
		if !ok(s[i]) {
			return false
		}
	}
	return true
}

func fieldErr(field, code, msg string) httpx.FieldError {
	return httpx.FieldError{Field: field, Code: code, Message: msg}
}

// nulErr reports a NUL character: Postgres cannot store U+0000 in text or
// jsonb, so it must be refused up front rather than surface as a 500.
func nulErr(field string) httpx.FieldError {
	return fieldErr(field, fieldCodeBadChar, "must not contain a NUL character")
}

// validateCampaignFilter checks the campaign_id query of the stats endpoint
// by the same rule as a tag value, since that is what it is compared with.
func validateCampaignFilter(campaign string) error {
	switch {
	case strings.ContainsRune(campaign, 0):
		return reject(contract.CodeInvalidRequest, []httpx.FieldError{nulErr("campaign_id")})
	case utf8.RuneCountInString(campaign) > tagValueMaxRunes:
		return reject(contract.CodeInvalidRequest, []httpx.FieldError{
			fieldErr("campaign_id", fieldCodeTooLong, fmt.Sprintf("must be at most %d characters", tagValueMaxRunes)),
		})
	}
	return nil
}
