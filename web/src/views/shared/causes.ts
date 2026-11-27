import type { RetriesByCause } from '@/api'

/** The four ways an attempt can fail and be followed by another; a replay is a success and is counted apart. */
export type RetryCause = keyof Omit<RetriesByCause, 'replays'>

/**
 * Retry causes in the words the screens use, in the order they are listed. The server's `unavailable` covers
 * a 5xx answer and an answer that could not be read (it arrived, but was not one of ours), so the label says
 * both: "5xx" alone would claim less than was counted.
 */
export const CAUSES: ReadonlyArray<{ key: RetryCause; label: string }> = [
  { key: 'rate_limited', label: '429' },
  { key: 'unavailable', label: '5xx or unreadable answer' },
  { key: 'timeout', label: 'timeout' },
  { key: 'network', label: 'no connection' },
]
