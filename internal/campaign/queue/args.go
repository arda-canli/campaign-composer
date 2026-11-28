package queue

import (
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// Queue names. Each channel has its own queue so the two workers' concurrency
// and pacing are independent: a stalled email provider cannot starve SMS.
const (
	QueueSMS     = "send_sms"
	QueueEmail   = "send_email"
	QueueDefault = river.QueueDefault
)

// queueFor is the send queue of ch. A value that is not a channel goes to the
// default queue, where no send worker listens, rather than to a real channel's
// queue.
func queueFor(ch domain.Channel) string {
	switch ch {
	case domain.ChannelSMS:
		return QueueSMS
	case domain.ChannelEmail:
		return QueueEmail
	default:
		return QueueDefault
	}
}

// SendArgs is the job that sends one message. It carries only the message
// id: the recipient, the variables and the state are read from the messages
// table, which is the single source of truth, so a retried job can never send
// stale data.
type SendArgs struct {
	MessageID uuid.UUID      `json:"message_id"`
	Channel   domain.Channel `json:"channel"`
}

// Kind implements river.JobArgs.
func (SendArgs) Kind() string { return "message.send" }

// InsertOpts implements river.JobArgsWithInsertOpts: the job goes to its
// channel's queue, and it is tried at most six times (backend-plan 3.5). That
// counts failed attempts only: a snooze (a 429 or a paced wait) does not use
// one up, so the send worker bounds those itself.
func (a SendArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queueFor(a.Channel), MaxAttempts: 6}
}

// MaterializeArgs is the job that turns one page of an approved campaign's
// audience into message rows and send jobs. A campaign's audience is a chain
// of these, one page per job, each inserting the next in its own transaction.
type MaterializeArgs struct {
	CampaignID uuid.UUID      `json:"campaign_id"`
	Channel    domain.Channel `json:"channel"`
	// After is the keyset cursor into the CRM's export, the Next of the
	// previous page; nil means the first page.
	After *uuid.UUID `json:"after,omitempty"`
	// ScheduleID is the scheduling this chain belongs to (D-023); nil for a
	// campaign sent at once. Every page carries it, the continuations too: it
	// is what a job that fires after an unschedule recognises itself as stale
	// by, and it makes a re-schedule's jobs differ from the old ones under
	// River's unique-by-args.
	ScheduleID *uuid.UUID `json:"schedule_id,omitempty"`
}

// Kind implements river.JobArgs.
func (MaterializeArgs) Kind() string { return "campaign.materialize" }

// InsertOpts implements river.JobArgsWithInsertOpts. A second job with the
// same args is dropped by River, so approving twice (a double click, a retried
// request) cannot start two chains. River's default unique states include
// completed, so a finished page keeps blocking its duplicate until it is
// cleaned up; that is harmless, because the cursor differs on every page.
//
// It is tried up to 12 times: with the worker's backoff (1 s doubling to
// 60 s) a page waits out a CRM outage of about five minutes before the
// campaign is given up on.
// The job stays on the default queue, where no send worker listens.
func (MaterializeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}, MaxAttempts: 12}
}
