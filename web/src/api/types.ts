// The wire shapes of the backend, written out by hand from the Go views so a
// contract drift shows up as a type error here and not as a blank screen.
// Sources:
//   internal/campaign/api/shapes.go, draft.go, messages.go, system.go   (REST)
//   internal/campaign/api/funnel.go, sample.go, stats.go, app.go        (insight routes, T13, and /v1/app)
//   internal/messaging/contract/contract.go                             (what a provider counted)
//   internal/composer/events.go, runner/                                (compose stream)
//   internal/campaign/api/compose_records.go                            (Claude's last proposal, the compose runs: T15)
//   internal/campaign/live/hub.go                                       (Snapshot)
//   internal/auth/auth.go                                               (session)
//   internal/platform/httpx/problem.go                                  (problem documents)
//   docs/plan/tasks/T10a-api-wiring.md §3-§5                            (app, composing, provider stats)
//
// JSON is snake_case and times are RFC 3339 UTC strings. A value that can be
// absent is `null`, never missing, except where a field says optional.

export type Channel = 'sms' | 'email'

export type CampaignStatus = 'draft' | 'scheduled' | 'approving' | 'sending' | 'completed' | 'failed'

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
  /**
   * How many consented to both channels, as the CRM counted it. Null for an audience saved before
   * that was counted: unknown, not zero. It cannot be worked out from total, sms and email, because
   * the audience also holds people with no consent: sms + email - total is only a lower bound.
   */
  both: number | null
  /** The longest first name per channel: what the worst-case length check uses. */
  max_first_name_len: ChannelInts
  /**
   * How many consented people per channel have a first name with a character outside GSM-7 (ç, ğ,
   * ı, İ, ş...): an SMS to them is UCS-2, at 70 characters per part, whatever the template says.
   * Null for an audience saved before the CRM counted them: unknown, not zero. The worst case then
   * assumes UCS-2.
   */
  non_gsm_names: ChannelInts | null
  /**
   * The consented audience split by language (D-024), the largest first. Null for an audience saved
   * before the CRM reported it: unknown, which is not "nobody speaks anything". The screen then says
   * nothing about languages.
   */
  languages: LanguageCount[] | null
}

/** How many people speak a language, and how many of them consented to each channel. */
export interface LanguageCount {
  language: string
  total: number
  sms: number
  email: number
}

