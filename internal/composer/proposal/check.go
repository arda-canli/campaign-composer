package proposal

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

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

// firstNameVar is the one personalisation variable the CRM can size.
const firstNameVar = "first_name"

// content is step 5: the copy of the selected channels, measured after
// personalisation for the longest first name among them. It returns the
// worst-case lengths and the SMS analysis.
//
// The CRM reports the longest first name per channel. The draft is sized with
// the larger of the selected channels' numbers, so that one validation pass
// covers it; that is slightly pessimistic for a channel with shorter names.
func (r *run) content(in Input, sel channels, c crmclient.Count) (worst map[string]int, sms *content.SMSInfo) {
	if !sel.any() {
		return nil, nil
	}
	longest := 0
	if sel.sms {
		longest = max(longest, c.MaxFirstNameLen.SMS)
	}
	if sel.email {
		longest = max(longest, c.MaxFirstNameLen.Email)
	}

	// Fields of a channel that is not selected are blank here, so the only
	// thing content.Validate can say about them is "empty", which is dropped
	// below with the selected fields' own: emptiness was already judged,
	// against the channels, in bounds.
	var d content.Draft
	if sel.sms {
		d.SMSBody = in.SMSBody
	}
	if sel.email {
		d.EmailSubject, d.EmailBody = in.EmailSubject, in.EmailBody
	}
	vars := content.DefaultVars()

	sizes := map[string]size{
		content.FieldSMSBody:      sizeOf(d.SMSBody, vars, longest),
		content.FieldEmailSubject: sizeOf(d.EmailSubject, vars, longest),
		content.FieldEmailBody:    sizeOf(d.EmailBody, vars, longest),
	}
	for _, is := range content.Validate(d, vars, content.DefaultLimits(), content.MaxLens{firstNameVar: longest}) {
		if is.Code == content.CodeEmpty {
			continue
		}
		r.add(is.Field, is.Code, "%s", contentMessage(is, sizes[is.Field], longest))
	}

	worst = make(map[string]int, 2)
	for _, f := range []string{content.FieldSMSBody, content.FieldEmailSubject} {
		if s := sizes[f]; s.parsed && selectedField(f, sel) {
			worst[f] = s.length
		}
	}
	if s := sizes[content.FieldSMSBody]; sel.sms && s.parsed {
		info := content.AnalyzeSMS(s.rendered)
		sms = &info
	}
	return worst, sms
}

func selectedField(field string, sel channels) bool {
	if field == content.FieldSMSBody {
		return sel.sms
	}
	return sel.email
}

// size is a template rendered for the longest first name.
type size struct {
	parsed   bool   // false when the template has syntax issues
	usesName bool   // whether the template personalises with the first name
	rendered string // the worst-case render
	length   int    // its length in characters
}

func sizeOf(text string, vars map[string]content.Var, longest int) size {
	tpl, issues := content.Parse(text, vars)
	if len(issues) > 0 {
		return size{}
	}
	rendered := worstRender(tpl, longest)
	return size{
		parsed:   true,
		usesName: slices.Contains(tpl.Vars(), firstNameVar),
		rendered: rendered,
		length:   utf8.RuneCountInString(rendered),
	}
}

// worstRender renders tpl for the longest first name: a name of n characters,
// or the fallback where that is longer, since a customer with no name gets
// the fallback. All occurrences of a variable take the same value, so the
// longer of the two renders is the longer for every template. 'x' stands in
// for the name's letters; only the length matters, except that a real name
// with a Turkish letter could turn a GSM-7 SMS into UCS-2.
func worstRender(tpl content.Template, n int) string {
	long := tpl.Render(map[string]string{firstNameVar: strings.Repeat("x", n)})
	fallback := tpl.Render(nil)
	if utf8.RuneCountInString(fallback) > utf8.RuneCountInString(long) {
		return fallback
	}
	return long
}

// contentMessage words a content issue for Claude, with the numbers it needs
// to fix the text. Both length codes report the worst case, not the number
// content.Validate happened to find first: a body that is too long for the
// fallback name is usually longer still for the longest one, and a repair
// sized to the smaller number would fail again and cost another round.
func contentMessage(is content.Issue, s size, longest int) string {
	if (is.Code == content.CodeTooLong || is.Code == content.CodeTooLongWorstCase) && s.parsed {
		if !s.usesName {
			return fmt.Sprintf("%s is %d characters; the limit is %d", is.Field, s.length, is.Limit)
		}
		return fmt.Sprintf("%s is %d characters for the longest first name in this audience (%d characters); the limit is %d",
			is.Field, s.length, longest, is.Limit)
	}
	return is.Field + ": " + is.Message
}
