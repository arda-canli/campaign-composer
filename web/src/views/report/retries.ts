import type { Channel, RunChannelStats } from '@/api'
import { format } from '@/motion'
import { CAUSES, type RetryCause } from '../shared/causes'
import { CHANNEL_NAME } from './figures'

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

const AFTER: Record<RetryCause, string> = {
  rate_limited: 'after a 429',
  unavailable: 'after a 5xx or unreadable answer',
  timeout: 'after a timeout',
  network: 'after no connection',
}

export function retryBars(runs: Runs): RetryBar[] {
  return runs.map(({ channel, run }) => {
    const segments = CAUSES.map(({ key }) => ({ cause: key, n: run.retries_by_cause[key] })).filter((s) => s.n > 0)
    const words = segments.length > 0 ? segments.map((s) => `${format(s.n)} ${AFTER[s.cause]}`).join(', ') : 'none'
    return { channel, total: run.retries, segments, label: `${CHANNEL_NAME[channel]} retries: ${words}` }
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
  if (retries === 0 && replays === 0) return ['No retries were needed.']
  return [
    ...(sum((r) => r.retries_by_cause.rate_limited) > 0 ? ['A 429 pauses the whole channel until the provider says it may go on, instead of letting every queued message bounce off it.'] : []),
    ...(retries > 0 ? ["Each retry waited a jittered backoff and carried its message's key."] : []),
    ...(replays > 0 ? [`${format(replays)} came back as ${replays === 1 ? 'a replay' : 'replays'}: the service had already accepted the key, so nothing was sent twice.`] : []),
  ]
}
