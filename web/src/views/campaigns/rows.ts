// What a row of the Campaigns list says and where it leads. Pure functions over the list's wire
// shape plus what a live snapshot adds, so the screen's wording and rules are tested without a DOM.
import type { RouteLocationRaw } from 'vue-router'
import type { CampaignStatus, CampaignSummary, Counts, StateCounts } from '@/api'
import { format } from '@/motion'

export type FilterKey = 'all' | 'sending' | 'needs-you' | 'completed' | 'failed'

// No "Scheduled" filter: scheduled sending (B1) is not built.
export const FILTERS: ReadonlyArray<{ key: FilterKey; label: string }> = [
  { key: 'all', label: 'All' },
  { key: 'sending', label: 'Sending' },
  { key: 'needs-you', label: 'Needs you' },
  { key: 'completed', label: 'Completed' },
  { key: 'failed', label: 'Failed' },
]

/** A list row, with what the live feed knows that the list cannot say. */
export interface Row extends CampaignSummary {
  /** Per channel, from a live snapshot; the list itself only has the sum. */
  counts: Counts | null
  /** Carried by a live snapshot of a campaign that just failed; the list has no reason. */
  failure_reason: string | null
  /** When the live snapshot behind this row was read. */
  live_at: string | null
}

/** Approving (the messages are being queued) and sending are the two statuses that still move. */
export const isInFlight = (status: CampaignStatus): boolean => status === 'approving' || status === 'sending'

/**
 * A draft with a proposal that no compose run is holding: the marketer's move. The list carries
 * no rule, but a draft gets its audience count when a rule is saved, so an audience means a rule.
 * `approving` is not here: the campaign is already signed off and the system is queuing it.
 */
export const needsYou = (row: CampaignSummary): boolean => row.status === 'draft' && row.audience !== null && !row.composing

export function inFilter(row: CampaignSummary, key: FilterKey): boolean {
  switch (key) {
    case 'all':
      return true
    case 'sending':
      return isInFlight(row.status)
    case 'needs-you':
      return needsYou(row)
    case 'completed':
      return row.status === 'completed'
    case 'failed':
      return row.status === 'failed'
  }
}

export function filterCounts(rows: readonly CampaignSummary[]): Record<FilterKey, number> {
  const counts: Record<FilterKey, number> = { all: 0, sending: 0, 'needs-you': 0, completed: 0, failed: 0 }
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

/** Messages the provider took: accepted, then delivered or undelivered. Queued and sending are not yet; failed and skipped never were. */
export const sentOf = (t: StateCounts): number => t.accepted + t.delivered + t.undelivered

export const totalOf = (t: StateCounts): number => Object.values(t).reduce((sum, n) => sum + n, 0)

/** Delivered over sent, one decimal ("97.8%"); null while nothing has been sent. */
export function deliveredPercent(t: StateCounts): string | null {
  const sent = sentOf(t)
  return sent > 0 ? `${((t.delivered / sent) * 100).toFixed(1)}%` : null
}

/** Where a click on the row goes: the screen of the step the campaign is at. */
export function destination(row: CampaignSummary): RouteLocationRaw {
  const params = { id: row.id }
  switch (row.status) {
    case 'draft':
      return { name: row.audience === null ? 'compose' : 'review', params }
    case 'approving':
    case 'sending':
      return { name: 'live', params }
    case 'completed':
    case 'failed':
      return { name: 'report', params }
  }
}

const people = (row: CampaignSummary) => (row.audience ? `${format(row.audience.total)} ${row.audience.total === 1 ? 'person' : 'people'}` : null)
const joined = (...parts: Array<string | null>) => parts.filter((p) => p !== null).join(' · ')

/** The line under the name, in the press voice: what the campaign is doing and what is next. */
export function statusPhrase(row: Row): { text: string; bad: boolean } {
  switch (row.status) {
    case 'draft':
      if (row.composing) return { text: 'composing…', bad: false }
      if (row.audience === null) return { text: 'no audience yet · open it to write the brief', bad: false }
      return { text: joined(people(row), "Claude's proposal is ready to review"), bad: false }
    case 'approving':
      return { text: joined(people(row), 'signed off, queuing the messages'), bad: false }
    case 'sending':
      return { text: joined(people(row), 'on the press now'), bad: false }
    case 'completed':
      return { text: joined(people(row), 'finished'), bad: false }
    case 'failed':
      // The list carries no reason; only a live snapshot of a campaign that failed under our eyes does.
      return { text: row.failure_reason ? `stopped: ${row.failure_reason}` : 'stopped before it finished · open it to see what happened', bad: true }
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
      return row.composing ? 'composing…' : row.audience ? 'proposal ready' : 'no proposal yet'
    case 'approving':
    case 'sending':
      return 'queuing…'
    case 'completed': {
      const skipped = row.totals.skipped
      return skipped > 0 ? `${format(total)} messages · ${format(skipped)} skipped` : `${format(total)} messages`
    }
    case 'failed':
      return total > 0 ? `${format(sentOf(row.totals))} sent of ${format(total)}` : `${format(sentOf(row.totals))} sent`
  }
}
