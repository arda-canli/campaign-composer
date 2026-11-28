package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// draftRequest is the body of PATCH and of the dry-run check. A field that is
// absent leaves the draft's value alone; an empty copy field clears it, which
// turns its channel off.
type draftRequest struct {
	// Version is the draft's version the edit was made from. PATCH requires
	// it; the check ignores it.
	Version *int    `json:"version"`
	Name    *string `json:"name"`
	// Brief replaces the campaign's brief, while Claude has not drafted from it.
	Brief        *string       `json:"brief"`
	Rule         *segment.Rule `json:"rule"`
	SMSBody      *string       `json:"sms_body"`
	EmailSubject *string       `json:"email_subject"`
	EmailBody    *string       `json:"email_body"`
	// Language and AltCopy (D-024) are tri-state: absent keeps the stored
	// value, null clears it, a value replaces it. Clients that predate the
	// alternate copy never send them, and must not wipe what is stored.
	Language optional[string]       `json:"language"`
	AltCopy  optional[altCopyInput] `json:"alt_copy"`
}

// altCopyInput is the alternate-language copy as the client sends it.
type altCopyInput struct {
	Language     string `json:"language"`
	SMSBody      string `json:"sms_body"`
	EmailSubject string `json:"email_subject"`
	EmailBody    string `json:"email_body"`
}

// optional tells an absent JSON member (Set false), a null (Set, Val nil) and
// a value (Set, Val non-nil) apart, which a plain pointer cannot.
type optional[T any] struct {
	Set bool
	Val *T
}

// UnmarshalJSON implements json.Unmarshaler. It is only called for a member
// that is present, which is what makes Set true. Unknown fields inside the
// value are refused like everywhere else in the body.
func (o *optional[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Val = nil
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var v T
	if err := dec.Decode(&v); err != nil {
		return err
	}
	o.Val = &v
	return nil
}

// issueView is one problem with a draft. Rule problems are named
// "rule.<path>", copy problems by the field they are in.
type issueView struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// warningView is something the marketer should know that does not stop a save.
type warningView struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Languages is set by missing_language_copy: the uncovered languages with
	// their counts.
	Languages []domain.LanguageCount `json:"languages,omitempty"`
}

// Warning codes.
const (
	warnNoRule          = "no_rule"
	warnNoCopy          = "no_copy"
	warnNoSMSAudience   = "no_sms_audience"
	warnNoEmailAudience = "no_email_audience"
	warnSMSUCS2         = "sms_ucs2"
	warnSMSMultipart    = "sms_multipart"
	// warnMissingLanguageCopy is a language the audience speaks that has no
	// copy of its own (D-024); those customers get the main copy.
	warnMissingLanguageCopy = "missing_language_copy"
)

// draftFields is the draft as it would be after the edit.
type draftFields struct {
	name string
	// brief is the new brief, nil when the edit leaves it alone.
	brief               *string
	rule                *segment.Rule
	sms, subject, email string
	// language is the primary copy's language, "" when unknown; alt is the
	// alternate copy, nil when there is none.
	language string
	alt      *domain.AltCopy
}

