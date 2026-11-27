import type { Channel, ProviderStats, RunChannelStats, StateCounts } from '@/api'
import { format } from '@/motion'
import { CAUSES } from '../shared/causes'
import { deliveredPercent, sentOf } from '../shared/counts'
import { averagePerSecond, CHANNEL_NAME, drainMs, durationText, figuresOf, rateText, statesOf, totalDrainMs } from './figures'

// The five numbers at the head of the report (the approved mock's tiles). Each is a number the server sent, or a sum
// or ratio of two of them that the tile names outright.

export interface Tile {
  key: 'delivered' | 'drain' | 'rate' | 'retries' | 'duplicates'
  label: string
  /** A count, a figure already written ("12.0"), or null for one the server has not given (unknown, which is not zero). */
  value: number | string | null
  unit: string
  sub: string
  tag?: string
  /** A sentence under the number, where the number alone would not say what it means. */
  note?: string
}

export interface HeadlineInput {
  runs: Array<{ channel: Channel; run: RunChannelStats }>
  provider: ProviderStats | null
  finished: boolean
}

type Runs = HeadlineInput['runs']

const plural = (n: number, one: string, many = `${one}s`): string => `${format(n)} ${n === 1 ? one : many}`
const sum = (runs: Runs, pick: (run: RunChannelStats) => number): number => runs.reduce((n, { run }) => n + pick(run), 0)
/** The states of several channels added up, so the share over both is the shared function's. */
function sumStates(all: readonly StateCounts[]): StateCounts {
  const out: StateCounts = { queued: 0, sending: 0, accepted: 0, delivered: 0, undelivered: 0, failed: 0, skipped: 0 }
  for (const s of all) for (const k of Object.keys(out) as Array<keyof StateCounts>) out[k] += s[k]
  return out
}
const names = (channels: readonly Channel[]): string => channels.map((c) => CHANNEL_NAME[c]).join(' and ')

function deliveredTile(runs: Runs, so: string): Tile {
  const states = runs.map(({ channel, run }) => ({ channel, ...statesOf(run) }))
  const sent = states.reduce((n, s) => n + sentOf(s), 0)
  const delivered = states.reduce((n, s) => n + s.delivered, 0)
  // The share is the shared one (views/shared/counts.ts), over the channels summed and over each channel.
  const overall = deliveredPercent(sumStates(states))
  const perChannel = states.length > 1 ? states.map((s) => `${CHANNEL_NAME[s.channel]} ${deliveredPercent(s) ?? '—'}`) : []
  const sub = overall === null ? 'nothing was sent' : [overall, ...perChannel].join(' · ')
  return { key: 'delivered', label: 'Delivered', value: delivered, unit: `of ${format(sent)} sent${so}`, sub }
}

function drainTile(runs: Runs, finished: boolean): Tile {
  const base = { key: 'drain', label: 'Time to drain' } as const
  const total = totalDrainMs(runs.map((r) => r.run))
  if (total === null) return { ...base, value: null, unit: '', sub: 'no message has been accepted yet' }
  const [value = '', unit = ''] = durationText(total).split(' ')
  const each = runs.flatMap(({ channel, run }) => {
    const ms = drainMs(run)
    return ms === null ? [] : [`${CHANNEL_NAME[channel]} ${durationText(ms)}`]
  })
  return { ...base, value, unit, sub: [...(finished ? [] : ['so far']), ...each].join(' · ') }
}

function rateTile(runs: Runs, provider: ProviderStats | null): Tile {
  const peaks = runs.flatMap(({ channel }) => {
    const peak = provider?.[channel]?.max_in_any_second
    return peak === undefined ? [] : [peak]
  })
  const atProvider = peaks.length > 0
  const peak = atProvider ? Math.max(...peaks) : runs.length > 0 ? Math.max(...runs.map(({ run }) => run.rate.peak_per_second)) : null
  const averages = runs.flatMap(({ channel, run }) => {
    const average = averagePerSecond(figuresOf(run).sent, drainMs(run))
    return average === null ? [] : [`${CHANNEL_NAME[channel]} ${rateText(average)}`]
  })
  const sub = averages.length > 0 ? `average ${averages.join(' · ')} · sent ÷ time to drain` : 'no average yet: no time to drain'
  return { key: 'rate', label: 'Rate', tag: 'S1', value: peak, unit: atProvider ? '/s peak at the provider' : '/s peak in our records', sub }
}

function retriesTile(runs: Runs, finished: boolean): Tile {
  const parts = CAUSES.map(({ key, label }) => ({ n: sum(runs, (r) => r.retries_by_cause[key]), label }))
    .filter(({ n }) => n > 0)
    .map(({ n, label }) => `${format(n)} × ${label}`)
  const replays = sum(runs, (r) => r.retries_by_cause.replays)
  if (replays > 0) parts.push(`${format(replays)} replayed`)
  return { key: 'retries', label: 'Retries', value: sum(runs, (r) => r.retries), unit: '', sub: parts.length > 0 ? parts.join(' · ') : finished ? 'none needed' : 'none so far' }
}

function duplicatesTile(runs: Runs, provider: ProviderStats | null, so: string): Tile {
  const base = { key: 'duplicates', label: 'Duplicates', unit: '' } as const
  const silent = runs.map((r) => r.channel).filter((c) => provider?.[c] == null)
  if (silent.length > 0) {
    return { ...base, value: null, sub: `${names(silent)} not reported`, note: silent.length === runs.length ? 'The providers did not say, so nothing was measured.' : 'Part of the run was not measured, so no count is claimed.' }
  }
  const value = runs.reduce((n, { channel }) => n + (provider?.[channel]?.duplicate_recipients ?? 0), 0)
  const retries = sum(runs, (r) => r.retries)
  const replays = sum(runs, (r) => r.retries_by_cause.replays)
  const note =
    value === 0
      ? `Nobody got the same message twice${so}. ${plural(retries, 'retry', 'retries')} and ${plural(replays, 'replayed acknowledgement')}, all under the same keys.`
      : `${plural(value, 'recipient')} received the same message more than once, measured at the provider.`
  return { ...base, value, sub: 'measured at the provider', note }
}

/** The five tiles in the mock's order. `finished` is false while the campaign is still sending: the figures are partial and say so. */
export function headlineOf(input: HeadlineInput): Tile[] {
  const so = input.finished ? '' : ' so far'
  return [
    deliveredTile(input.runs, so),
    drainTile(input.runs, input.finished),
    rateTile(input.runs, input.provider),
    retriesTile(input.runs, input.finished),
    duplicatesTile(input.runs, input.provider, so),
  ]
}
