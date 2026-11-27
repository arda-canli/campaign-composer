import type { Channel, Counts, ProviderStats, RunChannelStats, RunStats, StateCounts } from '@/api'
import type { TallyItem } from '@/components/ds/DpTally.vue'
import { format } from '@/motion'
import { deliveredPercent, sentOf, totalOf } from '@/views/campaigns/rows'

/** A tally of the live screen. `unknown` is a figure the server has not given yet, which is not a zero. */
export interface LiveTally extends TallyItem {
  /** The whole it is a part of, for "sent of total". */
  of?: number
  unknown?: boolean
  /** The channels whose provider could not be asked, for the duplicates. */
  missing?: Channel[]
}

const CHANNELS: readonly Channel[] = ['sms', 'email']
const NAME: Record<Channel, string> = { sms: 'SMS', email: 'email' }

/** Both channels summed per state. */
function sumStates(counts: Counts | null): StateCounts {
  const out: StateCounts = { queued: 0, sending: 0, accepted: 0, delivered: 0, undelivered: 0, failed: 0, skipped: 0 }
  if (!counts) return out
  for (const channel of CHANNELS) for (const state of Object.keys(out) as Array<keyof StateCounts>) out[state] += counts[channel][state]
  return out
}

function sentTally(t: StateCounts): LiveTally {
  const parts: string[] = []
  if (t.failed > 0) parts.push(`${format(t.failed)} failed`)
  if (t.skipped > 0) parts.push(`${format(t.skipped)} skipped (consent withdrawn)`)
  const sent = sentOf(t)
  const sub = parts.length > 0 ? parts.join(' · ') : sent > 0 ? 'none failed or skipped' : 'nothing sent yet'
  return { key: 'sent', label: 'Sent to providers', value: sent, of: totalOf(t), sub }
}

function deliveredTally(t: StateCounts): LiveTally {
  const share = deliveredPercent(t)
  const sub = share === null ? 'no delivery reports yet' : `${share} of sent${t.accepted > 0 ? ` · ${format(t.accepted)} reports pending` : ''}`
  return { key: 'delivered', label: 'Delivered', value: t.delivered, tone: 'leaf', sub }
}

function retriesTally(stats: RunStats | null, finished: boolean): LiveTally {
  if (!stats) return { key: 'retries', label: 'Retries', value: 0, unknown: true, sub: 'reading…' }
  const runs = CHANNELS.map((c) => stats.channels[c]).filter((r): r is RunChannelStats => r !== null)
  const sum = (pick: (r: RunChannelStats) => number) => runs.reduce((n, r) => n + pick(r), 0)
  const causes: Array<[number, string]> = [
    [sum((r) => r.retries_by_cause.rate_limited), '429'],
    [sum((r) => r.retries_by_cause.unavailable), '5xx'],
    [sum((r) => r.retries_by_cause.timeout), 'timeout'],
    [sum((r) => r.retries_by_cause.network), 'no connection'],
  ]
  const parts = causes.filter(([n]) => n > 0).map(([n, label]) => `${format(n)} × ${label}`)
  const replays = sum((r) => r.retries_by_cause.replays)
  if (replays > 0) parts.push(`${format(replays)} replayed`)
  return { key: 'retries', label: 'Retries', value: sum((r) => r.retries), sub: parts.length > 0 ? parts.join(' · ') : finished ? 'none needed' : 'none so far' }
}

function duplicatesTally(provider: ProviderStats | null): LiveTally {
  const base = { key: 'duplicates', label: 'Duplicates', tone: 'leaf' as const }
  if (!provider) return { ...base, value: 0, unknown: true, sub: 'not read yet' }
  const missing = CHANNELS.filter((c) => provider[c] === null)
  const said = missing.length === 0 ? '' : `${missing.map((c) => NAME[c]).join(' and ')} not reported`
  if (missing.length === CHANNELS.length) return { ...base, value: 0, unknown: true, missing, sub: said }
  const value = CHANNELS.reduce((n, c) => n + (provider[c]?.duplicate_recipients ?? 0), 0)
  return { ...base, value, missing, sub: said === '' ? 'measured at the provider' : `measured at the provider · ${said}` }
}

/**
 * The four numbers at the top of the live screen (S2 and the sending's progress). Each is read off
 * what the server sent; a share is a labelled ratio of two of its numbers.
 */
export function tallyItems(input: { counts: Counts | null; stats: RunStats | null; provider: ProviderStats | null; finished: boolean }): LiveTally[] {
  const t = sumStates(input.counts)
  return [sentTally(t), deliveredTally(t), retriesTally(input.stats, input.finished), duplicatesTally(input.provider)]
}
