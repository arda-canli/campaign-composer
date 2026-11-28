import type { Channel, LatencyStat, RunChannelStats, StateCounts } from '@/api'
import { common } from '@/i18n'
import { format } from '@/motion'
import { decimalText, oneDecimal } from '../shared/messages'
import { m } from './messages'
import { sentOf, totalOf } from '../shared/counts'

// The arithmetic of the report. Every figure is a number the server sent, or a sum or ratio of two of them that
// the screen names ("sent over the time to drain"): nothing here is measured by the browser.

// Getters, so the names follow a language switch; a constant object would keep the language it was built in.
export const CHANNEL_NAME: Record<Channel, string> = {
  get sms() {
    return common().channel.sms
  },
  get email() {
    return common().channel.email
  },
}

/**
 * One channel's funnel: what was queued, what was skipped or failed on the way, what a provider accepted (sent), and
 * how that ended. Queued = skipped + waiting + failed + sent, and sent = accepted + delivered + undelivered (the one
 * definition of "sent" every screen shares: views/shared/counts.ts).
 */
export interface ChannelFigures {
  /** Queued at approval. */
  total: number
  skipped: number
  /** Still in the queue or in a worker's hands (queued, sending): not yet sent, not yet failed. */
  waiting: number
  /** Failed at send: refused for good, or given up on. Never sent. */
  failed: number
  /** Sent: a provider accepted it (accepted, delivered or undelivered). */
  sent: number
  /** Sent, and no delivery report yet. */
  awaiting: number
  delivered: number
  undelivered: number
  /** In a final state: delivered, undelivered, failed or skipped. */
  final: number
  /** The states add up to the total. When they do not, nothing may be called "every message has a final state". */
  consistent: boolean
}

/** The states of a channel with a zero for each the server left out. */
export function statesOf(run: RunChannelStats): StateCounts {
  const s = run.states
  return {
    queued: s.queued ?? 0,
    sending: s.sending ?? 0,
    accepted: s.accepted ?? 0,
    delivered: s.delivered ?? 0,
    undelivered: s.undelivered ?? 0,
    failed: s.failed ?? 0,
    skipped: s.skipped ?? 0,
  }
}

export function figuresOf(run: RunChannelStats): ChannelFigures {
  const s = statesOf(run)
  return {
    total: run.total,
    skipped: s.skipped,
    waiting: s.queued + s.sending,
    failed: s.failed,
    sent: sentOf(s),
    awaiting: s.accepted,
    delivered: s.delivered,
    undelivered: s.undelivered,
    final: s.delivered + s.undelivered + s.failed + s.skipped,
    consistent: totalOf(s) === run.total,
  }
}

/** From the first message the provider took to the last, in milliseconds; null until there are two such moments. */
export function drainMs(run: RunChannelStats): number | null {
  const { first_accepted: first, last_accepted: last } = run.timing
  return first && last ? Date.parse(last) - Date.parse(first) : null
}

/** The whole campaign: from the first acceptance of any channel to the last of any. */
export function totalDrainMs(runs: readonly RunChannelStats[]): number | null {
  const firsts = runs.flatMap((r) => (r.timing.first_accepted ? [Date.parse(r.timing.first_accepted)] : []))
  const lasts = runs.flatMap((r) => (r.timing.last_accepted ? [Date.parse(r.timing.last_accepted)] : []))
  return firsts.length > 0 && lasts.length > 0 ? Math.max(...lasts) - Math.min(...firsts) : null
}

/** 12.0 s, 1.5 min, 1.5 h: a duration to a tenth of the unit a person would count it in. */
export function durationText(ms: number): string {
  const s = ms / 1000
  if (s < 60) return `${oneDecimal(s)} ${m().figures.sec}`
  if (s < 3600) return `${oneDecimal(s / 60)} ${m().figures.min}`
  return `${oneDecimal(s / 3600)} ${m().figures.hour}`
}

/** Messages a second over the time they took; unknown without a time to divide by. */
export function averagePerSecond(sent: number, ms: number | null): number | null {
  return ms !== null && ms > 0 ? sent / (ms / 1000) : null
}

/** 100/s, 91.6/s: whole when it is whole, otherwise to a tenth. */
export function rateText(n: number): string {
  const tenth = Math.round(n * 10) / 10
  const [whole = '0', fraction] = tenth.toFixed(1).split('.')
  return `${format(Number(whole))}${fraction && fraction !== '0' ? `${decimalText(0.5).charAt(1)}${fraction}` : ''}/s`
}

const latency = (ms: number): string => (ms >= 1000 ? `${oneDecimal(ms / 1000)} ${m().figures.sec}` : `${format(ms)} ms`)

/** The three figures of one interval; "none yet" while no message has it (a zero would read as "instant"). */
export function latencyText(stat: LatencyStat): string {
  if (stat.p50 === null || stat.p95 === null || stat.max === null) return m().figures.none
  return `p50 ${latency(stat.p50)} · p95 ${latency(stat.p95)} · max ${latency(stat.max)}`
}