// merge applies the edit to the stored campaign. Copy that is only whitespace
// counts as cleared, and is stored as "": it has no channel, and a blank
// string in the database would mean nothing to anyone.
func merge(c domain.Campaign, req draftRequest) draftFields {
	d := draftFields{name: c.Name, rule: c.Rule, sms: c.SMSBody, subject: c.EmailSubject, email: c.EmailBody, language: c.Language, alt: c.AltCopy}
	if req.Brief != nil {
		d.brief = req.Brief
		// The name the brief gave follows the brief; a name the marketer chose
		// (or sends in the same request) does not.
		if req.Name == nil && c.Name == derivedName(c.Brief) {
			d.name = derivedName(*req.Brief)
		}
	}
	if req.Name != nil {
		d.name = strings.TrimSpace(*req.Name)
	}
	if req.Rule != nil {
		d.rule = req.Rule
	}
	for _, f := range []struct{ dst, src *string }{{&d.sms, req.SMSBody}, {&d.subject, req.EmailSubject}, {&d.email, req.EmailBody}} {
		if f.src == nil {
			continue
		}
		*f.dst = *f.src
		if strings.TrimSpace(*f.dst) == "" {
			*f.dst = ""
		}
	}
	if req.Language.Set {
		d.language = ""
		if req.Language.Val != nil {
			d.language = *req.Language.Val
		}
	}
	if req.AltCopy.Set {
		d.alt = nil
		// An alternate with every field blank is none: it has no copy to send.
		if a := req.AltCopy.Val; a != nil && strings.TrimSpace(a.Language+a.SMSBody+a.EmailSubject+a.EmailBody) != "" {
			d.alt = &domain.AltCopy{Language: a.Language, SMSBody: blankToEmpty(a.SMSBody), EmailSubject: blankToEmpty(a.EmailSubject), EmailBody: blankToEmpty(a.EmailBody)}
		}
	}
	return d
}

// blankToEmpty stores copy that is only whitespace as "", like the primary's.
func blankToEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return s
}

// evaluation is everything a save or a check learns about an edit.
type evaluation struct {
	fields      draftFields
	rule        *segment.Rule // normalised; nil when there is none or it was refused
	description string
	audience    *domain.Audience
	issues      []issueView
	warnings    []warningView
	worstCase   worstCaseView
	sms         *smsView
	// smsNames says whether the audience's names, not the text, decided the
	// SMS's encoding.
	smsNames content.NamesEffect
}

// worstCaseView holds the length of each limited field for the recipient with
// the longest first name, the number the limits (C1) are enforced against.
type worstCaseView struct {
	SMSBody      *int `json:"sms_body,omitempty"`
	EmailSubject *int `json:"email_subject,omitempty"`
}

// smsView says how the SMS goes out: its encoding, how many parts it takes
// and its length in characters, all for the worst-case recipient.
type smsView struct {
	Encoding content.Encoding `json:"encoding"`
	Parts    int              `json:"parts"`
	Chars    int              `json:"chars"`
}

