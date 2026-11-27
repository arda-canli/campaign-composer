// The wire shapes of the backend, written out by hand from the Go views so a
// contract drift shows up as a type error here and not as a blank screen.
// Sources:
//   internal/campaign/api/shapes.go, draft.go, messages.go, system.go   (REST)
//   internal/composer/events.go, runner/                                (compose stream)
//   internal/campaign/live/hub.go                                       (Snapshot)
//   internal/auth/auth.go                                               (session)
//   internal/platform/httpx/problem.go                                  (problem documents)
//   docs/plan/tasks/T10a-api-wiring.md §3-§5                            (app, composing, provider stats)
//
// JSON is snake_case and times are RFC 3339 UTC strings. A value that can be
// absent is `null`, never missing, except where a field says optional.

export type Channel = 'sms' | 'email'

export type CampaignStatus = 'draft' | 'approving' | 'sending' | 'completed' | 'failed'

export type MessageState =
  | 'queued'
  | 'sending'
  | 'accepted'
  | 'delivered'
  | 'undelivered'
  | 'failed'
  | 'skipped'

/** Every message state in delivery order, for tallies that must show zeros. */
export const MESSAGE_STATES: readonly MessageState[] = [
  'queued',
  'sending',
  'accepted',
  'delivered',
  'undelivered',
  'failed',
  'skipped',
]

export type StateCounts = Record<MessageState, number>
export type Counts = Record<Channel, StateCounts>

export interface ChannelInts {
  sms: number
  email: number
}

// --- The audience rule (internal/segment) -----------------------------------

export type ConditionType = 'attribute' | 'number' | 'event' | 'spend' | 'customer'

/** A flat tagged union, as in Go: `type` says which of the other fields apply. */
export interface Condition {
  type: ConditionType
  op: string
  field?: string
  values?: string[]
  ids?: string[]
  value?: number
  event?: string
  days?: number
  min_count?: number
  amount?: number
}

export interface Rule {
  conditions: Condition[]
}

/** The size of the audience when it was counted. */
export interface Audience {
  total: number
  sms: number
  email: number
  /** The longest first name per channel: what the worst-case length check uses. */
  max_first_name_len: ChannelInts
}

// --- Campaigns ---------------------------------------------------------------

export interface Campaign {
  id: string
  name: string
  brief: string
  status: CampaignStatus
  version: number
  rule: Rule | null
  rule_description: string
  sms_body: string
  email_subject: string
  email_body: string
  /** The channels whose copy is non-empty; never null. */
  channels: Channel[]
  audience: Audience | null
  /** True while a compose run holds the campaign (T10a §3). */
  composing: boolean
  approved_by: string | null
  approved_at: string | null
  materialized_at: string | null
  completed_at: string | null
  failure_reason: string | null
  created_at: string
  updated_at: string
  counts: Counts
}

export interface CampaignSummary {
  id: string
  name: string
  status: CampaignStatus
  audience: Audience | null
  composing: boolean
  created_at: string
  updated_at: string
  /** Message counts per state, summed over both channels. */
  totals: StateCounts
}

export interface CampaignList {
  campaigns: CampaignSummary[]
  /** Pass as `before` for the next page; null on the last page. */
  next: string | null
}

/** What PATCH and the dry-run check accept: absent means unchanged, "" clears a copy field. */
export interface DraftPatch {
  name?: string
  rule?: Rule
  sms_body?: string
  email_subject?: string
  email_body?: string
}

/** PATCH needs the version the edit was made from; the check ignores it. */
export interface DraftSave extends DraftPatch {
  version: number
}

/** A problem with a draft. Rule problems are named `rule.<path>`. */
export interface Issue {
  field: string
  code: string
  message: string
}

/** Something the marketer should know that does not stop a save. */
export interface Warning {
  code: string
  message: string
}

/** How the SMS goes out for the worst-case recipient (the dry-run check). */
export interface CheckSMS {
  encoding: 'GSM-7' | 'UCS-2'
  parts: number
  chars: number
}

export interface Check {
  /** A save of the same edit would succeed. */
  ok: boolean
  issues: Issue[]
  warnings: Warning[]
  audience: Audience | null
  rule_description: string
  /** Length per limited field for the recipient with the longest first name. */
  worst_case: { sms_body?: number; email_subject?: number }
  sms: CheckSMS | null
}

// --- Messages ----------------------------------------------------------------

export interface MessageRow {
  id: string
  channel: Channel
  state: MessageState
  attempts: number
  /** The recipient's address, masked by the server. */
  to: string
  first_name: string
  error_code: string | null
  queued_at: string
  accepted_at: string | null
  finished_at: string | null
}

export interface MessageList {
  messages: MessageRow[]
  next: string | null
}

export interface DeliveryEvent {
  event_id: string
  status: MessageState
  outcome: string
  occurred_at: string
  received_at: string
}

export interface MessageDetail extends MessageRow {
  provider_message_id: string | null
  error_detail: string | null
  /** The text this recipient gets, rendered from the campaign's templates. */
  rendered: { sms_body?: string; email_subject?: string; email_body?: string }
  /** Delivery reports received, oldest first. */
  events: DeliveryEvent[]
  /** The Idempotency-Key the send carried: the message id. */
  idempotency_key: string
}

