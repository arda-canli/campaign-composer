import type { Channel, ProviderStats, RunChannelStats, RunStats } from '@/api'
import { format } from '@/motion'

// The words around the throughput chart (S1): what the busiest second was, whether the limit held, and what
// the chart shows. Every number is the server's: the peaks of its own statistics, the busiest second the
// provider itself counted, and the limit of /v1/app.

const NAME: Record<Channel, string> = { sms: 'SMS', email: 'email' }
const OPENING: Record<Channel, string> = { sms: 'SMS', email: 'Email' }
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
    return { ok: false, text: `Over the limit: ${over.map((r) => `${OPENING[r.channel]} reached ${format(r.peak)}/s against ${format(r.cap)}/s`).join(', ')}.` }
  }
  const tightest = rated.reduce((a, b) => (b.peak / b.cap > a.peak / a.cap ? b : a))
  return { ok: true, text: `Never above the limit: the busiest second was ${format(tightest.peak)}/s against ${format(tightest.cap)}/s.` }
}

/** The chart in words, for a screen reader: each channel's peak and the limit. */
export function plotLabel(busiest: readonly Busiest[], caps: Caps): string {
  if (busiest.length === 0) return 'Messages accepted a second. Nothing has been accepted yet.'
  const peaks = busiest.map((b, i) => `${i === 0 ? OPENING[b.channel] : NAME[b.channel]} ${i === 0 ? 'peaked at' : 'at'} ${format(b.ours)}${i === 0 ? ' a second' : ''}`)
  const joined = peaks.length > 1 ? `${peaks.slice(0, -1).join(', ')} and ${peaks.at(-1)}` : (peaks[0] ?? '')
  const limits = busiest.map((b) => caps[b.channel]).filter((c): c is number => c !== undefined)
  const same = limits.every((l) => l === limits[0])
  let against = ''
  if (limits.length > 0) against = same ? `, against a limit of ${format(limits[0] ?? 0)} a second` : `, against limits of ${busiest.map((b) => `${NAME[b.channel]} ${format(caps[b.channel] ?? 0)}`).join(' and ')} a second`
  return `Messages accepted a second. ${joined}${against}.`
}

/** The note under the chart when its bars are wider than a second; null when every bar is a second. */
export function bucketNote(runs: ReadonlyArray<{ channel: Channel; run: RunChannelStats }>): string | null {
  const widths = runs.map(({ channel, run }) => ({ channel, seconds: run.rate.bucket_seconds }))
  if (widths.every((w) => w.seconds <= 1)) return null
  const first = widths[0]?.seconds ?? 1
  if (widths.every((w) => w.seconds === first)) return `Each bar covers ${format(first)} s of the run and shows the average messages accepted a second.`
  return `Each bar shows the average messages accepted a second over ${widths.map((w) => `${format(w.seconds)} s for ${NAME[w.channel]}`).join(' and ')}.`
}

export { CHANNELS }
