// Estimates the review and approve screens make out of numbers the server sent. They are labelled
// as estimates where they are shown: the server is the authority on what was really sent.

/**
 * Billable SMS segments the send will use, at most: the parts of the worst-case recipient times
 * the people the SMS reaches. Shorter first names may need fewer parts, so it is an upper estimate.
 */
export function segmentsToSend(parts: number, reach: number): number {
  return Math.max(0, parts) * Math.max(0, reach)
}

/**
 * Whole seconds a channel needs at the pacer's target rate, rounded up. Null when there is no rate
 * to divide by: an estimate that cannot be made is not made.
 */
export function sendSeconds(recipients: number, perSec: number): number | null {
  if (!Number.isFinite(perSec) || perSec <= 0) return null
  if (recipients <= 0) return 0
  return Math.ceil(recipients / perSec)
}

/** "13 s", "2 min 5 s", "1 h 12 min": the largest two units, in the screen's own English. */
export function durationText(seconds: number): string {
  if (seconds < 1) return 'under a second'
  if (seconds < 120) return `${seconds} s`
  if (seconds < 3600) {
    const m = Math.floor(seconds / 60)
    const s = seconds % 60
    return s > 0 ? `${m} min ${s} s` : `${m} min`
  }
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  return m > 0 ? `${h} h ${m} min` : `${h} h`
}
