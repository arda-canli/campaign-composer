package proposal

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	maxNameRunes    = 80
	maxSummaryRunes = 400
)

// channels is the set of selected channels. It is the zero value, empty,
// when the channel list itself is invalid: every check that needs to know
// which channels are selected then has nothing to go on and is skipped.
type channels struct{ sms, email bool }

func (c channels) any() bool { return c.sms || c.email }

// names lists the selected channels in the fixed order sms, email.
func (c channels) names() []string {
	var out []string
	if c.sms {
		out = append(out, contract.ChannelSMS)
	}
	if c.email {
		out = append(out, contract.ChannelEmail)
	}
	return out
}

// bounds is step 2: the limits a strict schema cannot express, and the rule
// that a copy field is non-empty if and only if its channel is selected. It
// returns the selected channels.
func (r *run) bounds(in Input) channels {
	if !r.bad["name"] {
		switch n := utf8.RuneCountInString(in.Name); {
		case strings.TrimSpace(in.Name) == "":
			r.add("name", CodeRequired, "name is required: give the campaign a short name")
		case n > maxNameRunes:
			r.add("name", CodeTooLong, "name is %d characters; the limit is %d", n, maxNameRunes)
		}
	}
	if !r.bad["audience_summary"] {
		switch n := utf8.RuneCountInString(in.AudienceSummary); {
		case strings.TrimSpace(in.AudienceSummary) == "":
			r.add("audience_summary", CodeRequired, "audience_summary is required: say who is reached and every assumption you made")
		case n > maxSummaryRunes:
			r.add("audience_summary", CodeTooLong, "audience_summary is %d characters; the limit is %d", n, maxSummaryRunes)
		}
	}
	if !r.bad["language"] {
		switch in.Language {
		case "tr", "en":
		case "":
			r.add("language", CodeRequired, `language is required: use "tr" or "en"`)
		default:
			r.add("language", CodeInvalid, `language must be "tr" or "en", got %q`, in.Language)
		}
	}

	sel, ok := r.channelSet(in.Channels)
	if !ok {
		return channels{}
	}
	r.copyMatchesChannels(in, sel)
	return sel
}

// channelSet validates the channel list. Repeats are harmless and merged, so
// only unknown names and an empty list are issues.
func (r *run) channelSet(list []string) (sel channels, ok bool) {
	if r.bad["channels"] {
		return channels{}, false
	}
	var unknown []string
	for _, c := range list {
		switch c {
		case contract.ChannelSMS:
			sel.sms = true
		case contract.ChannelEmail:
			sel.email = true
		default:
			unknown = append(unknown, fmt.Sprintf("%q", c))
		}
	}
	switch {
	case len(unknown) > 0:
		r.add("channels", CodeChannels, `channels has unknown %s; the only channels are "sms" and "email"`, strings.Join(unknown, ", "))
	case !sel.any():
		r.add("channels", CodeChannels, `channels must list "sms", "email" or both; an SMS-only brief proposes ["sms"]`)
	default:
		return sel, true
	}
	return channels{}, false
}

// copyMatchesChannels reports copy that does not fit the channel list. Both
// directions matter: a missing text would fail at send time, and a text for
// a channel the marketer did not ask for would suggest a message that never
// goes out.
func (r *run) copyMatchesChannels(in Input, sel channels) {
	fields := []struct {
		name, text, channel, what string
		selected                  bool
	}{
		{content.FieldSMSBody, in.SMSBody, contract.ChannelSMS, "the SMS text", sel.sms},
		{content.FieldEmailSubject, in.EmailSubject, contract.ChannelEmail, "the email subject", sel.email},
		{content.FieldEmailBody, in.EmailBody, contract.ChannelEmail, "the email body", sel.email},
	}
	for _, f := range fields {
		if r.bad[f.name] {
			continue
		}
		empty := strings.TrimSpace(f.text) == ""
		switch {
		case f.selected && empty:
			r.add(f.name, CodeCopyMismatch, "%s is empty but %q is in channels; write %s", f.name, f.channel, f.what)
		case !f.selected && !empty:
			r.add(f.name, CodeCopyMismatch, `%s must be "" because %q is not in channels; remove it, or add %q to channels`, f.name, f.channel, f.channel)
		}
	}
}

