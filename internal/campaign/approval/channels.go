package approval

import (
	"strings"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/content"
)

// copyFields are the draft fields a channel needs: SMS needs a body, email a
// subject and a body.
func copyFields(ch domain.Channel) []string {
	if ch == domain.ChannelSMS {
		return []string{content.FieldSMSBody}
	}
	return []string{content.FieldEmailSubject, content.FieldEmailBody}
}

// fieldText returns the draft field of c with the given name.
func fieldText(c domain.Campaign, field string) string {
	switch field {
	case content.FieldSMSBody:
		return c.SMSBody
	case content.FieldEmailSubject:
		return c.EmailSubject
	default:
		return c.EmailBody
	}
}

// enabledChannels lists the channels c has copy for, SMS first. A channel is
// enabled as soon as any of its fields has text, so a half-written email
// (a subject and no body) is an unfinished email that approval reports, not a
// campaign quietly sent on SMS alone.
func enabledChannels(c domain.Campaign) []domain.Channel {
	var out []domain.Channel
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		for _, f := range copyFields(ch) {
			if strings.TrimSpace(fieldText(c, f)) != "" {
				out = append(out, ch)
				break
			}
		}
	}
	return out
}

// fieldChannel says which channel a draft field belongs to.
func fieldChannel(field string) domain.Channel {
	if field == content.FieldSMSBody {
		return domain.ChannelSMS
	}
	return domain.ChannelEmail
}