// evaluate validates the edit the way a save and a check both need: it merges
// it into the stored draft, validates the rule against the catalog, counts the
// audience with the CRM, and validates the copy of each channel that has any
// against the longest first name of that channel's audience (C1, C2).
//
// The returned error is only for a CRM that could not answer; everything the
// marketer can fix is in evaluation.issues.
func (a *API) evaluate(ctx context.Context, c domain.Campaign, req draftRequest) (evaluation, error) {
	ev := evaluation{fields: merge(c, req), issues: []issueView{}, warnings: []warningView{}}
	d := ev.fields

	if req.Brief != nil {
		if code, message := briefProblem(*req.Brief); code != "" {
			ev.issues = append(ev.issues, issueView{Field: "brief", Code: code, Message: message})
		}
	}
	if req.Name != nil {
		ev.issues = append(ev.issues, nameIssues(d.name)...)
	}

	var count *crmclient.Count
	if d.rule != nil {
		cat := a.catalog()
		norm, errs := segment.Validate(*d.rule, cat)
		if len(errs) == 0 {
			got, err := a.crm.Count(ctx, norm)
			var invalid *crmclient.InvalidRuleError
			switch {
			case errors.As(err, &invalid):
				errs = invalid.Errors
			case err != nil:
				return evaluation{}, fmt.Errorf("count audience: %w", err)
			default:
				ev.rule, ev.description, count = &norm, segment.Describe(norm, cat), &got
				ev.audience = &domain.Audience{
					Total: got.Total, SMS: got.SMS, Email: got.Email, Both: &got.Both,
					MaxFirstNameLen: domain.ChannelInts{SMS: got.MaxFirstNameLen.SMS, Email: got.MaxFirstNameLen.Email},
					NonGSMNames:     nonGSMNames(got.NonGSMNames),
					Languages:       languageCounts(got.Languages),
				}
			}
		}
		for _, fe := range errs {
			ev.issues = append(ev.issues, issueView{Field: "rule." + fe.Path, Code: fe.Code, Message: fe.Message})
		}
	}

	smsOn := strings.TrimSpace(d.sms) != ""
	emailOn := strings.TrimSpace(d.subject) != "" || strings.TrimSpace(d.email) != ""
	// Without a rule there is no audience, so no names to size the copy for: the
	// fallback sizes it, and no name is assumed to have letters outside GSM-7.
	smsNames, emailNames := content.FirstNames{NonGSM: new(0)}, content.FirstNames{}
	if count != nil {
		smsNames = content.FirstNames{MaxLen: count.MaxFirstNameLen.SMS, NonGSM: smsNonGSM(count.NonGSMNames)}
		emailNames = content.FirstNames{MaxLen: count.MaxFirstNameLen.Email}
	}
	for _, f := range []struct{ field, text string }{
		{content.FieldSMSBody, valueOf(req.SMSBody)}, {content.FieldEmailSubject, valueOf(req.EmailSubject)}, {content.FieldEmailBody, valueOf(req.EmailBody)},
	} {
		if hasNUL(f.text) {
			ev.issues = append(ev.issues, issueView{Field: f.field, Code: fieldInvalid, Message: strings.ReplaceAll(f.field, "_", " ") + " must not contain NUL characters"})
		}
	}
	draft := content.Draft{SMSBody: d.sms, EmailSubject: d.subject, EmailBody: d.email}
	for _, i := range content.ValidateChannels(draft, a.vars, a.limits, smsOn, emailOn, smsNames.MaxLen, emailNames.MaxLen) {
		ev.issues = append(ev.issues, issueView{Field: i.Field, Code: i.Code, Message: i.Message})
	}

	if req.Language.Set && req.Language.Val != nil && *req.Language.Val != "tr" && *req.Language.Val != "en" {
		ev.issues = append(ev.issues, issueView{Field: "language", Code: content.CodeInvalid, Message: `language must be "tr" or "en"`})
	}
	if d.alt != nil {
		alt := content.Alt{Language: d.alt.Language, SMSBody: d.alt.SMSBody, EmailSubject: d.alt.EmailSubject, EmailBody: d.alt.EmailBody}
		for _, f := range []struct{ field, text string }{
			{content.FieldAltSMSBody, alt.SMSBody}, {content.FieldAltEmailSubject, alt.EmailSubject}, {content.FieldAltEmailBody, alt.EmailBody},
		} {
			if hasNUL(f.text) {
				ev.issues = append(ev.issues, issueView{Field: f.field, Code: fieldInvalid, Message: strings.ReplaceAll(f.field, "_", " ") + " must not contain NUL characters"})
			}
		}
		for _, i := range content.ValidateAlt(alt, d.language, a.vars, a.limits, smsOn, emailOn, smsNames.MaxLen, emailNames.MaxLen) {
			ev.issues = append(ev.issues, issueView{Field: i.Field, Code: i.Code, Message: i.Message})
		}
	}

	a.size(&ev, smsOn, emailOn, smsNames, emailNames)
	ev.warnings = append(ev.warnings, warnings(ev, smsOn, emailOn, count)...)
	return ev, nil
}

func valueOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nameIssues(name string) []issueView {
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return []issueView{{Field: "name", Code: fieldEmpty, Message: "name must not be empty"}}
	case n > maxNameRunes:
		return []issueView{{Field: "name", Code: fieldTooLong, Message: fmt.Sprintf("name must be at most %d characters, got %d", maxNameRunes, n)}}
	case hasNUL(name):
		return []issueView{{Field: "name", Code: fieldInvalid, Message: "name must not contain NUL characters"}}
	}
	return nil
}