// rule is step 3: the segment validator, whose errors become issues on
// rule.<path>. The normalised rule is returned only when it is valid.
func (r *run) rule(in Input, cat segment.Catalog) (segment.Rule, bool) {
	if r.bad["rule"] {
		return segment.Rule{}, false
	}
	norm, errs := segment.Validate(in.Rule, cat)
	r.ruleErrors(errs)
	return norm, len(errs) == 0
}

func (r *run) ruleErrors(errs []segment.FieldError) {
	for _, e := range errs {
		r.add("rule."+e.Path, e.Code, "%s", e.Message)
	}
}

// channelReach is how many people the audience has on one channel.
type channelReach struct {
	name string
	n    int
}

// reach lists the audience's size on each selected channel, in the order sms,
// email.
func reach(sel channels, c crmclient.Count) []channelReach {
	var out []channelReach
	if sel.sms {
		out = append(out, channelReach{contract.ChannelSMS, c.SMS})
	}
	if sel.email {
		out = append(out, channelReach{contract.ChannelEmail, c.Email})
	}
	return out
}

// audience is the empty-audience half of step 4: a rule that reaches nobody
// on any selected channel is a proposal nobody can send. A channel that is
// empty while another is not is fine; the marketer sees both counts.
func (r *run) audience(sel channels, c crmclient.Count) {
	var parts []string
	for _, ch := range reach(sel, c) {
		if ch.n > 0 {
			return
		}
		parts = append(parts, fmt.Sprintf("%s %d", ch.name, ch.n))
	}
	if len(parts) == 0 {
		return
	}
	r.add("rule", CodeAudienceEmpty,
		"the audience is empty on the selected channels; widen the rule (%d people match in total, reachable: %s)", c.Total, strings.Join(parts, ", "))
}

// content is step 5: the copy of the selected channels, measured after
// personalisation for the longest first name of each channel's own audience.
// It returns the worst-case lengths, the SMS analysis and whether the
// audience's names (not the text) decided the SMS's encoding.
//
// The validation itself is content.ValidateChannels, the function approval
// calls too, so the composer never proposes copy that approval then refuses.
func (r *run) content(in Input, sel channels, c crmclient.Count) (worst map[string]int, sms *content.SMSInfo, names content.NamesEffect) {
	if !sel.any() {
		return nil, nil, content.NamesNoEffect
	}
	smsNames := content.FirstNames{MaxLen: c.MaxFirstNameLen.SMS, NonGSM: smsNonGSM(c.NonGSMNames)}
	emailNames := content.FirstNames{MaxLen: c.MaxFirstNameLen.Email}
	longest := func(field string) int {
		if field == content.FieldSMSBody || field == content.FieldAltSMSBody {
			return smsNames.MaxLen
		}
		return emailNames.MaxLen
	}

	// Fields of a channel that is not selected are blank here and
	// ValidateChannels does not look at them. The "empty" issues of the
	// selected ones are dropped below: emptiness was already judged, against
	// the channels, in bounds.
	var d content.Draft
	if sel.sms {
		d.SMSBody = in.SMSBody
	}
	if sel.email {
		d.EmailSubject, d.EmailBody = in.EmailSubject, in.EmailBody
	}
	vars := content.DefaultVars()

	sizes := map[string]size{
		content.FieldSMSBody:      sizeOf(d.SMSBody, vars, smsNames, true),
		content.FieldEmailSubject: sizeOf(d.EmailSubject, vars, emailNames, false),
		content.FieldEmailBody:    sizeOf(d.EmailBody, vars, emailNames, false),

		content.FieldAltSMSBody:      sizeOf(in.AltSMSBody, vars, smsNames, true),
		content.FieldAltEmailSubject: sizeOf(in.AltEmailSubject, vars, emailNames, false),
		content.FieldAltEmailBody:    sizeOf(in.AltEmailBody, vars, emailNames, false),
	}
	for _, is := range content.ValidateChannels(d, vars, content.DefaultLimits(), sel.sms, sel.email, smsNames.MaxLen, emailNames.MaxLen) {
		if is.Code == content.CodeEmpty {
			continue
		}
		r.add(is.Field, is.Code, "%s", contentMessage(is, sizes[is.Field].usesName, longest(is.Field)))
	}
	// The alternate is held to the same rules with the same audience-wide
	// longest names, so a name from either language's customers fits.
	alt := content.Alt{Language: in.AltLanguage, SMSBody: in.AltSMSBody, EmailSubject: in.AltEmailSubject, EmailBody: in.AltEmailBody}
	for _, is := range content.ValidateAlt(alt, in.Language, vars, content.DefaultLimits(), sel.sms, sel.email, smsNames.MaxLen, emailNames.MaxLen) {
		r.add(is.Field, is.Code, "%s", contentMessage(is, sizes[is.Field].usesName, longest(is.Field)))
	}

	worst = make(map[string]int, 2)
	if s := sizes[content.FieldSMSBody]; sel.sms && s.parsed {
		worst[content.FieldSMSBody] = s.length
		info := s.sms.Info
		sms, names = &info, s.sms.Effect
	}
	if s := sizes[content.FieldEmailSubject]; sel.email && s.parsed {
		worst[content.FieldEmailSubject] = s.length
	}
	return worst, sms, names
}

