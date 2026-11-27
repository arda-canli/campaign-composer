package provider

import (
	"strings"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

// magicKind says whether a recipient is one of the mock's magic recipients:
// addresses that fail in a known way every time, so a test or a demo can
// provoke a specific failure on purpose without configuring anything.
type magicKind int

const (
	magicNone magicKind = iota
	// magicInvalid recipients are refused at send time and never stored.
	magicInvalid
	// magicUndeliverable recipients are accepted and later reported
	// undelivered (the planner's override).
	magicUndeliverable
)

// smsMagicPrefix reserves a range of Turkish mobile numbers for the SMS magic
// recipients. The crm seed writes every phone as "+90555" followed by seven
// digits, so it can never produce a number under this prefix, whereas a rule
// on the ending alone would catch about one seed customer in ten thousand for
// each ending (TestSeedGeneratedNumbersAreNeverMagic guards the pair). A load
// test that wants magic customers adds them on purpose with +90500 numbers.
const smsMagicPrefix = "+90500"

// magicOf classifies a recipient by its shape. The rules are documented in
// the package comment.
func magicOf(ch contract.Channel, to string) magicKind {
	switch ch {
	case contract.ChannelSMS:
		if !strings.HasPrefix(to, smsMagicPrefix) {
			return magicNone
		}
		switch {
		case strings.HasSuffix(to, "0000"):
			return magicInvalid
		case strings.HasSuffix(to, "0001"):
			return magicUndeliverable
		}
	case contract.ChannelEmail:
		at := strings.LastIndexByte(to, '@')
		if at < 0 {
			return magicNone
		}
		switch local := to[:at]; {
		case strings.EqualFold(local, "invalid"):
			return magicInvalid
		case strings.EqualFold(local, "bounce"):
			return magicUndeliverable
		}
	}
	return magicNone
}

// Texts of the refusal of a magic invalid recipient, in the style of the real
// provider: Twilio's error 21211 for SMS, Resend's validation error for email.
const (
	smsInvalidToDetail   = "21211 invalid 'To' number"
	emailInvalidToDetail = "Invalid `to` field. The email address needs to follow the `email@example.com` format."
)
