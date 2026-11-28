import type { StateCounts } from '@/api'
import { share } from './messages'

// What the screens mean by "sent" and "delivered": one definition, so the Campaigns list, the live screen and the
// campaign report can never disagree about the same campaign. A message is sent when a provider has accepted it.

/** Messages a provider took: accepted, then delivered or undelivered. Queued and sending are not yet; failed and skipped never were. */
export const sentOf = (t: StateCounts): number => t.accepted + t.delivered + t.undelivered

export const totalOf = (t: StateCounts): number => Object.values(t).reduce((sum, n) => sum + n, 0)

/** Delivered over sent, one decimal ("97.8%", Turkish "%97,8"); null while nothing has been sent. */
export function deliveredPercent(t: StateCounts): string | null {
  const sent = sentOf(t)
  return sent > 0 ? share(t.delivered, sent) : null
}