// smsNonGSM is the SMS number of the count's non_gsm_names, nil where the CRM
// did not report it. Only an SMS has an encoding for a name to change.
func smsNonGSM(c *crmclient.ChannelInts) *int {
	if c == nil {
		return nil
	}
	return &c.SMS
}

// size is a template sized for the longest first name.
type size struct {
	parsed   bool             // false when the template has syntax issues
	usesName bool             // whether the template personalises with the first name
	length   int              // the worst-case length in characters
	sms      content.SMSWorst // the worst-case SMS, for the SMS body only
}

// sizeOf sizes text with the same functions the limits are checked with, so
// the number shown is the number enforced. The SMS body also gets its encoding
// for the audience's names.
func sizeOf(text string, vars map[string]content.Var, names content.FirstNames, isSMS bool) size {
	tpl, issues := content.Parse(text, vars)
	if len(issues) > 0 {
		return size{}
	}
	s := size{parsed: true, usesName: slices.Contains(tpl.Vars(), content.VarFirstName)}
	if isSMS {
		s.sms = tpl.WorstSMS(names)
		s.length = s.sms.Chars
		return s
	}
	s.length = utf8.RuneCountInString(tpl.WorstRender(names.MaxLen))
	return s
}

// contentMessage words a content issue for Claude, with the numbers it needs
// to fix the text. Both length codes report the issue's own number, which is
// the worst case (content.Validate reports the larger of the two lengths): a
// body that is too long for the fallback name is usually longer still for the
// longest one, and a repair sized to the smaller number would fail again and
// cost another round.
func contentMessage(is content.Issue, usesName bool, longest int) string {
	if is.Code == content.CodeTooLong || is.Code == content.CodeTooLongWorstCase {
		if !usesName {
			return fmt.Sprintf("%s is %d characters; the limit is %d", is.Field, is.Actual, is.Limit)
		}
		return fmt.Sprintf("%s is %d characters for the longest first name in this audience (%d characters); the limit is %d",
			is.Field, is.Actual, longest, is.Limit)
	}
	return is.Field + ": " + is.Message
}

