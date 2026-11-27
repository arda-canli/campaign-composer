import type { Channel, ProviderChannelStats, RunChannelStats } from '@/api'
import { format } from '@/motion'
import { clockTime } from '@/utils/time'
import { CAUSES } from '../shared/causes'
import { deliveredPercent } from '../shared/counts'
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
  const codes = run.reasons.filter((r) => r.state === 'failed').map((r) => r.code || 'no code recorded')
  return codes.length > 0 ? codes.join(' / ') : 'none'
}

function funnelRows(i: ReceiptInput): ReceiptRow[] {
  const f = figuresOf(i.run)
  const rate = deliveredPercent(statesOf(i.run))
  const everyFinal = f.consistent && f.final === f.total
  const so = i.finished ? '' : ' so far'
  return [
    sec('Funnel', 'F5'),
    kv('queued at approval', format(f.total)),
    kv('skipped · consent', loss(f.skipped), { style: 'drop' }),
    ...(f.waiting > 0 ? [kv('still waiting', loss(f.waiting), { style: 'drop' })] : []),
    kv(`failed at send · ${codesOf(i.run)}`, loss(f.failed), { style: 'drop' }),
    kv('sent · accepted by a provider', format(f.sent)),
    kv('undelivered', loss(f.undelivered), { style: 'drop' }),
    ...(f.awaiting > 0 ? [kv('awaiting a report', loss(f.awaiting), { style: 'drop' })] : []),
    kv('delivered', format(f.delivered), { style: 'total', ok: true }),
    kv('delivery rate', rate === null ? '—' : rate.replace('%', ' %'), { style: 'big' }),
    note(`${format(f.delivered)} of ${format(f.sent)} sent${so} · ${everyFinal ? `every one of ${format(f.total)} has a final state` : `${format(f.final)} of ${format(f.total)} have a final state`}`),
  ]
}

function failureRows(run: RunChannelStats): ReceiptRow[] {
  const count = run.reasons.reduce((n, r) => n + r.count, 0)
  return [sec('Failures by reason', count), ...(run.reasons.length > 0 ? run.reasons.map((r) => kv(`${r.state} · ${r.label}`, format(r.count))) : [note('none')])]
}

function retryRows(i: ReceiptInput): ReceiptRow[] {
  const by = i.run.retries_by_cause
  const duplicates = i.provider?.duplicate_recipients
  return [
    sec('Retries by cause', i.run.retries),
    ...CAUSES.map(({ key, label }) => kv(key === 'rate_limited' ? '429 · channel paused' : label, format(by[key]))),
    kv('replayed · answer lost', format(by.replays)),
    kv('duplicates', duplicates === undefined ? 'not reported' : format(duplicates), { style: 'total', zero: duplicates === 0 }),
  ]
}

function pacingRows(i: ReceiptInput): ReceiptRow[] {
  const f = figuresOf(i.run)
  const ms = drainMs(i.run)
  const average = averagePerSecond(f.sent, ms)
  const pauses = i.run.retries_by_cause.rate_limited > 0 ? ' · includes the pause after each 429' : ''
  const peak = i.provider?.max_in_any_second
  return [
    sec('Pacing', 'S1'),
    kv('time to drain', ms === null ? '—' : durationText(ms)),
    kv('average rate', average === null ? '—' : rateText(average)),
    note(ms === null ? 'no time to drain yet' : `${format(f.sent)} sent ÷ ${durationText(ms)}${pauses}`),
    kv(`peak at the provider${i.cap === undefined ? '' : ` · limit ${format(i.cap)}/s`}`, peak === undefined ? 'not reported' : rateText(peak)),
    kv('peak in our records', rateText(i.run.rate.peak_per_second)),
  ]
}

function latencyRows(run: RunChannelStats): ReceiptRow[] {
  const slash = (text: string): string => (text === 'none yet' ? text : text.replace(/p50 |p95 |max /g, '').replace(/ · /g, ' / '))
  return [
    sec('Latency', 'T1'),
    note('p50 / p95 / max'),
    kv('queued → accepted', slash(latencyText(run.latency_ms.queue_to_accept))),
    kv('accepted → delivered', slash(latencyText(run.latency_ms.accept_to_delivered))),
  ]
}

export function receiptOf(i: ReceiptInput): ReceiptRow[] {
  const approved = [i.approvedBy ?? '—', ...(i.approvedAt ? [clockTime(i.approvedAt)] : [])].join(' · ')
  return [
    { kind: 'head', text: `${CHANNEL_NAME[i.channel]} · print run ${String(i.index).padStart(2, '0')}${i.finished ? '' : ' · partial'}` },
    kv('approved', approved),
    kv('provider', i.service),
    ...funnelRows(i),
    ...failureRows(i.run),
    ...retryRows(i),
    ...pacingRows(i),
    ...latencyRows(i.run),
  ]
}