export interface MessageQuery {
  channel?: Channel
  state?: MessageState
  limit?: number
  before?: string
}

// --- Provider stats (S2, measured at the provider) --------------------------

export interface ProviderChannelStats {
  accepted: number
  replays: { idempotent: number; after_ack_lost: number }
  /** Refused requests by problem code. */
  rejected: Record<string, number>
  rate_limited: { limiter: number; random: number }
  faults: { '5xx': number; ack_lost: number }
  /** (campaign, recipient) pairs accepted more than once: S2 broken. Must be 0. */
  duplicate_recipients: number
  max_per_recipient: number
}

/** A channel whose provider could not be asked is null. */
export interface ProviderStats {
  sms: ProviderChannelStats | null
  email: ProviderChannelStats | null
  checked_at: string
}

// --- App, system, session ----------------------------------------------------

export type Environment = 'demo' | 'uat'
export type LlmMode = 'demo' | 'anthropic'

export interface AppInfo {
  environment: Environment
  llm: { mode: LlmMode; model: string }
  user: { username: string; display_name: string }
  version: string
}

export interface ServiceStatus {
  name: string
  mode: string
  status: 'up' | 'down'
  latency_ms: number
}

export interface SystemStatus {
  services: ServiceStatus[]
  checked_at: string
}

export interface Session {
  username: string
  display_name: string
  expires_at: string
}

// --- Live status (SSE, event "status") ---------------------------------------

export interface Snapshot {
  campaign_id: string
  status: CampaignStatus
  version: number
  counts: Counts
  /** The same per state, summed over the channels. */
  totals: StateCounts
  materialized_at: string | null
  completed_at: string | null
  failure_reason?: string
  /** When this snapshot was read: the numbers are fresh as of then. */
  at: string
}

// --- Problem documents (RFC 9457 plus our members) ----------------------------

export interface FieldError {
  field: string
  code: string
  message: string
}

/**
 * The error body of every non-2xx answer. `code` is stable and the UI switches
 * on it; `detail` is for people. 422s add issue arrays.
 */
export interface Problem {
  type?: string
  title?: string
  status: number
  detail?: string
  /** The request id, to match a report with a log line. */
  instance?: string
  code?: string
  /** 400 and 422 `invalid_request`: one entry per bad field. */
  errors?: FieldError[]
  /** 422 `invalid_draft` and `not_approvable`: problems of the copy and rule. */
  issues?: Issue[]
  /** 422 `invalid_draft`. */
  warnings?: Warning[]
  /** 422 `not_approvable`: the crm's reasons for refusing the rule. */
  rule_issues?: Issue[]
  /** 422 `not_approvable`: no rule, no copy, an empty audience. */
  reason?: string
}

// --- Compose stream ------------------------------------------------------------

/** Exactly one of the three; 1-1000 characters. */
export type ComposeRequest = { brief: string } | { message: string } | { answer: string }

export type StepPhase = 'start' | 'done' | 'error'

/** How a run ended. */
export type ComposeEnd = 'proposed' | 'question' | 'failed' | 'canceled'

/** First event of every stream: which run this is. */
export interface RunEvent {
  type: 'run'
  run_id: string
}

/** One line of the routing slip. */
export interface StepEvent {
  type: 'step'
  turn: number
  tool: string
  phase: StepPhase
  ms: number
  summary: string
}

export interface AudienceEvent {
  type: 'audience'
  total: number
  sms: number
  email: number
  description: string
}

/** The decoded text so far of one proposal field: the whole value, not a delta. */
export interface DraftEvent {
  type: 'draft'
  field: string
  text: string
}

export interface ValidationEvent {
  type: 'validation'
  ok: boolean
  /** Invalid proposals so far: drives the "repaired" banner. */
  repair: number
  issues: Issue[]
}

/** The validated proposal, with what the backend computed and the saved version. */
export interface ProposalEvent {
  type: 'proposal'
  name: string
  rule: Rule
  description: string
  audience_summary: string
  channels: Channel[]
  language: string
  sms_body: string
  email_subject: string
  email_body: string
  count: Audience
  worst_case: Record<string, number>
  sms: ProposalSMS | null
  warnings: Warning[]
  /** The draft's version after the save: PATCH and approve can use it as is. */
  version: number
}

/** content.SMSInfo: how the SMS is encoded and split. */
export interface ProposalSMS {
  encoding: 'GSM-7' | 'UCS-2'
  units: number
  parts: number
  per_part: number
  non_gsm: string[]
}

export interface QuestionEvent {
  type: 'question'
  text: string
}

export interface ErrorEvent {
  type: 'error'
  code: string
  message: string
}

/** Last event of every run. */
export interface DoneEvent {
  type: 'done'
  end: ComposeEnd
}

export type ComposeEvent =
  | RunEvent
  | StepEvent
  | AudienceEvent
  | DraftEvent
  | ValidationEvent
  | ProposalEvent
  | QuestionEvent
  | ErrorEvent
  | DoneEvent

export type ComposeEventType = ComposeEvent['type']