// size fills in the worst-case lengths and the SMS encoding. A field whose
// template does not parse has no length to speak of (its issues say why). The
// SMS is sized by content.WorstSMS, which also decides its encoding for the
// audience's names, and the subject by the same sizing without an encoding: the
// number shown is the number ValidateChannels enforces.
func (a *API) size(ev *evaluation, smsOn, emailOn bool, sms, email content.FirstNames) {
	d := ev.fields
	if smsOn {
		if tpl, issues := content.Parse(d.sms, a.vars); len(issues) == 0 {
			w := tpl.WorstSMS(sms)
			ev.worstCase.SMSBody = &w.Chars
			ev.sms = &smsView{Encoding: w.Info.Encoding, Parts: w.Info.Parts, Chars: w.Chars}
			ev.smsNames = w.Effect
		}
	}
	if emailOn && strings.TrimSpace(d.subject) != "" {
		if tpl, issues := content.Parse(d.subject, a.vars); len(issues) == 0 {
			chars := utf8.RuneCountInString(tpl.WorstRender(email.MaxLen))
			ev.worstCase.EmailSubject = &chars
		}
	}
}

// nonGSMNames is the count's non_gsm_names as the draft stores it: nil stays
// nil, because unknown is not zero.
func nonGSMNames(c *crmclient.ChannelInts) *domain.ChannelInts {
	if c == nil {
		return nil
	}
	return &domain.ChannelInts{SMS: c.SMS, Email: c.Email}
}

// languageCounts is the count's language split as the draft stores it: nil
// stays nil, because unknown is not "nobody".
func languageCounts(in []crmclient.LanguageCount) []domain.LanguageCount {
	if in == nil {
		return nil
	}
	out := make([]domain.LanguageCount, len(in))
	for i, l := range in {
		out[i] = domain.LanguageCount{Language: l.Language, Total: l.Total, SMS: l.SMS, Email: l.Email}
	}
	return out
}

// smsNonGSM is the SMS number of the count's non_gsm_names, nil where the CRM
// did not report it. Only an SMS has an encoding for a name to change.
func smsNonGSM(c *crmclient.ChannelInts) *int {
	if c == nil {
		return nil
	}
	return &c.SMS
}

// warnings are the things approval or the marketer will care about that do not
// stop a draft from being saved: what is still missing, a channel nobody can
// be reached on, and an SMS that is longer on the wire than it looks.
func warnings(ev evaluation, smsOn, emailOn bool, count *crmclient.Count) []warningView {
	var out []warningView
	add := func(code, message string) { out = append(out, warningView{Code: code, Message: message}) }
	if ev.fields.rule == nil {
		add(warnNoRule, "No audience yet: describe who should receive this campaign.")
	}
	if !smsOn && !emailOn {
		add(warnNoCopy, "No message yet: write an SMS or an email.")
	}
	if count != nil && smsOn && count.SMS == 0 {
		add(warnNoSMSAudience, "Nobody in this audience has consented to SMS, so the SMS would reach no one.")
	}
	if count != nil && emailOn && count.Email == 0 {
		add(warnNoEmailAudience, "Nobody in this audience has consented to email, so the email would reach no one.")
	}
	if w, ok := missingLanguageCopy(ev, smsOn, emailOn); ok {
		out = append(out, w)
	}
	if ev.sms != nil && ev.sms.Encoding == content.EncodingUCS2 {
		switch ev.smsNames {
		case content.NamesNonGSM:
			add(warnSMSUCS2, fmt.Sprintf("%d of the people reached by SMS have a first name with characters outside the GSM alphabet (such as ç, ğ, ı, İ, ş): their SMS is sent as UCS-2, at most 70 characters per part.", count.NonGSMNames.SMS))
		case content.NamesUnknown:
			add(warnSMSUCS2, "This audience was counted before its first names were checked for characters outside the GSM alphabet (such as ç, ğ, ı, İ, ş), so UCS-2 is assumed for the worst case: at most 70 characters per part.")
		default:
			add(warnSMSUCS2, "This SMS has characters outside the GSM alphabet (such as ç, ğ, ı, İ, ş), so it is sent as UCS-2: at most 70 characters per part.")
		}
	}
	if ev.sms != nil && ev.sms.Parts > 1 {
		add(warnSMSMultipart, fmt.Sprintf("This SMS needs %d parts for the recipients with the longest names, and each part is billed.", ev.sms.Parts))
	}
	return out
}

