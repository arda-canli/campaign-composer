package api

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// reasonLabels say, in plain English, what an error code of messages.error_code
// means for the people who sent the campaign. It covers every code the system
// writes:
//
//   - the send worker's and the approval's own codes (consent_revoked ...)
//   - the reconciler's (status_unknown)
//   - the messaging contract's problem codes, which a refused message records
//     as the service sent them (invalid_recipient ...)
//   - the delivery report codes of the mock providers, which copy the real
//     ones (Twilio's 30003 and 30005, Resend's bounced)
//
// A test reads the code constants of those packages and fails when one has no
// label, so a new code cannot reach the report screen as a bare identifier.
// The labels avoid the system's own words (queue, idempotency, template): the
// reader is a marketer.
var reasonLabels = map[string]string{
	"consent_revoked":       "Consent withdrawn before sending",
	"consent_unavailable":   "Consent could not be checked in time",
	"pacer_unavailable":     "Could not get a send slot in time",
	"too_many_tries":        "Gave up after the retry limit",
	"too_long_after_render": "Too long once the customer's name was filled in",
	"invalid_template":      "The message text could not be personalised",
	"provider_unavailable":  "The messaging service kept failing",
	"campaign_failed":       "The campaign failed before this message was sent",
	"status_unknown":        "No delivery report ever arrived",

	"30003":   "Phone unreachable (switched off or out of coverage)",
	"30005":   "Unknown or inactive phone number",
	"bounced": "Email bounced (the address does not exist or cannot receive mail)",

	"invalid_recipient":        "Invalid phone number or email address",
	"content_too_long":         "The message was too long for the channel",
	"invalid_request":          "The messaging service refused the request as malformed",
	"idempotency_key_required": "The request had no protection against being sent twice",
	"idempotency_key_invalid":  "The protection against being sent twice was malformed",
	"idempotency_key_reused":   "The protection against being sent twice was reused for a different message",
	"rate_limited":             "The messaging service asked us to slow down",
	"unavailable":              "The messaging service was unavailable",
	"not_found":                "The messaging service could not find what we asked for",
	"unauthorized":             "The messaging service refused our credentials",
}

const (
	noReasonLabel  = "No reason was recorded"
	httpCodePrefix = "http_"
)

// ReasonLabel is what an error code means in plain English. A message that
// ended without a code says so; "http_<status>" is what the send worker records
// when a refusal came without a code of its own; any other code nobody wrote a
// label for is its own label, which is honest and never empty.
func ReasonLabel(code string) string {
	if code == "" {
		return noReasonLabel
	}
	if label, ok := reasonLabels[code]; ok {
		return label
	}
	if status, ok := strings.CutPrefix(code, httpCodePrefix); ok {
		if n, err := strconv.Atoi(status); err == nil && n >= 100 && n <= 599 && strconv.Itoa(n) == status {
			return fmt.Sprintf("The messaging service refused the request (HTTP %d)", n)
		}
	}
	return code
}

// AttemptLabel says in plain English how one call to the messaging service
// ended, for the message inspector's timeline. A rejection carries the words of
// the reason it was refused for. An outcome nobody wrote a label for is its own
// label, which is honest and never empty.
func AttemptLabel(a domain.Attempt) string {
	withStatus := func(base string) string {
		if a.HTTPStatus == 0 {
			return base
		}
		return fmt.Sprintf("%s (HTTP %d)", base, a.HTTPStatus)
	}
	switch a.Outcome {
	case domain.AttemptAccepted:
		return "Accepted"
	case domain.AttemptReplayed:
		return "Replayed: the service had already accepted this key"
	case domain.AttemptRateLimited:
		return "Rate limited (429): the channel paused"
	case domain.AttemptUnavailable:
		if a.ErrorCode == domain.AttemptCodeBadResponse {
			return withStatus("The service's answer could not be read")
		}
		return withStatus("Service unavailable")
	case domain.AttemptTimeout:
		return "Timed out: no answer in time"
	case domain.AttemptNetwork:
		switch a.ErrorCode {
		case domain.AttemptCodeNotSent:
			return "Not sent: the service could not be reached"
		case domain.AttemptCodeCanceled:
			return "Cut short: the sender was stopping"
		case domain.AttemptCodeUnexpected:
			return "Failed before an answer (unexpected error)"
		}
		return "No connection to the service"
	case domain.AttemptRejected:
		if a.ErrorCode != "" {
			return "Rejected: " + ReasonLabel(a.ErrorCode)
		}
		return withStatus("Rejected by the service")
	}
	return string(a.Outcome)
}
