import type { RetriesByCause } from '@/api'
import { m } from './messages'

/** The four ways an attempt can fail and be followed by another; a replay is a success and is counted apart. */
export type RetryCause = keyof Omit<RetriesByCause, 'replays'>

/**
 * Retry causes in the words the screens use, in the order they are listed. The server's `unavailable` covers
 * a 5xx answer and an answer that could not be read (it arrived, but was not one of ours), so the label says
 * both: "5xx" alone would claim less than was counted.
 */
export const CAUSES: ReadonlyArray<{ key: RetryCause; label: string }> = [
  // A getter reads the language when the label is used, so the list follows a switch without being rebuilt.
  { key: 'rate_limited', get label() { return m().causes.rate_limited } },
  { key: 'unavailable', get label() { return m().causes.unavailable } },
  { key: 'timeout', get label() { return m().causes.timeout } },
  { key: 'network', get label() { return m().causes.network } },
]
