import type { Channel, ProviderStats, RunChannelStats, RunStats } from '@/api'
import { format } from '@/motion'
import { channelWord, m } from './messages'

// The words around the throughput chart (S1): what the busiest second was, whether the limit held, and what
// the chart shows. Every number is the server's: the peaks of its own statistics, the busiest second the
// provider itself counted, and the limit of /v1/app.

const NAME = (c: Channel): string => channelWord(c, false)
const OPENING = (c: Channel): string => channelWord(c, true)
const CHANNELS: readonly Channel[] = ['sms', 'email']

export type Caps = Partial<Record<Channel, number>>

/** The busiest second of a channel as our own records have it, and as the provider counted it (null: it could not say). */
export interface Busiest {
  channel: Channel
  ours: number
  provider: number | null
}

export function busiestOf(channels: readonly Channel[], stats: RunStats | null, provider: ProviderStats | null): Busiest[] {
  const out: Busiest[] = []
  for (const channel of channels) {
    const run = stats?.channels[channel]
    if (!run) continue
    out.push({ channel, ours: run.rate.peak_per_second, provider: provider ? (provider[channel]?.max_in_any_second ?? null) : null })
  }
  return out
}

/**
 * Whether the limit held (S1). A channel's highest number, ours or the provider's, is set against its limit;
 * the verdict names the tightest channel when it held and every channel that broke it when it did not.
 */
export function verdictOf(busiest: readonly Busiest[], caps: Caps): { ok: boolean; text: string } | null {
  const rated = busiest
    .map((b) => ({ channel: b.channel, peak: Math.max(b.ours, b.provider ?? 0), cap: caps[b.channel] }))
    .filter((r): r is { channel: Channel; peak: number; cap: number } => r.cap !== undefined)
  if (rated.length === 0) return null
  const over = rated.filter((r) => r.peak > r.cap)
  if (over.length > 0) {
    return { ok: false, text: m().over(over.map((r) => m().overItem(OPENING(r.channel), format(r.peak), format(r.cap)))) }
  }
  const tightest = rated.reduce((a, b) => (b.peak / b.cap > a.peak / a.cap ? b : a))
  return { ok: true, text: m().held(format(tightest.peak), format(tightest.cap)) }
}

/** The chart in words, for a screen reader: each channel's peak and the limit. */
export function plotLabel(busiest: readonly Busiest[], caps: Caps): string {
  if (busiest.length === 0) return m().plotNothing
  const peaks = busiest.map((b, i) => (i === 0 ? m().peakFirst(OPENING(b.channel), format(b.ours)) : m().peakNext(NAME(b.channel), format(b.ours))))
  const limits = busiest.map((b) => caps[b.channel]).filter((c): c is number => c !== undefined)
  const same = limits.every((l) => l === limits[0])
  let against = ''
  if (limits.length > 0) against = same ? m().againstOne(format(limits[0] ?? 0)) : m().againstMany(busiest.map((b) => m().againstItem(NAME(b.channel), format(caps[b.channel] ?? 0))))
  return m().plotLabel(m().list(peaks), against)
}

/** The note under the chart when its bars are wider than a second; null when every bar is a second. */
export function bucketNote(runs: ReadonlyArray<{ channel: Channel; run: RunChannelStats }>): string | null {
  const widths = runs.map(({ channel, run }) => ({ channel, seconds: run.rate.bucket_seconds }))
  if (widths.every((w) => w.seconds <= 1)) return null
  const first = widths[0]?.seconds ?? 1
  if (widths.every((w) => w.seconds === first)) return m().barsOne(format(first))
  return m().barsMany(widths.map((w) => m().barsItem(format(w.seconds), NAME(w.channel))))
}

export { CHANNELS }
