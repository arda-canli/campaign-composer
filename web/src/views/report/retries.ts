import type { Channel, RunChannelStats } from '@/api'
import { format } from '@/motion'
import { CAUSES, type RetryCause } from '../shared/causes'
import { CHANNEL_NAME } from './figures'
import { m } from './messages'

// The retries-by-cause card: one bar per channel, split by what went wrong with the attempts that another followed.
// A replay is a success (the service had already accepted the key and answered from what it stored), so it is told
// in a sentence of its own, never drawn as a retry.

export interface RetryBar {
  channel: Channel
  total: number
  /** The causes that happened, in the order the screens list them. */
  segments: Array<{ cause: RetryCause; n: number }>
  /** The bar in words, for a screen reader. */
  label: string
}

type Runs = Array<{ channel: Channel; run: RunChannelStats }>


export function retryBars(runs: Runs): RetryBar[] {
  return runs.map(({ channel, run }) => {
    const segments = CAUSES.map(({ key }) => ({ cause: key, n: run.retries_by_cause[key] })).filter((s) => s.n > 0)
    const words = segments.length > 0 ? segments.map((s) => `${format(s.n)} ${m().after[s.cause]}`).join(', ') : m().none
    return { channel, total: run.retries, segments, label: m().retriesLabel(CHANNEL_NAME[channel], words) }
  })
}

/** The causes of every channel added up, for the legend; one that did not happen is left out. */
export function retryLegend(runs: Runs): Array<{ cause: RetryCause; label: string; n: number }> {
  return CAUSES.map(({ key, label }) => ({ cause: key, label, n: runs.reduce((sum, { run }) => sum + run.retries_by_cause[key], 0) })).filter((c) => c.n > 0)
}

/** The plain words under the bars, for the things that happened. */
export function retryNotes(runs: Runs): string[] {
  const sum = (pick: (r: RunChannelStats) => number): number => runs.reduce((n, { run }) => n + pick(run), 0)
  const retries = sum((r) => r.retries)
  const replays = sum((r) => r.retries_by_cause.replays)
  if (retries === 0 && replays === 0) return [m().noRetries]
  return [
    ...(sum((r) => r.retries_by_cause.rate_limited) > 0 ? [m().note429] : []),
    ...(retries > 0 ? [m().noteBackoff] : []),
    ...(replays > 0 ? [m().noteReplays(replays)] : []),
  ]
}
