import type { AudienceEvent, ComposeEnd, ComposeEvent, Issue, ProposalEvent, StepEvent } from '@/api'
import type { SlipRow } from '@/motion'

export type DraftFieldName = 'sms_body' | 'email_subject' | 'email_body' | 'alt_sms_body' | 'alt_email_subject' | 'alt_email_body'
export type RequestKind = 'brief' | 'message' | 'answer'

export interface DraftText {
  text: string
  /** The draft (1, 2, 3) this text belongs to: a field that still has an older one was rejected. */
  attempt: number
}

export interface AudienceView {
  /** The slip row of the count that produced it. */
  seq: number | null
  total: number
  sms: number
  email: number
  /** Present only when the server counted the overlap. */
  both: number | null
  description: string
}

export interface FailedValidation {
  repair: number
  issues: Issue[]
}

export interface RunView {
  kind: RequestKind
  text: string
  at: number
  runId: string | null
  turn: number
  slip: SlipRow[]
  audiences: AudienceView[]
  drafts: Partial<Record<DraftFieldName, DraftText>>
  attempt: number
  failed: FailedValidation[]
  repaired: number | null
  proposal: ProposalEvent | null
  question: string | null
  error: { code: string; message: string } | null
  end: ComposeEnd | null
}

export function newRun(kind: RequestKind, text: string, at: number): RunView {
  return { kind, text, at, runId: null, turn: 0, slip: [], audiences: [], drafts: {}, attempt: 1, failed: [], repaired: null, proposal: null, question: null, error: null, end: null }
}

const DRAFT_FIELDS: ReadonlySet<string> = new Set<DraftFieldName>(['sms_body', 'email_subject', 'email_body', 'alt_sms_body', 'alt_email_subject', 'alt_email_body'])

// What the stamp on a settled slip row says. A tool that simply finished says nothing and the slip
// writes "done" or "failed" itself. A proposal that ran to the end passed the validator, so it is
// "valid"; one that did not is "rejected" (it goes back to Claude to repair, it is not a failure of
// the run). A question is "asked": it ends the run and waits for the marketer.
function stampOf(tool: string, phase: 'done' | 'error'): string | undefined {
  if (tool === 'propose_campaign') return phase === 'done' ? 'valid' : 'rejected'
  if (tool === 'ask_marketer' && phase === 'done') return 'asked'
  return phase === 'error' ? 'failed' : undefined
}

function stepRows(slip: SlipRow[], event: StepEvent): SlipRow[] {
  const key = String(event.seq)
  const at = slip.findIndex((r) => r.key === key)
  // A call's start and its end share a seq, so a row is found by it and never by turn and tool,
  // which collide when one turn calls a tool twice.
  const base: SlipRow = at >= 0 ? slip[at]! : { key, tool: event.tool, label: event.summary, state: 'running' }
  let row: SlipRow
  if (event.phase === 'start') {
    if (at >= 0) return slip
    row = base
  } else {
    const stamp = stampOf(event.tool, event.phase)
    row = { key, tool: event.tool, label: event.summary, state: event.phase, ms: event.ms, ...(stamp && { stamp }) }
  }
  return at >= 0 ? slip.map((r, i) => (i === at ? row : r)) : [...slip, row]
}

/** The row of the latest count that finished: the one an `audience` event, which follows it at once, belongs to. */
function lastCountSeq(slip: SlipRow[]): number | null {
  const row = slip.findLast((r) => r.tool === 'count_audience' && r.state === 'done')
  return row ? Number(row.key) : null
}

/**
 * Applies one event of a run to what the screen shows. Pure: the run it is given is not touched
 * and what the event does not concern is shared, not copied, so the screen can tell what moved.
 * Everything here is what the server said; nothing is computed from it that the server did not
 * already decide (the validator's verdict, the counts, the numbers in the proposal).
 */
export function reduceRun(run: RunView, event: ComposeEvent): RunView {
  switch (event.type) {
    case 'run':
      return { ...run, runId: event.run_id }
    case 'step':
      return { ...run, slip: stepRows(run.slip, event), turn: event.turn }
    case 'audience': {
      // `both` is the crm's exact overlap of the two channels. A server older than T15 leaves it
      // out, and absent is unknown, never zero.
      const both = (event as Partial<AudienceEvent>).both
      const view: AudienceView = {
        seq: lastCountSeq(run.slip),
        total: event.total,
        sms: event.sms,
        email: event.email,
        both: typeof both === 'number' ? both : null,
        description: event.description,
      }
      return { ...run, audiences: [...run.audiences, view] }
    }
    case 'draft':
      if (!DRAFT_FIELDS.has(event.field)) return run
      return { ...run, drafts: { ...run.drafts, [event.field]: { text: event.text, attempt: run.attempt } } }
    case 'validation':
      if (!event.ok) return { ...run, failed: [...run.failed, { repair: event.repair, issues: event.issues }], attempt: event.repair + 1 }
      return { ...run, repaired: event.repair }
    case 'proposal':
      return { ...run, proposal: event }
    case 'question':
      return { ...run, question: event.text }
    case 'error':
      return { ...run, error: { code: event.code, message: event.message } }
    case 'done':
      return { ...run, end: event.end }
  }
}

/** What a run came to, in the states the screen has a face for (the frames 01 to 05 of app-states.html). */
export type Outcome =
  | 'running'
  | 'proposed'
  | 'asked'
  | 'canceled'
  | 'declined'
  | 'invalid'
  | 'crm_down'
  | 'llm_down'
  | 'llm_auth'
  | 'llm_rejected'
  | 'limits'
  | 'unclear'
  | 'not_saved'
  | 'replaced'
  | 'failed'

// The error codes of internal/composer/types.go and of the runner (execute.go), by the state they
// show. A code this table does not know is still a failure, shown as "failed" with the server's own message.
const FAILURE: Readonly<Record<string, Outcome>> = {
  declined: 'declined',
  invalid_after_repairs: 'invalid',
  crm_unavailable: 'crm_down',
  llm_unavailable: 'llm_down',
  llm_auth: 'llm_auth',
  llm_invalid_request: 'llm_rejected',
  token_budget: 'limits',
  timeout: 'limits',
  turn_budget: 'limits',
  output_limit: 'limits',
  no_proposal: 'unclear',
  unexpected_stop: 'unclear',
  invalid_json: 'unclear',
  internal: 'unclear',
  persist_failed: 'not_saved',
  lease_lost: 'replaced',
  not_draft: 'replaced',
}

/** How the run stands: still running until its `done`, then by how it ended. */
export function outcomeOf(run: RunView): Outcome {
  switch (run.end) {
    case null:
      return 'running'
    case 'proposed':
      return 'proposed'
    case 'question':
      return 'asked'
    case 'canceled':
      return 'canceled'
    case 'failed':
      return (run.error && FAILURE[run.error.code]) || 'failed'
  }
}