// missingLanguageCopy warns about languages the audience speaks that neither
// the main copy nor a complete alternate covers. They still get the main copy,
// so this never stops a save or an approval (D-024). Nothing is said while the
// audience's languages are unknown, or when there is no way to tell which
// language the main copy is in.
func missingLanguageCopy(ev evaluation, smsOn, emailOn bool) (warningView, bool) {
	d := ev.fields
	if ev.audience == nil || ev.audience.Languages == nil || (d.language == "" && d.alt == nil) {
		return warningView{}, false
	}
	missing := domain.UncoveredLanguages(ev.audience.Languages, d.language, d.alt, smsOn, emailOn)
	if len(missing) == 0 {
		return warningView{}, false
	}
	var counts []domain.LanguageCount
	for _, l := range ev.audience.Languages {
		if slices.Contains(missing, l.Language) {
			counts = append(counts, l)
		}
	}
	return warningView{
		Code:      warnMissingLanguageCopy,
		Message:   fmt.Sprintf("Customers who speak %s have no copy in their language and will get the main copy.", strings.Join(missing, ", ")),
		Languages: counts,
	}, true
}

// editable refuses a campaign that is not a draft at version (version 0 means
// any version: the check does not care which).
func editable(c domain.Campaign, version int) error {
	if c.Status == domain.StatusScheduled {
		return fmt.Errorf("campaign %s is scheduled; unschedule it first: %w", c.ID, store.ErrScheduled)
	}
	if c.Status != domain.StatusDraft || (version != 0 && c.Version != version) {
		return fmt.Errorf("campaign %s is %s at version %d, not a draft at version %d: %w", c.ID, c.Status, c.Version, version, store.ErrConflict)
	}
	return nil
}

// draftProblem is the 422 of a refused edit.
type draftProblem struct {
	extendedProblem
	Issues   []issueView   `json:"issues"`
	Warnings []warningView `json:"warnings"`
}

