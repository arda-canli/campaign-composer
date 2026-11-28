import type { Channel, ProviderChannelStats, RunChannelStats } from '@/api'
import { stateLabel } from '@/i18n'
import { format } from '@/motion'
import { clockTime } from '@/utils/time'
import { CAUSES } from '../shared/causes'
import { deliveredPercent } from '../shared/counts'
import { reasonText, m as shared } from '../shared/messages'
import { m } from './messages'
import { averagePerSecond, CHANNEL_NAME, drainMs, durationText, figuresOf, latencyText, rateText, statesOf } from './figures'

// The print run of one channel: the approved mock's receipt, as rows the screen prints. Every row is a number the
// server sent or a sum or ratio of two, named in the row beside it; a row the server has not given says so.

export type ReceiptRow =
  | { kind: 'head'; text: string }
  /** `drop` is a loss (indented, muted), `total` an end of a column of figures, `big` the line to read; `zero` is a zero to circle once printed. */
  | { kind: 'kv'; label: string; value: string; style?: 'drop' | 'total' | 'big'; ok?: boolean; zero?: boolean }
  | { kind: 'sec'; label: string; tag: string }
  | { kind: 'note'; text: string }

export interface ReceiptInput {
  channel: Channel
  /** The print run's number on this page: 1 for the first channel. */
  index: number
  run: RunChannelStats
  /** What the provider counted; null when it could not be asked. */
  provider: ProviderChannelStats | null
  /** The channel's cap of /v1/app, when the app has said. */
  cap: number | undefined
  approvedBy: string | null
  approvedAt: string | null
  /** The service that took the messages, with its mode: "sms-service · mock". */
  service: string
  finished: boolean
}

const MINUS = '−'
const loss = (n: number): string => `${MINUS} ${format(n)}`
const kv = (label: string, value: string, extra: Partial<Extract<ReceiptRow, { kind: 'kv' }>> = {}): ReceiptRow => ({ kind: 'kv', label, value, ...extra })
const sec = (label: string, tag: string | number): ReceiptRow => ({ kind: 'sec', label, tag: String(tag) })
const note = (text: string): ReceiptRow => ({ kind: 'note', text })

/** The codes the failed messages ended with, "invalid_recipient / too_many_tries"; "none" when nothing failed. */
const codesOf = (run: RunChannelStats): string => {
  const codes = run.reasons.filter((r) => r.state === 'failed').map((r) => r.code || m().receipt.noCode)
  return codes.length > 0 ? codes.join(' / ') : m().receipt.none
}

function funnelRows(i: ReceiptInput): ReceiptRow[] {
  const f = figuresOf(i.run)
  const rate = deliveredPercent(statesOf(i.run))
  const everyFinal = f.consistent && f.final === f.total
  const so = i.finished ? '' : m().soFar
  const t = m().receipt
  return [
    sec(t.funnel, 'F5'),
    kv(t.queued, format(f.total)),
    kv(t.skipped, loss(f.skipped), { style: 'drop' }),
    ...(f.waiting > 0 ? [kv(t.waiting, loss(f.waiting), { style: 'drop' })] : []),
    kv(t.failedAt(codesOf(i.run)), loss(f.failed), { style: 'drop' }),
    kv(t.sent, format(f.sent)),
    kv(t.undelivered, loss(f.undelivered), { style: 'drop' }),
    ...(f.awaiting > 0 ? [kv(t.awaiting, loss(f.awaiting), { style: 'drop' })] : []),
    kv(t.delivered, format(f.delivered), { style: 'total', ok: true }),
    kv(t.rate, rate === null ? '—' : shared().percentSpaced(rate), { style: 'big' }),
    note(t.summary(format(f.delivered), format(f.sent), so, everyFinal ? t.allFinal(format(f.total)) : t.someFinal(format(f.final), format(f.total)))),
  ]
}

function failureRows(run: RunChannelStats): ReceiptRow[] {
  const count = run.reasons.reduce((n, r) => n + r.count, 0)
  return [
    sec(m().receipt.failures, count),
    ...(run.reasons.length > 0 ? run.reasons.map((r) => kv(`${stateLabel('message', r.state)} · ${reasonText(r.code, r.label)}`, format(r.count))) : [note(m().receipt.none)]),
  ]
}

function retryRows(i: ReceiptInput): ReceiptRow[] {
  const by = i.run.retries_by_cause
  const duplicates = i.provider?.duplicate_recipients
  const t = m().receipt
  return [
    sec(t.retries, i.run.retries),
    ...CAUSES.map(({ key, label }) => kv(key === 'rate_limited' ? t.paused429 : label, format(by[key]))),
    kv(t.replayed, format(by.replays)),
    kv(t.duplicates, duplicates === undefined ? t.notReported : format(duplicates), { style: 'total', zero: duplicates === 0 }),
  ]
}

function pacingRows(i: ReceiptInput): ReceiptRow[] {
  const f = figuresOf(i.run)
  const ms = drainMs(i.run)
  const average = averagePerSecond(f.sent, ms)
  const t = m().receipt
  const pauses = i.run.retries_by_cause.rate_limited > 0 ? t.pauses : ''
  const peak = i.provider?.max_in_any_second
  return [
    sec(t.pacing, 'S1'),
    kv(t.drain, ms === null ? '—' : durationText(ms)),
    kv(t.averageRate, average === null ? '—' : rateText(average)),
    note(ms === null ? t.noDrain : t.drainNote(format(f.sent), durationText(ms), pauses)),
    kv(t.peakProvider(i.cap === undefined ? null : format(i.cap)), peak === undefined ? t.notReported : rateText(peak)),
    kv(t.peakOurs, rateText(i.run.rate.peak_per_second)),
  ]
}

function latencyRows(run: RunChannelStats): ReceiptRow[] {
  const slash = (text: string): string => (text === m().figures.none ? text : text.replace(/p50 |p95 |max /g, '').replace(/ · /g, ' / '))
  const t = m().receipt
  return [
    sec(t.latency, 'T1'),
    note('p50 / p95 / max'),
    kv(t.queueAccept, slash(latencyText(run.latency_ms.queue_to_accept))),
    kv(t.acceptDelivered, slash(latencyText(run.latency_ms.accept_to_delivered))),
  ]
}

export function receiptOf(i: ReceiptInput): ReceiptRow[] {
  const approved = [i.approvedBy ?? '—', ...(i.approvedAt ? [clockTime(i.approvedAt)] : [])].join(' · ')
  return [
    { kind: 'head', text: m().receipt.head(CHANNEL_NAME[i.channel], String(i.index).padStart(2, '0'), !i.finished) },
    kv(m().receipt.approved, approved),
    kv(m().receipt.provider, i.service),
    ...funnelRows(i),
    ...failureRows(i.run),
    ...retryRows(i),
    ...pacingRows(i),
    ...latencyRows(i.run),
  ]
}
