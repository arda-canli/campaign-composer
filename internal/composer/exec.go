package composer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// Fixed tool results Claude can read. They are short because they cost
// tokens on every later request.
const (
	errUnknownTool     = "unknown tool"
	errTooManyCalls    = "too many tool calls in one turn"
	errTwoProposals    = "call propose_campaign once per turn"
	errTwoQuestions    = "call ask_marketer once per turn"
	errAskAfterPropose = "propose_campaign was accepted this turn; ask before proposing when you need an answer first"
	errToolTimeout     = "the tool timed out; try again, or continue without it"
	errNotFound        = "not found"
)

// maxSummaryRunes bounds a step summary: it is built from a rule that was
// not validated yet, and the UI shows it on one line.
const maxSummaryRunes = 200

// outcome is what running one tool call produced.
type outcome struct {
	content string // the tool_result's JSON text
	isError bool
	// audience is set by a successful count, for the audience event.
	audience *AudienceEvent
	// proposal is set by a valid proposal: the call ends the run.
	proposal *proposal.Proposal
	// issues is set by an invalid proposal, which costs a repair.
	issues []proposal.Issue
	// question is set by a valid ask_marketer.
	question string
	// retry means the proposal's input was not a JSON object: the turn is
	// dropped and the request re-issued.
	retry bool
	// fail ends the run at once.
	fail *Failure
}

// plan is a tool call parsed and ready: its summary is for the routing slip,
// and run does the work, with the call's own timeout in ctx. Parsing first
// lets the step start event go out before any I/O.
type plan struct {
	summary string
	run     func(ctx context.Context) outcome
}

func (r *run) plan(c llm.Block) plan {
	switch c.ToolName {
	case toolCount:
		return r.planCount(c.Input)
	case toolSample:
		return r.planSample(c.Input)
	case toolFind:
		return r.planFind(c.Input)
	case toolAsk:
		return r.planAsk(c.Input)
	default:
		return r.planPropose(c.Input)
	}
}

// invalid is a plan for an input Claude can fix: it runs nothing.
func invalid(summary string, issues ...proposal.Issue) plan {
	return plan{summary: summary, run: func(context.Context) outcome { return issuesOutcome(issues) }}
}

func (r *run) planCount(raw json.RawMessage) plan {
	const label = "Count the audience"
	var in struct {
		Rule json.RawMessage `json:"rule"`
	}
	if is := decodeInput(raw, &in); is != nil {
		return invalid(label, *is)
	}
	rule, is := decodeRule(in.Rule)
	if is != nil {
		return invalid(label, *is)
	}
	return plan{summary: r.describe(rule), run: func(ctx context.Context) outcome {
		c, err := r.e.opts.CRM.Count(ctx, rule)
		if err != nil {
			return r.crmOutcome(ctx, err)
		}
		return outcome{
			content:  compact(countResult{Rule: c.Rule, Description: c.Description, Total: c.Total, SMS: c.SMS, Email: c.Email, Both: c.Both, MaxFirstNameLen: c.MaxFirstNameLen, Languages: c.Languages}),
			audience: &AudienceEvent{Total: c.Total, SMS: c.SMS, Email: c.Email, Both: c.Both, Description: c.Description},
		}
	}}
}

func (r *run) planSample(raw json.RawMessage) plan {
	const label = "Sample the audience"
	var in struct {
		Rule  json.RawMessage `json:"rule"`
		Limit *int            `json:"limit"`
	}
	if is := decodeInput(raw, &in); is != nil {
		return invalid(label, *is)
	}
	rule, is := decodeRule(in.Rule)
	if is != nil {
		return invalid(label, *is)
	}
	summary := r.describe(rule)
	if in.Limit == nil || *in.Limit < minSampleLimit || *in.Limit > maxSampleLimit {
		return invalid(summary, proposal.Issue{Field: "limit", Code: contract.FieldOutOfRange, Message: "limit must be a whole number from 1 to 5"})
	}
	limit := *in.Limit
	return plan{summary: summary, run: func(ctx context.Context) outcome {
		cs, err := r.e.opts.CRM.Sample(ctx, rule, limit, r.seed)
		if err != nil {
			return r.crmOutcome(ctx, err)
		}
		out := make([]sampledCustomer, len(cs))
		for i, c := range cs {
			out[i] = sampledCustomer{
				FirstName: c.FirstName, LastInitial: c.LastInitial, City: c.City, District: c.District,
				SMSConsent: c.SMSConsent, EmailConsent: c.EmailConsent, LastCartAdd: c.LastCartAdd, LastPurchase: c.LastPurchase,
			}
		}
		return outcome{content: compact(struct {
			Customers []sampledCustomer `json:"customers"`
		}{out})}
	}}
}