// languageCoverage is the D-024 check: every language the audience has
// consented customers in, on a selected channel, must get the primary copy or
// a complete alternate. A count without a language split (nil) is unknown and
// raises nothing.
func (r *run) languageCoverage(in Input, sel channels, c crmclient.Count) {
	if c.Languages == nil {
		return
	}
	// A main copy in the wrong language is reported alone: the coverage of the
	// alternate is judged again once the main copy is right.
	if want := requiredPrimary(c.Languages, sel); want != "" && (in.Language == "tr" || in.Language == "en") && in.Language != want {
		r.primaryLanguage(want, sel, c.Languages)
		return
	}
	langs := make([]domain.LanguageCount, len(c.Languages))
	for i, l := range c.Languages {
		langs[i] = domain.LanguageCount{Language: l.Language, Total: l.Total, SMS: l.SMS, Email: l.Email}
	}
	missing := domain.UncoveredLanguages(langs, in.Language, altCopy(in), sel.sms, sel.email)
	if len(missing) == 0 {
		return
	}
	var parts []string
	for _, m := range missing {
		var per []string
		for _, l := range c.Languages {
			if l.Language != m {
				continue
			}
			if sel.sms {
				per = append(per, fmt.Sprintf("%d on sms", l.SMS))
			}
			if sel.email {
				per = append(per, fmt.Sprintf("%d on email", l.Email))
			}
		}
		parts = append(parts, fmt.Sprintf("%q (%s consented customers)", m, strings.Join(per, ", ")))
	}
	r.add(content.FieldAltLanguage, CodeMissingLanguageCopy,
		"the audience has consented customers whose language no copy covers: %s. Set alt_language to that language and write alt_sms_body, "+
			"alt_email_subject and alt_email_body for the selected channels in it, with the same offer, tone and variables and within the same limits",
		strings.Join(parts, "; "))
}

// altCopy is the alternate copy of an input, nil when there is no language.
func altCopy(in Input) *domain.AltCopy {
	if in.AltLanguage == "" {
		return nil
	}
	return &domain.AltCopy{Language: in.AltLanguage, SMSBody: in.AltSMSBody, EmailSubject: in.AltEmailSubject, EmailBody: in.AltEmailBody}
}

// altUnused reports an alternate for a language nobody on the selected
// channels speaks: harmless, but the marketer should know.
func altUnused(in Input, sel channels, c crmclient.Count) bool {
	if in.AltLanguage == "" || c.Languages == nil {
		return false
	}
	for _, l := range c.Languages {
		if l.Language == in.AltLanguage && ((sel.sms && l.SMS > 0) || (sel.email && l.Email > 0)) {
			return false
		}
	}
	return true
}

// requiredPrimary is the language of the main copy that the audience calls
// for (D-024, amended): Turkish when Turkish speakers have consented on a
// chosen channel, English when only English speakers have. "" when no known
// language is reached, which leaves the brief's language alone.
func requiredPrimary(langs []crmclient.LanguageCount, sel channels) string {
	reached := func(language string) bool {
		for _, l := range langs {
			if l.Language == language && ((sel.sms && l.SMS > 0) || (sel.email && l.Email > 0)) {
				return true
			}
		}
		return false
	}
	switch {
	case reached("tr"):
		return "tr"
	case reached("en"):
		return "en"
	}
	return ""
}

// primaryLanguage reports a main copy in a language the audience does not call
// for, with the split, so one repair can fix it.
func (r *run) primaryLanguage(want string, sel channels, langs []crmclient.LanguageCount) {
	var parts []string
	for _, l := range langs {
		var per []string
		if sel.sms {
			per = append(per, fmt.Sprintf("%d on sms", l.SMS))
		}
		if sel.email {
			per = append(per, fmt.Sprintf("%d on email", l.Email))
		}
		parts = append(parts, fmt.Sprintf("%q: %s", l.Language, strings.Join(per, ", ")))
	}
	other := "en"
	if want == "en" {
		other = "tr"
	}
	r.add("language", CodePrimaryLanguage,
		"the copy languages follow the audience, not the brief: the consented customers speak %s. Write the main copy in %q and set language to %q; "+
			"if the audience also has consented %q speakers on a chosen channel, write alt_language %q with its alt_ texts. name and audience_summary stay in the brief's language",
		strings.Join(parts, "; "), want, want, other, other)
}
