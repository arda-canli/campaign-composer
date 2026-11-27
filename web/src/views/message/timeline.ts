import type { AttemptRecord, MessageDetail } from '@/api'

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

/** 86 ms, 2.0 s: a wait the way a person reads it. */
function span(ms: number): string {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${Math.round(ms)} ms`
}

function attemptRows(log: readonly AttemptRecord[]): TimelineRow[] {
  const rows: TimelineRow[] = []
  log.forEach((a, i) => {
    rows.push({ kind: 'attempt', at: a.started_at, text: `sending · attempt ${a.attempt}`, tone: '', attempt: a.attempt, sameKey: a.attempt > 1 })
    rows.push(event(plus(a.started_at, a.duration_ms), a.label, SUCCESS.has(a.outcome) ? 'ok' : 'err'))
    rows.push(sub([a.http_status !== null ? `HTTP ${a.http_status}` : '', a.error_code ?? '', span(a.duration_ms)].filter(Boolean).join(' · ')))
    if (a.outcome === 'replayed') rows.push(sub('the service answered from what it stored: nothing was sent again'))
    const next = log[i + 1]
    if (next && !SUCCESS.has(a.outcome)) {
      const gap = Date.parse(next.started_at) - (Date.parse(a.started_at) + a.duration_ms)
      if (gap > 0) rows.push(sub(`the next attempt started ${span(gap)} later`))
    }
  })
  return rows
}

function reportRows(d: MessageDetail): TimelineRow[] {
  return d.events.flatMap((e): TimelineRow[] => {
    const tone: RowTone = e.outcome !== 'applied' ? '' : e.status === 'delivered' ? 'ok' : e.status === 'undelivered' ? 'err' : ''
    // Every stored report was verified: it is how it got stored.
    const verdict = e.outcome === 'applied' ? 'applied once' : e.outcome === 'stale' ? 'arrived after the message had finished, so it changed nothing' : e.outcome
    return [event(e.occurred_at, `${e.status} · event ${e.event_id}`, tone), sub(`signature verified · ${verdict}`)]
  })
}

/** The receipt of a message: its rows, in time order, and what the provider was asked and did. */
export function receiptOf(d: MessageDetail): Receipt {
  const log = d.attempt_log
  const unrecorded = d.attempts > 0 && log.length === 0
  const rows: TimelineRow[] = [event(d.queued_at, 'queued')]

  if (d.state === 'skipped' && d.error_code === 'consent_revoked') {
    rows.push(event(d.finished_at, 'skipped before any send: consent withdrawn', 'err'), sub('no provider call · not retried'))
  } else {
    rows.push(...attemptRows(log))
    if (d.accepted_at) rows.push(event(d.accepted_at, `accepted${d.provider_message_id ? ` · provider id ${d.provider_message_id}` : ''}`))
    rows.push(...reportRows(d))
    // A delivery report already says how a message ended; anything else (a failure, a give-up) closes it here.
    const explained = d.events.some((e) => e.outcome === 'applied' && e.status === d.state)
    if (d.finished_at && !explained) {
      rows.push(event(d.finished_at, `${d.state}${d.error_code ? ` · ${d.error_code}` : ''}`, d.state === 'delivered' ? 'ok' : 'err'))
      if (d.error_detail) rows.push(sub(d.error_detail))
    }
  }

  const totals: Receipt['totals'] = unrecorded ? [] : [{ label: 'provider sends', value: String(log.filter((a) => a.outcome === 'accepted').length) }]
  totals.push({ label: 'attempts', value: String(d.attempts) })
  if (log.length > 0) totals.push({ label: 'replays', value: String(log.filter((a) => a.outcome === 'replayed').length) })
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
  const channel = d.channel === 'sms' ? 'SMS' : 'email'
  if (d.state === 'skipped' || d.error_code === 'consent_revoked') {
    return { outcome: 'withdrawn', text: `Withdrawn. The CRM said this person no longer consents to ${channel}, so nothing was sent and the message was not retried.` }
  }
  if (d.error_code === 'consent_unavailable') {
    return { outcome: 'unavailable', text: 'Could not be checked. The CRM did not answer in time, so the worker failed closed: nothing was sent.' }
  }
  if (d.attempts > 0 || d.attempt_log.length > 0) {
    return { outcome: 'granted', text: 'Granted. The worker asks the CRM again right before each send, and this message was sent, so the answer was yes.' }
  }
  if (d.state === 'queued' || d.state === 'sending') {
    return { outcome: 'pending', text: 'Not asked yet. The worker asks the CRM right before the first send.' }
  }
  return { outcome: 'unreached', text: 'Not reached. The message ended before it got as far as a send.' }
}
