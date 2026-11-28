import type { AttemptRecord, MessageDetail } from '@/api'
import { locale, stateLabel } from '@/i18n'
import { channelWord, m as shared, oneDecimal, reasonText } from '@/views/shared/messages'
import { m } from './messages'

// The receipt of one message, in time order, made only of what its record says (D-020, S2): when it was
// queued, each call to the messaging service with the outcome the server worded, the provider's answer, the
// delivery reports it received and how it ended. A time here that was not given is the sum of two that were.

export type RowTone = '' | 'ok' | 'err'

export interface TimelineRow {
  /** `attempt` opens a call; `event` is something that happened; `sub` is a small line under the row above it. */
  kind: 'event' | 'attempt' | 'sub'
  at: string | null
  text: string
  tone: RowTone
  /** An attempt's number. */
  attempt?: number
  /** The attempt reused the key of the first: the screen says so. */
  sameKey?: boolean
}

export interface Receipt {
  rows: TimelineRow[]
  totals: Array<{ label: string; value: string }>
  /** The message was sent before attempts were recorded: only the counter is known. */
  unrecorded: boolean
}

const SUCCESS: ReadonlySet<AttemptRecord['outcome']> = new Set(['accepted', 'replayed'])

const plus = (at: string, ms: number): string => new Date(Date.parse(at) + ms).toISOString()
const event = (at: string | null, text: string, tone: RowTone = ''): TimelineRow => ({ kind: 'event', at, text, tone })
const sub = (text: string): TimelineRow => ({ kind: 'sub', at: null, text, tone: '' })

/**
 * A row with the small lines that explain it. The receipt is the units in time order, so a sub line stays
 * under the row it belongs to whatever the rows around it do.
 */
type Unit = TimelineRow[]

/** 86 ms, 2.0 s: a wait the way a person reads it. */
function span(ms: number): string {
  return ms >= 1000 ? `${oneDecimal(ms / 1000)} ${shared().seconds}` : `${Math.round(ms)} ms`
}

/** How one call ended, in words. English shows the server's own sentence; Turkish words it from the outcome and the code. */
export function attemptLabel(a: AttemptRecord): string {
  if (locale() !== 'tr') return a.label
  const t = m().attemptLabel
  const withStatus = (base: string): string => (a.http_status === null || a.http_status === 0 ? base : t.withStatus(base, a.http_status))
  switch (a.outcome) {
    case 'accepted':
      return t.accepted
    case 'replayed':
      return t.replayed
    case 'rate_limited':
      return t.rateLimited
    case 'unavailable':
      return withStatus(a.error_code === 'bad_response' ? t.unreadable : t.unavailable)
    case 'timeout':
      return t.timeout
    case 'network':
      if (a.error_code === 'not_sent') return t.notSent
      if (a.error_code === 'canceled') return t.canceled
      if (a.error_code === 'unexpected') return t.unexpected
      return t.noConnection
    case 'rejected':
      return a.error_code ? t.rejected(reasonText(a.error_code, a.error_code)) : withStatus(t.rejectedPlain)
    default:
      return a.label
  }
}

/** One call as two units: the row that opens it, and the row that says how it ended with the lines under it. */
interface CallUnits {
  attempt: AttemptRecord
  opens: Unit
  ended: Unit
}

function callUnits(log: readonly AttemptRecord[]): CallUnits[] {
  return log.map((a, i) => {
    const ended: Unit = [event(plus(a.started_at, a.duration_ms), attemptLabel(a), SUCCESS.has(a.outcome) ? 'ok' : 'err')]
    ended.push(sub([a.http_status !== null ? `HTTP ${a.http_status}` : '', a.error_code ?? '', span(a.duration_ms)].filter(Boolean).join(' · ')))
    if (a.outcome === 'replayed') ended.push(sub(m().replayedSub))
    const next = log[i + 1]
    if (next && !SUCCESS.has(a.outcome)) {
      const gap = Date.parse(next.started_at) - (Date.parse(a.started_at) + a.duration_ms)
      if (gap > 0) ended.push(sub(m().nextStarted(span(gap))))
    }
    return { attempt: a, opens: [{ kind: 'attempt', at: a.started_at, text: m().attempt(a.attempt), tone: '', attempt: a.attempt, sameKey: a.attempt > 1 }], ended }
  })
}

/** The call the provider's own acceptance fell inside, if any: from when it started to when its answer came back. */
function callOf(calls: readonly CallUnits[], acceptedAt: string): CallUnits | undefined {
  const at = Date.parse(acceptedAt)
  return calls.find(({ attempt: a }) => at >= Date.parse(a.started_at) && at <= Date.parse(a.started_at) + a.duration_ms)
}

/**
 * The acceptance row. It can fall inside a call whose answer did not say 202: the service stored the message and the
 * answer was lost (a 503 after storing, a timeout), and the retry was then answered from what it had stored. The row
 * says so, so it does not read as the retry's doing.
 */