/** The copy in the other language (D-024); the four fields are always there, a channel the copy does not use is "". */
export interface AltCopy {
  language: string
  sms_body: string
  email_subject: string
  email_body: string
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
  /** The language the main copy is written in (`tr` or `en`); null when unknown (D-024). */
  language: string | null
  /** The copy for the people who speak the other language; null when there is none (they then get the main copy). */
  alt_copy: AltCopy | null
  /** The channels whose copy is non-empty; never null. */
  channels: Channel[]
  audience: Audience | null
  /** The estimate counted when the campaign was scheduled; null for a campaign that was not (D-023). `audience` is then the count at the start. */
  scheduled_audience: Audience | null
  /** True while a compose run holds the campaign (T10a §3). */
  composing: boolean
  /** The question Claude asked and nobody has answered; null for anything but a draft that is waiting on one (T16). */
  pending_question: string | null
  approved_by: string | null
  approved_at: string | null
  /** When a scheduled campaign starts (RFC 3339); null for any other status. */
  send_at: string | null
  materialized_at: string | null
  completed_at: string | null
  /** On a draft it can be a schedule that could not start: `schedule_audience_empty`, `schedule_crm_unavailable` or `schedule_rule_rejected`. */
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
  /** Why a failed campaign failed, or why a schedule could not start (a draft); null for any other. */
  failure_reason: string | null
  /** When a scheduled campaign starts (RFC 3339); null for any other status. */
  send_at: string | null
  /** The channels whose copy is non-empty, as on the full campaign; never null. */
  channels: Channel[]
  /** Whether an audience rule is saved: `audience` is its count, which can be null for a rule never counted. */
  has_rule: boolean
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
  /** Absent keeps it, null clears it, a value replaces it (D-024). */
  language?: string | null
  /** Absent keeps it, null removes the alternate copy, an object replaces it (D-024). */
  alt_copy?: AltCopy | null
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
  /** `missing_language_copy`: the uncovered languages with their counts. */
  languages?: LanguageCount[]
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
  /** The recipient's language; null when none was recorded (D-024). */
  language: string | null
  /** The language of the copy they were sent: the other one when the campaign had no copy for theirs; null when unknown. */
  copy_language: string | null
  /** The Idempotency-Key the send carried: the message id. */
  idempotency_key: string
  /**
   * Every call made to the messaging service for this message, in order (T16, D-020). Empty for a
   * message sent before attempts were recorded: `attempts` is the integer counter and stays a number.
   */
  attempt_log: AttemptRecord[]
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
  /** The most messages accepted within any one second: the send rate as the provider saw it (S1). */
  max_in_any_second: number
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

/** How fast the worker sends, with the rate the pacer really aims at (the cap less its headroom). */
export interface Pacing {
  sms_per_sec: number
  email_per_sec: number
  /** The share of the cap left unused, 0.1 = 10%. */
  headroom: number
  target_sms_per_sec: number
  target_email_per_sec: number
}

export interface AppInfo {
  environment: Environment
  llm: { mode: LlmMode; model: string }
  user: { username: string; display_name: string }
  version: string
  pacing: Pacing
  /** The CRM's size as the catalog cache last read it; null until the first reading. */
  customers: number | null
}

export interface ServiceStatus {
  /** api, postgres, worker (when the deployment says where it is), crm, sms-service, email-service. */
  name: string
  /** "" for the services that have none (postgres, worker). */
  mode: string
  status: 'up' | 'down'
  latency_ms: number
}

/** The depth of one River queue: send_sms, send_email and default. */
export interface QueueDepth {
  name: string
  available: number
  running: number
  retryable: number
  scheduled: number
}

/** One channel's throttle. */
export interface PacerState {
  channel: Channel
  /** The rate the pacer aims at, messages a second. */
  target_per_sec: number
  paused: boolean
  /** When a 429 pause ends; null while not paused. */
  paused_until: string | null
  /** How far ahead the send slots are booked. */
  reserved_ahead_ms: number
}

/** `queues` and `pacer` are null when that part could not be read (not empty: empty would claim all is quiet). */
export interface SystemStatus {
  services: ServiceStatus[]
  queues: QueueDepth[] | null
  pacer: PacerState[] | null
  checked_at: string
}

/** GET /v1/session/demo: the demo account, offered only when the api runs with DEMO_SIGNIN_PREFILL. */
export interface DemoCredentials {
  username: string
  password: string
}

export interface Session {
  username: string
  display_name: string
  expires_at: string
}

// --- Insight routes (T13) ------------------------------------------------------

/** One point of the audience funnel; sms and email are null where the CRM was not asked (everyone). */
export interface FunnelStep {
  label: string
  total: number
  sms: number | null
  email: number | null
  /** How many consented to both channels; null for everyone, where the CRM was not asked. */
  both: number | null
}

/** The audience of the rule with one condition left out; it carries no overlap. */
export interface FunnelWithout extends Omit<FunnelStep, 'both'> {
  index: number
}

export interface Funnel {
  /** The campaign version the funnel was built for. */
  rule_version: number
  customers: number
  /** steps[0] is every customer, steps[i] the audience after the first i conditions. */
  steps: FunnelStep[]
  without: FunnelWithout[]
  /** The condition that removes the largest share of those before it; null with no condition. */
  narrowest: number | null
}

/** A person of the sample, masked by the CRM. */
export interface SampleCustomer {
  first_name: string
  last_initial: string
  city: string
  district: string | null
  sms_consent: boolean
  email_consent: boolean
  email: string
  phone: string
  /** The person's language; null when the CRM has none. */
  language: string | null
  /** The copy of each of the campaign's channels as this person would be sent it (D-024), as saved. */
  rendered: Partial<Record<Channel, { copy_language: string | null; sms_body?: string; email_subject?: string; email_body?: string }>>
}

export interface Sample {
  rule_version: number
  customers: SampleCustomer[]
}

export interface LatencyStat {
  n: number
  /** Milliseconds; null while no message has the interval. */
  p50: number | null
  p95: number | null
  max: number | null
}

export interface RunChannelStats {
  total: number
  states: Partial<StateCounts>
  reasons: Array<{ state: MessageState; code: string; label: string; count: number }>
  attempts: Array<{ attempts: number; count: number }>
  retries: number
  retries_by_cause: RetriesByCause
  reports: ReportCounts
  timing: RunTiming
  latency_ms: { queue_to_accept: LatencyStat; accept_to_delivered: LatencyStat }
  /** The channel's messages by recipient language (D-024); it adds up to `total`. A null language is the messages with none recorded. */
  languages: Array<{ language: string | null; total: number; states: Partial<StateCounts> }>
  rate: {
    bucket_seconds: number
    /** At one-second resolution whatever the buckets are, so it can be set against the per-second cap. */
    peak_per_second: number
    series: Array<{ t: string; n: number }>
  }
}

/** A channel that has sent nothing is null. */
export interface RunStats {
  generated_at: string
  /** Customers, not messages: one person with an SMS and an email counts once. */
  people: { targeted: number; sent: number; delivered: number }
  channels: { sms: RunChannelStats | null; email: RunChannelStats | null }
}

// --- The attempt record, retries by cause and run timing (T16, D-020) -----------------------------------------------------
// One block, so it merges cleanly with the other additions to this file.

/** How one call to the messaging service ended (domain.AttemptOutcome); a closed set. */
export type AttemptOutcome = 'accepted' | 'replayed' | 'rate_limited' | 'unavailable' | 'timeout' | 'rejected' | 'network'

/** One call to the messaging service, as the inspector's timeline shows it. */
export interface AttemptRecord {
  /** The message's attempt counter when the call was made: 1 for the first call. */
  attempt: number
  outcome: AttemptOutcome
  /** The response's status; null when no response arrived. */
  http_status: number | null
  /** The provider's problem code, or ours; null when there is none. */
  error_code: string | null
  /** The outcome in plain English, written by the server. */
  label: string
  started_at: string
  duration_ms: number
}

/**
 * The attempts that did not settle their message because another one followed, by what went wrong.
 * A replay is a success (the service had already accepted the key), so it is counted apart.
 */
export interface RetriesByCause {
  rate_limited: number
  unavailable: number
  timeout: number
  network: number
  replays: number
}

/** Delivery reports received for a channel: the ones that moved a message, and the ones that arrived after it had finished. */
export interface ReportCounts {
  applied: number
  stale: number
}

/** When a channel's run started and ended; a moment that has not happened is null. */
export interface RunTiming {
  first_queued: string | null
  first_accepted: string | null
  last_accepted: string | null
  last_finished: string | null
}

// --- Live status (SSE, event "status") ---------------------------------------

/** One channel's throttle at the time of a snapshot. A pause that has ended is not a pause. */
export interface ChannelPacing {
  paused: boolean
  /** When the pause ends; null unless paused. */
  paused_until: string | null
}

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
  /**
   * The throttle of each channel the campaign sends on: the conveyor's jam. Present only while the
   * campaign is approving or sending; null otherwise, and when the throttle could not be read (the
   * counts are still good).
   */
  pacing: Partial<Record<Channel, ChannelPacing>> | null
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
  /**
   * Besides the usual ones: `scheduled` (409: the campaign is scheduled, unschedule it to change it) and
   * `send_at_out_of_range` (422: the send time is not from 1 minute to 30 days ahead; `errors` names `send_at`).
   */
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
  /**
   * The number of the tool call within the run, from 1 and across turns. A call's start and its
   * done or error event share it, so a row can be keyed on it: turn and tool collide when a turn
   * calls one tool twice. The next run of a conversation starts again at 1.
   */
  seq: number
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
  /** How many consented to both channels: a fresh count always has it. */
  both: number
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
  /** The copy for the other language; all four are "" when the audience needs none (D-024). */
  alt_language: string
  alt_sms_body: string
  alt_email_subject: string
  alt_email_body: string
  /** The fresh count the proposal was checked against: always with its overlap. */
  count: Audience & { both: number }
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

/**
 * The answer to stopping a compose run (202). The run then ends on its own stream as `done` with
 * `end: "canceled"`, the draft unchanged and the campaign free to compose again.
 */
export interface ComposeCancel {
  run_id: string
}

// --- Claude's last proposal and the compose runs (T15) ---------------------------

/**
 * The draft as Claude last saw it. The marketer's own edits do not change it, so it is what
 * "Reset to Claude's draft" returns to and what "what changed" is measured against. `rule` is null
 * for a proposal stored before the rule was kept with it.
 */
export interface Proposal {
  name: string
  rule: Rule | null
  rule_description: string
  sms_body: string
  email_subject: string
  email_body: string
  /** Null for a proposal stored before the languages were kept, and where there is none (D-024). */
  language: string | null
  alt_language: string | null
  alt_sms_body: string | null
  alt_email_subject: string | null
  alt_email_body: string | null
}

/** GET /v1/campaigns/{id}/proposal: null until Claude has proposed something. */
export interface ProposalAnswer {
  proposal: Proposal | null
}

/** How one compose run went and what it cost. It holds nothing that was said. */
export interface ComposeRun {
  /** What started the run. */
  kind: 'brief' | 'message' | 'answer'
  end: ComposeEnd
  /** The stable failure code of a run that failed; null otherwise. */
  failure_code: string | null
  turns: number
  /** How many invalid proposals Claude had to repair. */
  repairs: number
  tokens: { input: number; output: number; cache_read: number; cache_write: number }
  started_at: string
  finished_at: string
  /** Who asked, as the marketer is named in the app. */
  user: string
}

/** GET /v1/campaigns/{id}/runs: newest first, at most the 30 a campaign allows. */
export interface ComposeRuns {
  runs: ComposeRun[]
}
