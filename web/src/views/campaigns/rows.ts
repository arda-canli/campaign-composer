// What a row of the Campaigns list says and where it leads. Pure functions over the list's wire
// shape plus what a live snapshot adds, so the screen's wording and rules are tested without a DOM.
import type { RouteLocationRaw } from 'vue-router'
import type { CampaignStatus, CampaignSummary, Counts, StateCounts } from '@/api'
import { format } from '@/motion'
import { scheduleFailureLabel, scheduledAtText, untilText } from '@/utils/schedule'
import { sentOf, totalOf } from '../shared/counts'
import { m } from './messages'

export type FilterKey = 'all' | 'sending' | 'scheduled' | 'needs-you' | 'completed' | 'failed'

// The label is a getter, so it is read in the language of the moment and follows a switch.
const filter = (key: FilterKey): { key: FilterKey; readonly label: string } => ({
  key,
  get label() {
    return m().filters[key]
  },
})
export const FILTERS: ReadonlyArray<{ key: FilterKey; readonly label: string }> = (['all', 'sending', 'scheduled', 'needs-you', 'completed', 'failed'] as const).map(filter)

/** A list row, with what the live feed knows that the list cannot say. */
export interface Row extends CampaignSummary {
  /** Per channel, from a live snapshot; the list itself only has the sum. */
  counts: Counts | null
  /** The list's own reason, or the one a live snapshot of a campaign that just failed carried. */
  failure_reason: string | null
  /** When the live snapshot behind this row was read. */
  live_at: string | null
}

/** Approving (the messages are being queued) and sending are the two statuses that still move. */
export const isInFlight = (status: CampaignStatus): boolean => status === 'approving' || status === 'sending'

/**
 * A draft with a proposal that no compose run is holding: the marketer's move. The list carries
 * no rule, but a draft gets its audience count when a rule is saved, so an audience means a rule.
 * A draft that carries a schedule failure is the marketer's move too: the schedule did not start and
 * the work was kept. `approving` and `scheduled` are not here: the campaign is signed off, and the
 * system is queuing it or waiting for its time.
 */
export const needsYou = (row: CampaignSummary): boolean =>
  row.status === 'draft' && !row.composing && (row.audience !== null || scheduleFailureLabel(row.failure_reason) !== null)

export function inFilter(row: CampaignSummary, key: FilterKey): boolean {
  switch (key) {
    case 'all':
      return true
    case 'sending':
      return isInFlight(row.status)
    case 'scheduled':
      return row.status === 'scheduled'
    case 'needs-you':
      return needsYou(row)
    case 'completed':
      return row.status === 'completed'
    case 'failed':
      return row.status === 'failed'
  }
}

export function filterCounts(rows: readonly CampaignSummary[]): Record<FilterKey, number> {
  const counts: Record<FilterKey, number> = { all: 0, sending: 0, scheduled: 0, 'needs-you': 0, completed: 0, failed: 0 }
  for (const row of rows) for (const { key } of FILTERS) if (inFilter(row, key)) counts[key]++
  return counts
}

/** Case, dots and diacritics folded the Turkish way, so "istanbul", "İSTANBUL" and "Kış"/"kis" meet. */
export const foldTr = (s: string): string =>
  s
    .toLocaleLowerCase('tr')
    .normalize('NFD')
    .replace(/[̀-ͯ]/g, '')
    .replace(/ı/g, 'i')

export function matchesSearch(row: CampaignSummary, query: string): boolean {
  const q = foldTr(query.trim())
  return q === '' || foldTr(row.name).includes(q)
}

/** Where a click on the row goes: the screen of the step the campaign is at. */
export function destination(row: CampaignSummary): RouteLocationRaw {
  const params = { id: row.id }
  switch (row.status) {
    case 'draft':
      return { name: row.audience === null ? 'compose' : 'review', params }
    case 'scheduled':
    case 'approving':
    case 'sending':
      return { name: 'live', params }
    case 'completed':
    case 'failed':
      return { name: 'report', params }
  }
}

const people = (row: CampaignSummary) => (row.audience ? m().status.people(row.audience.total) : null)
const joined = (...parts: Array<string | null>) => parts.filter((p) => p !== null).join(' · ')

/** The line under the name, in the press voice: what the campaign is doing and what is next. */
export function statusPhrase(row: Row, now: Date = new Date()): { text: string; bad: boolean } {
  switch (row.status) {
    case 'draft': {
      if (row.composing) return { text: m().status.composing, bad: false }
      const didNotStart = scheduleFailureLabel(row.failure_reason)
      if (didNotStart) return { text: m().status.draftKept(didNotStart), bad: true }
      if (row.audience === null) return { text: m().status.noAudience, bad: false }
      return { text: joined(people(row), m().status.proposalReady), bad: false }
    }
    case 'scheduled':
      return { text: row.send_at ? m().status.scheduledAt(scheduledAtText(row.send_at, now), untilText(row.send_at, now)) : m().status.scheduled, bad: false }
    case 'approving':
      return { text: joined(people(row), m().status.signedOff), bad: false }
    case 'sending':
      return { text: joined(people(row), m().status.onPress), bad: false }
    case 'completed':
      return { text: joined(people(row), m().status.finished), bad: false }
    case 'failed':
      // The list carries no reason; only a live snapshot of a campaign that failed under our eyes does.
      return { text: row.failure_reason ? m().status.stopped(row.failure_reason) : m().status.stoppedEarly, bad: true }
  }
}

export interface ChannelProgress {
  /** `all` is the one bar of a row with no per-channel counts. */
  channel: 'sms' | 'email' | 'all'
  done: number
  total: number
}

// Done is everything past the queue: sent, delivered, failed or skipped. What is left is waiting or in the provider's hands.
const progressOfCounts = (c: StateCounts) => {
  const total = totalOf(c)
  return { done: total - c.queued - c.sending, total }
}

/** One bar per channel that has messages (from a live snapshot), else one over both from the list's totals. */
export function progressOf(row: Row): ChannelProgress[] {
  if (row.counts) {
    return (['sms', 'email'] as const)
      .map((channel) => ({ channel, ...progressOfCounts(row.counts![channel]) }))
      .filter((p) => p.total > 0)
  }
  const all = progressOfCounts(row.totals)
  return all.total > 0 ? [{ channel: 'all', ...all }] : []
}

/** The text of the progress cell when it has no bars. */
export function progressNote(row: Row): string {
  const total = totalOf(row.totals)
  switch (row.status) {
    case 'draft':
      return row.composing ? m().status.composing : row.audience ? m().progress.proposalReady : m().progress.noProposal
    case 'scheduled':
      return m().progress.waiting
    case 'approving':
    case 'sending':
      return m().progress.queuing
    case 'completed': {
      const skipped = row.totals.skipped
      return skipped > 0 ? m().progress.messagesSkipped(format(total), format(skipped)) : m().progress.messages(format(total))
    }
    case 'failed':
      return total > 0 ? m().progress.sentOf(format(sentOf(row.totals)), format(total)) : m().progress.sent(format(sentOf(row.totals)))
  }
}