func (r *run) planFind(raw json.RawMessage) plan {
	const label = "Look up a customer"
	var in struct {
		Query *string `json:"query"`
	}
	if is := decodeInput(raw, &in); is != nil {
		return invalid(label, *is)
	}
	if in.Query == nil {
		return invalid(label, proposal.Issue{Field: "query", Code: contract.FieldRequired, Message: "query is required"})
	}
	query := *in.Query
	if n := utf8.RuneCountInString(query); n < contract.MinQueryRunes || n > contract.MaxQueryRunes {
		return invalid(label, proposal.Issue{Field: "query", Code: contract.FieldOutOfRange, Message: "query must be 2 to 100 characters"})
	}
	return plan{summary: label, run: func(ctx context.Context) outcome {
		cs, err := r.e.opts.CRM.FindCustomers(ctx, query, findResultLimit)
		if err != nil {
			return r.crmOutcome(ctx, err)
		}
		out := make([]foundCustomer, len(cs))
		for i, c := range cs {
			out[i] = foundCustomer{
				ID: c.ID, Email: c.Email, Phone: c.Phone,
				sampledCustomer: sampledCustomer{
					FirstName: c.FirstName, LastInitial: c.LastInitial, City: c.City, District: c.District,
					SMSConsent: c.SMSConsent, EmailConsent: c.EmailConsent, LastCartAdd: c.LastCartAdd, LastPurchase: c.LastPurchase,
				},
			}
		}
		return outcome{content: compact(struct {
			Customers []foundCustomer `json:"customers"`
		}{out})}
	}}
}

func (r *run) planAsk(raw json.RawMessage) plan {
	const label = "Ask the marketer"
	var in struct {
		Question *string `json:"question"`
	}
	if is := decodeInput(raw, &in); is != nil {
		return invalid(label, *is)
	}
	var q string
	if in.Question != nil {
		q = strings.TrimSpace(*in.Question)
	}
	if n := utf8.RuneCountInString(q); n < 1 || n > maxQuestionRunes {
		return invalid(label, proposal.Issue{Field: "question", Code: contract.FieldOutOfRange, Message: "question must be 1 to 300 characters"})
	}
	return plan{summary: label, run: func(context.Context) outcome { return outcome{question: q} }}
}

func (r *run) planPropose(raw json.RawMessage) plan {
	return plan{summary: "Propose campaign", run: func(ctx context.Context) outcome {
		p, issues, err := proposal.Validate(ctx, raw, r.e.opts.Catalog, r.e.opts.CRM, r.brief)
		var notJSON *proposal.ErrInvalidJSON
		switch {
		case errors.As(err, &notJSON):
			return outcome{retry: true}
		case err != nil:
			return r.crmOutcome(ctx, err)
		case len(issues) > 0:
			return outcome{content: compact(issuesBody{issues}), isError: true, issues: issues}
		}
		return outcome{proposal: &p}
	}}
}

