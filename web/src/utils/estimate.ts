// Estimates the review and approve screens make out of numbers the server sent. They are labelled
// as estimates where they are shown: the server is the authority on what was really sent.

import { defineMessages } from '@/i18n'

const m = defineMessages(
  {
    underSecond: 'under a second',
    seconds: (s: number) => `${s} s`,
    minSec: (min: number, s: number) => `${min} min ${s} s`,
    minutes: (min: number) => `${min} min`,
    hourMin: (h: number, min: number) => `${h} h ${min} min`,
    hours: (h: number) => `${h} h`,
  },
  {
    underSecond: 'bir saniyeden kısa',
    seconds: (s: number) => `${s} sn`,
    minSec: (min: number, s: number) => `${min} dk ${s} sn`,
    minutes: (min: number) => `${min} dk`,
    hourMin: (h: number, min: number) => `${h} sa ${min} dk`,
    hours: (h: number) => `${h} sa`,
  },
)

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

/** "13 s", "2 min 5 s", "1 h 12 min" (Turkish: "13 sn", "2 dk 5 sn", "1 sa 12 dk"): the largest two units. */
export function durationText(seconds: number): string {
  if (seconds < 1) return m().underSecond
  if (seconds < 120) return m().seconds(seconds)
  if (seconds < 3600) {
    const min = Math.floor(seconds / 60)
    const s = seconds % 60
    return s > 0 ? m().minSec(min, s) : m().minutes(min)
  }
  const h = Math.floor(seconds / 3600)
  const min = Math.floor((seconds % 3600) / 60)
  return min > 0 ? m().hourMin(h, min) : m().hours(h)
}
