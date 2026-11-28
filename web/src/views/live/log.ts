import type { CampaignStatus, Channel, Counts, RunStats, Snapshot } from '@/api'
import { format } from '@/motion'
import { clockTimeMs } from '@/utils/time'
import { totalOf } from '@/views/shared/counts'
import { CAUSES } from '@/views/shared/causes'
import { m } from './messages'

// The event log of the live screen is built only from changes this page watched happen: the campaign's
// status, a channel's throttle turning paused or free, consent skips, and the rise of retries between two
// reads of the statistics. Each entry carries the server's own time for what it saw. There is no entry for
// a message: nothing tells this page when a particular message changed, so such a line would be invented.

export type LogKind = '' | 'human' | 'ok' | 'err' | 'warn'

export interface LogEntry {
  id: number
  /** When the change was observed, as the server stamped it. */
  at: string
  channel: 'campaign' | Channel
  kind: LogKind
  text: string
}

export type NewEntry = Omit<LogEntry, 'id'>

const CHANNELS: readonly Channel[] = ['sms', 'email']

/** A campaign moving on to sending, finished or failed. */
export function statusEntries(prev: CampaignStatus, next: Snapshot): NewEntry[] {
  if (prev === next.status) return []
  const total = totalOf(next.counts.sms) + totalOf(next.counts.email)
  switch (next.status) {
    case 'approving':
      // The schedule's time came (D-023): the audience was counted again and the messages are being queued.
      return prev === 'scheduled' ? [{ at: next.at, channel: 'campaign', kind: '', text: m().entry.timeCame }] : []
    case 'sending':
      return [{ at: next.materialized_at ?? next.at, channel: 'campaign', kind: '', text: m().entry.started(format(total)) }]
    case 'completed': {
      const sent = next.totals.accepted + next.totals.delivered + next.totals.undelivered
      const text = total === 0 ? m().entry.nobody : m().entry.delivered(format(next.totals.delivered), format(sent))
      return [{ at: next.completed_at ?? next.at, channel: 'campaign', kind: 'ok', text: m().entry.completed(text) }]
    }
    case 'failed':
      return [{ at: next.at, channel: 'campaign', kind: 'err', text: m().entry.failed(next.failure_reason ?? m().entry.noWhy) }]
    default:
      return []
  }
}

/** What the throttle said about each channel, keeping what was known for a channel the snapshot did not mention. */
export function pausedOf(prev: Record<Channel, boolean>, next: Snapshot): Record<Channel, boolean> {
  return { sms: next.pacing?.sms?.paused ?? prev.sms, email: next.pacing?.email?.paused ?? prev.email }
}

/** A channel turning paused (a 429 from the provider) or free again. */
export function pauseEntries(prev: Record<Channel, boolean>, next: Snapshot): NewEntry[] {
  const now = pausedOf(prev, next)
  const out: NewEntry[] = []
  for (const channel of CHANNELS) {
    if (now[channel] === prev[channel]) continue
    if (now[channel]) {
      const until = next.pacing?.[channel]?.paused_until
      out.push({ at: next.at, channel, kind: 'err', text: m().entry.paused(m().ch[channel], until ? clockTimeMs(until) : null) })
    } else {
      out.push({ at: next.at, channel, kind: 'ok', text: m().entry.resumed(m().ch[channel]) })
    }
  }
  return out
}

/** Messages skipped since the last snapshot: the only skip there is, is a recipient who withdrew consent after approval (A2). */
export function skipEntries(prev: Record<Channel, number>, next: Snapshot): NewEntry[] {
  const out: NewEntry[] = []
  for (const channel of CHANNELS) {
    const rose = next.counts[channel].skipped - prev[channel]
    if (rose > 0) out.push({ at: next.at, channel, kind: 'warn', text: m().entry.skipped(m().ch[channel], format(rose)) })
  }
  return out
}

/** The skipped count of each channel, for the next comparison. */
export function skippedOf(counts: Counts): Record<Channel, number> {
  return { sms: counts.sms.skipped, email: counts.email.skipped }
}

/** Retries that happened between two reads of the statistics, by cause, and replays of lost acknowledgements. */
export function retryEntries(prev: RunStats, next: RunStats): NewEntry[] {
  const out: NewEntry[] = []
  for (const channel of CHANNELS) {
    const now = next.channels[channel]?.retries_by_cause
    if (!now) continue
    const was = prev.channels[channel]?.retries_by_cause
    const rose = CAUSES.map(({ key, label }) => ({ label, n: now[key] - (was?.[key] ?? 0) })).filter((c) => c.n > 0)
    const retries = rose.reduce((sum, c) => sum + c.n, 0)
    if (retries > 0) {
      const causes = rose.length === 1 ? rose[0]!.label : rose.map((c) => `${format(c.n)} × ${c.label}`).join(' · ')
      out.push({ at: next.generated_at, channel, kind: 'err', text: m().entry.retries(m().ch[channel], retries, format(retries), causes) })
    }
    const replays = now.replays - (was?.replays ?? 0)
    if (replays > 0) {
      out.push({ at: next.generated_at, channel, kind: 'ok', text: m().entry.replays(m().ch[channel], replays, format(replays)) })
    }
  }
  return out
}