// describe is the routing slip's text for a rule. The rule is Claude's and
// not validated yet, so the text is clipped.
func (r *run) describe(rule segment.Rule) string {
	return clip(segment.Describe(rule, r.e.opts.Catalog), maxSummaryRunes)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// crmOutcome sorts a failure of a CRM call by who can fix it. Claude fixes a
// rule or a request the CRM refused and a tool that was slow; a CRM that is
// down fails the run, because asking Claude again cannot help.
func (r *run) crmOutcome(callCtx context.Context, err error) outcome {
	var (
		badRule  *crmclient.InvalidRuleError
		badReq   *crmclient.RequestError
		notFound *crmclient.NotFoundError
		down     *crmclient.UnavailableError
	)
	switch {
	case callCtx.Err() != nil:
		// The call's own timeout: the run's context is checked by the caller
		// first, so this is only the tool being slow. The client wraps the
		// context's error in its own type, which is why the context itself
		// is asked and not the error.
		return errorOutcome(errToolTimeout)
	case errors.As(err, &badRule):
		issues := make([]proposal.Issue, len(badRule.Errors))
		for i, fe := range badRule.Errors {
			field := "rule"
			if fe.Path != "" {
				field += "." + fe.Path
			}
			issues[i] = proposal.Issue{Field: field, Code: fe.Code, Message: fe.Message}
		}
		return issuesOutcome(issues)
	case errors.As(err, &badReq):
		if len(badReq.Fields) == 0 {
			code := badReq.Code
			if code == "" {
				code = "rejected"
			}
			return issuesOutcome([]proposal.Issue{{Field: "request", Code: code, Message: badReq.Detail}})
		}
		issues := make([]proposal.Issue, len(badReq.Fields))
		for i, f := range badReq.Fields {
			issues[i] = proposal.Issue{Field: f.Field, Code: f.Code, Message: f.Message}
		}
		return issuesOutcome(issues)
	case errors.As(err, &notFound):
		return errorOutcome(errNotFound)
	case errors.As(err, &down):
		r.e.opts.Log.WarnContext(r.ctx, "composer crm unavailable", "status", down.Status)
		return outcome{fail: &Failure{Code: CodeCRMUnavailable, Message: msgCRM}}
	}
	return outcome{fail: &Failure{Code: CodeInternal, Message: msgInternal}}
}

func errorOutcome(msg string) outcome {
	return outcome{content: compact(struct {
		Error string `json:"error"`
	}{msg}), isError: true}
}

func issuesOutcome(issues []proposal.Issue) outcome {
	return outcome{content: compact(issuesBody{issues}), isError: true}
}

type issuesBody struct {
	Issues []proposal.Issue `json:"issues"`
}

// decodeInput reads a tool's input strictly: an unknown field is an error, so
// a misspelt one cannot pass as a missing one.
func decodeInput(raw []byte, dst any) *proposal.Issue {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		var extra json.RawMessage
		if err = dec.Decode(&extra); errors.Is(err, io.EOF) {
			return nil
		}
		return &proposal.Issue{Field: "input", Code: "invalid_input", Message: "the input has data after the JSON object"}
	}
	var typeErr *json.UnmarshalTypeError
	msg := "the input is not valid: " + err.Error()
	if errors.As(err, &typeErr) {
		if typeErr.Field == "" {
			msg = "the input must be a JSON object"
		} else {
			msg = typeErr.Field + " has the wrong type: expected " + typeErr.Type.String() + ", got a JSON " + typeErr.Value
		}
	}
	return &proposal.Issue{Field: "input", Code: "invalid_input", Message: msg}
}

// decodeRule reads the rule of a rule-taking tool. It only checks the shape:
// the CRM validates the content, and says what is wrong in words Claude can
// act on.
func decodeRule(raw json.RawMessage) (segment.Rule, *proposal.Issue) {
	if len(raw) == 0 {
		return segment.Rule{}, &proposal.Issue{Field: "rule", Code: contract.FieldRequired, Message: "rule is required"}
	}
	rule, err := segment.DecodeRule(raw)
	if err != nil {
		return segment.Rule{}, &proposal.Issue{Field: "rule", Code: "invalid_rule", Message: strings.TrimPrefix(err.Error(), "decode segment rule: ")}
	}
	return rule, nil
}

// compact encodes a tool result as compact JSON without HTML escaping, which
// would only cost tokens.
func compact(v any) string {
	b, err := encode(v)
	if err != nil {
		// The result types are ours and always encodable.
		return `{"error":"internal error"}`
	}
	return string(b)
}

type countResult struct {
	Rule            segment.Rule          `json:"rule"`
	Description     string                `json:"description"`
	Total           int                   `json:"total"`
	SMS             int                   `json:"sms"`
	Email           int                   `json:"email"`
	Both            int                   `json:"both"`
	MaxFirstNameLen crmclient.ChannelInts `json:"max_first_name_len"`
	// Languages is the consented audience per channel by language; left out
	// when the CRM did not report it, because unknown is not "nobody".
	Languages []crmclient.LanguageCount `json:"languages,omitempty"`
}

// sampledCustomer is what Claude sees of a sampled customer: no id, no
// contact data. It never needs them, and an id from a sample would let it
// skip find_customer's disambiguation.
type sampledCustomer struct {
	FirstName    string     `json:"first_name"`
	LastInitial  string     `json:"last_initial"`
	City         string     `json:"city"`
	District     string     `json:"district,omitempty"`
	SMSConsent   bool       `json:"sms_consent"`
	EmailConsent bool       `json:"email_consent"`
	LastCartAdd  *time.Time `json:"last_cart_add"`
	LastPurchase *time.Time `json:"last_purchase"`
}

// foundCustomer adds the id, to use in a customer condition, and the contact
// data as the CRM masked it, to tell two people with one name apart.
type foundCustomer struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email"`
	Phone string    `json:"phone"`
	sampledCustomer
}
