package composer

import (
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// Event is one UI event of a run (design §6). Data is one of the *Event
// structs below, by value. The engine calls emit synchronously from the
// goroutine of Run, never concurrently, so a consumer needs no locking of
// its own for ordering.
type Event struct {
	Type string
	Data any
}

// The event types.
const (
	EventStep       = "step"
	EventAudience   = "audience"
	EventDraft      = "draft"
	EventValidation = "validation"
	EventProposal   = "proposal"
	EventQuestion   = "question"
	EventError      = "error"
	EventDone       = "done"
)

// The phases of a step event.
const (
	PhaseStart = "start"
	PhaseDone  = "done"
	PhaseError = "error"
)

// StepEvent is one line of the routing slip. Summary is ours, built from the
// tool's input and never from model text.
type StepEvent struct {
	Turn int `json:"turn"`
	// Seq numbers the tool calls of the run from 1, across turns. The start
	// event of a call and its done or error event carry the same Seq, so a UI
	// can key a row on it: turn and tool name alone collide when one turn calls
	// a tool twice.
	Seq     int    `json:"seq"`
	Tool    string `json:"tool"`
	Phase   string `json:"phase"`
	MS      int64  `json:"ms"`
	Summary string `json:"summary"`
}

// AudienceEvent is the size of the audience after a count. Both is how many
// consented to both channels, as the CRM counted it.
type AudienceEvent struct {
	Total       int    `json:"total"`
	SMS         int    `json:"sms"`
	Email       int    `json:"email"`
	Both        int    `json:"both"`
	Description string `json:"description"`
}

// DraftEvent is the decoded text so far of one string field of the proposal
// being written. Text is the whole value, not just what is new.
type DraftEvent struct {
	Field string `json:"field"`
	Text  string `json:"text"`
}

// ValidationEvent reports the validation of a proposal. Repair is the number
// of invalid proposals so far, which drives the "repaired" banner.
type ValidationEvent struct {
	OK     bool             `json:"ok"`
	Repair int              `json:"repair"`
	Issues []proposal.Issue `json:"issues"`
}

// ProposalEvent is the validated proposal as the review screen shows it. It
// carries what the backend computed (the normalised rule, the fresh count,
// the worst-case lengths), never what Claude claimed. The draft's version is
// the run layer's to add: only it saves the draft.
type ProposalEvent struct {
	Name            string       `json:"name"`
	Rule            segment.Rule `json:"rule"`
	Description     string       `json:"description"`
	AudienceSummary string       `json:"audience_summary"`
	Channels        []string     `json:"channels"`
	Language        string       `json:"language"`
	SMSBody         string       `json:"sms_body"`
	EmailSubject    string       `json:"email_subject"`
	EmailBody       string       `json:"email_body"`
	// The alternate copy (D-024); all empty when the audience needs none.
	AltLanguage     string             `json:"alt_language"`
	AltSMSBody      string             `json:"alt_sms_body"`
	AltEmailSubject string             `json:"alt_email_subject"`
	AltEmailBody    string             `json:"alt_email_body"`
	Count           CountView          `json:"count"`
	WorstCase       map[string]int     `json:"worst_case"`
	SMS             *content.SMSInfo   `json:"sms"`
	Warnings        []proposal.Warning `json:"warnings"`
}

// CountView is an audience count as the UI shows it.
type CountView struct {
	Total           int                   `json:"total"`
	SMS             int                   `json:"sms"`
	Email           int                   `json:"email"`
	Both            int                   `json:"both"`
	MaxFirstNameLen crmclient.ChannelInts `json:"max_first_name_len"`
	// NonGSMNames is how many of the consented people have a first name with a
	// character outside GSM-7, as the CRM counted them; nil is unknown.
	NonGSMNames *crmclient.ChannelInts `json:"non_gsm_names"`
	// Languages is the consented audience split by language; nil is unknown.
	Languages []crmclient.LanguageCount `json:"languages"`
}

// QuestionEvent is Claude's question to the marketer.
type QuestionEvent struct {
	Text string `json:"text"`
}

// ErrorEvent is a failure, in words for the marketer.
type ErrorEvent struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// DoneEvent is the last event of every run.
type DoneEvent struct {
	End End `json:"end"`
}