function acceptedUnit(d: MessageDetail, lost: boolean): Unit {
  return [event(d.accepted_at, `${lost ? m().acceptedLost : m().accepted}${d.provider_message_id ? m().providerId(d.provider_message_id) : ''}`)]
}

function reportUnits(d: MessageDetail): Unit[] {
  return d.events.map((e): Unit => {
    const tone: RowTone = e.outcome !== 'applied' ? '' : e.status === 'delivered' ? 'ok' : e.status === 'undelivered' ? 'err' : ''
    const verdict = e.outcome === 'applied' ? m().appliedOnce : e.outcome === 'stale' ? m().arrivedLate : e.outcome
    // A callback is stored only once its signature checks out. The reconciler's reports (ids
    // "reconcile:…") came from asking the service when no callback arrived, so they carry no signature.
    const how = e.event_id.startsWith('reconcile:') ? m().foundByReconciler : m().signatureVerified
    return [event(e.occurred_at, m().event(stateLabel('message', e.status), e.event_id), tone), sub(`${how} · ${verdict}`)]
  })
}

/** Units in time order; one with no time (a row whose moment was never recorded) goes last, and ties keep the order they were made in. */
function inTimeOrder(units: Unit[]): TimelineRow[] {
  const when = (u: Unit): number => {
    const at = u[0]?.at
    return at ? Date.parse(at) : Infinity
  }
  return units
    .map((unit, i) => ({ unit, i, t: when(unit) }))
    .sort((a, b) => (a.t === b.t ? a.i - b.i : a.t < b.t ? -1 : 1))
    .flatMap((x) => x.unit)
}

/** The receipt of a message: its rows, in time order, and what the provider was asked and did. */
export function receiptOf(d: MessageDetail): Receipt {
  const log = d.attempt_log
  const unrecorded = d.attempts > 0 && log.length === 0
  const units: Unit[] = [[event(d.queued_at, m().queued)]]

  if (d.state === 'skipped' && d.error_code === 'consent_revoked') {
    units.push([event(d.finished_at, m().skippedBefore, 'err'), sub(m().noProviderCall)])
  } else {
    const calls = callUnits(log)
    const during = d.accepted_at ? callOf(calls, d.accepted_at) : undefined
    const lost = during !== undefined && !SUCCESS.has(during.attempt.outcome)
    for (const call of calls) {
      units.push(call.opens)
      // A service stores a message before it answers, so a lost answer's acceptance comes before the answer, even on the same millisecond.
      if (lost && call === during) units.push(acceptedUnit(d, true))
      units.push(call.ended)
    }
    if (d.accepted_at && !lost) units.push(acceptedUnit(d, false))
    units.push(...reportUnits(d))
    // A delivery report already says how a message ended; anything else (a failure, a give-up) closes it here.
    const explained = d.events.some((e) => e.outcome === 'applied' && e.status === d.state)
    if (d.finished_at && !explained) {
      const closing: Unit = [event(d.finished_at, `${stateLabel('message', d.state)}${d.error_code ? ` · ${d.error_code}` : ''}`, d.state === 'delivered' ? 'ok' : 'err')]
      if (d.error_detail) closing.push(sub(d.error_detail))
      units.push(closing)
    }
  }
  const rows = inTimeOrder(units)

  const totals: Receipt['totals'] = unrecorded ? [] : [{ label: m().totals.sends, value: String(log.filter((a) => a.outcome === 'accepted').length) }]
  totals.push({ label: m().totals.attempts, value: String(d.attempts) })
  if (log.length > 0) totals.push({ label: m().totals.replays, value: String(log.filter((a) => a.outcome === 'replayed').length) })
  return { rows, totals, unrecorded }
}

export interface Consent {
  outcome: 'granted' | 'withdrawn' | 'unavailable' | 'pending' | 'unreached'
  text: string
}

/**
 * What consent said for this message. The worker asks the CRM again right before each send, so a message
 * that was sent had consent; the record names the other two ways it can go (a withdrawal, an unanswered
 * check) by the code it kept. The record holds no time for the check, so none is given.
 */
export function consentOf(d: MessageDetail): Consent {
  const channel = channelWord(d.channel, false)
  if (d.state === 'skipped' || d.error_code === 'consent_revoked') {
    return { outcome: 'withdrawn', text: m().consent.withdrawn(channel) }
  }
  if (d.error_code === 'consent_unavailable') {
    return { outcome: 'unavailable', text: m().consent.unavailable }
  }
  if (d.attempts > 0 || d.attempt_log.length > 0) {
    return { outcome: 'granted', text: m().consent.granted }
  }
  if (d.state === 'queued' || d.state === 'sending') {
    return { outcome: 'pending', text: m().consent.pending }
  }
  return { outcome: 'unreached', text: m().consent.unreached }
}