// patch saves an edit of a draft: nothing is saved unless the whole result
// validates, and what is saved includes the rule as the catalog spells it, its
// description and the audience counted just now.
func (a *API) patch(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	var req draftRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var fe fieldErrors
	switch {
	case req.Version == nil:
		fe.add("version", fieldRequired, "send the version of the draft you edited")
	case *req.Version < 1:
		fe.add("version", fieldOutOfRange, "version must be at least 1, got %d", *req.Version)
	}
	if fe.reject(w, r) {
		return
	}

	ctx := r.Context()
	cur, err := a.store.GetCampaign(ctx, id)
	if err == nil {
		err = editable(cur, *req.Version)
	}
	if err != nil {
		a.metrics.edit(opPatch, a.storeFailure(w, r, "patch", "campaign", err))
		return
	}
	ev, err := a.evaluate(ctx, cur, req)
	if err != nil {
		a.metrics.edit(opPatch, resultUnavailable)
		a.crmUnavailable(w, r, "patch", err)
		return
	}
	if len(ev.issues) > 0 {
		a.metrics.edit(opPatch, resultInvalid)
		doc := draftProblem{extendedProblem: newExtended(r, CodeInvalidDraft, "the draft has problems; nothing was saved"), Issues: ev.issues, Warnings: ev.warnings}
		writeExtended(w, r, doc)
		return
	}

	d := ev.fields
	saved, err := a.store.UpdateDraft(ctx, id, *req.Version, domain.Draft{
		Name: d.name, Rule: ev.rule, RuleDescription: ev.description,
		SMSBody: d.sms, EmailSubject: d.subject, EmailBody: d.email, Language: d.language, AltCopy: d.alt, Audience: ev.audience, Brief: d.brief,
	})
	if err != nil {
		// A concurrent edit between the read above and this write is a
		// conflict like any other.
		a.metrics.edit(opPatch, a.storeFailure(w, r, "patch", "campaign", err))
		return
	}
	a.metrics.edit(opPatch, resultOK)
	a.log.DebugContext(ctx, "draft saved", slog.String("campaign_id", id.String()), slog.Int("version", saved.Version))
	view := newCampaignView(saved, domain.NewCounts(), a.clock.Now())
	if err := a.attachPendingQuestion(ctx, &view, saved); err != nil {
		// The edit is saved; only the question could not be read. The next read
		// of the campaign shows it, so this is not worth failing the save for.
		a.log.WarnContext(ctx, "could not read the pending question", slog.String("campaign_id", id.String()), slog.Any("error", err))
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}

// checkView is the answer of the dry run.
type checkView struct {
	// OK means a save of the same edit would succeed.
	OK       bool             `json:"ok"`
	Issues   []issueView      `json:"issues"`
	Warnings []warningView    `json:"warnings"`
	Audience *domain.Audience `json:"audience"`
	// RuleDescription is the rule in words, empty while there is none.
	RuleDescription string        `json:"rule_description"`
	WorstCase       worstCaseView `json:"worst_case"`
	SMS             *smsView      `json:"sms"`
}

// check answers what a PATCH of the same body would, without saving anything:
// the review screen calls it as the marketer types, so its counters are always
// the server's, not a guess made in the browser.
func (a *API) check(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	var req draftRequest
	if !decodeBody(w, r, &req) {
		return
	}

	ctx := r.Context()
	cur, err := a.store.GetCampaign(ctx, id)
	if err == nil {
		err = editable(cur, 0)
	}
	if err == nil && req.Brief != nil && a.records != nil {
		// A save of this edit would be refused for the brief, so the check says
		// so too.
		var drafted bool
		if drafted, err = a.records.HasConversation(ctx, id); err == nil && drafted {
			err = fmt.Errorf("campaign %s: %w", id, store.ErrBriefLocked)
		}
	}
	if err != nil {
		a.metrics.edit(opCheck, a.storeFailure(w, r, "check", "campaign", err))
		return
	}
	ev, err := a.evaluate(ctx, cur, req)
	if err != nil {
		a.metrics.edit(opCheck, resultUnavailable)
		a.crmUnavailable(w, r, "check", err)
		return
	}
	result := resultOK
	if len(ev.issues) > 0 {
		result = resultInvalid
	}
	a.metrics.edit(opCheck, result)
	httpx.WriteJSON(w, http.StatusOK, checkView{
		OK: len(ev.issues) == 0, Issues: ev.issues, Warnings: ev.warnings, Audience: ev.audience,
		RuleDescription: ev.description, WorstCase: ev.worstCase, SMS: ev.sms,
	})
}

// crmUnavailable answers a CRM that could not count the audience: a 503 the
// marketer can only retry, or, for a saved rule the CRM refuses, a 409 that
// asks them to edit it. The cause is logged, never sent: it can name hosts.
func (a *API) crmUnavailable(w http.ResponseWriter, r *http.Request, op string, err error) {
	// A saved rule the crm refuses (its catalog changed since) is not an
	// outage: asking again cannot help, so say what will.
	var invalid *crmclient.InvalidRuleError
	if errors.As(err, &invalid) {
		a.log.LogAttrs(r.Context(), slog.LevelWarn, "the crm refused a saved rule", slog.String("op", op), slog.Any("error", err))
		problem(w, r, http.StatusConflict, CodeConflict, "the saved audience rule no longer fits the CRM's catalog; edit the rule and try again")
		return
	}
	level := slog.LevelError
	if errors.Is(err, context.Canceled) {
		level = slog.LevelDebug // the browser went away; nothing is wrong
	}
	a.log.LogAttrs(r.Context(), level, "request failed", slog.String("op", op), slog.Any("error", err))
	problem(w, r, http.StatusServiceUnavailable, CodeUnavailable, "the audience service could not answer; try again in a moment")
}
