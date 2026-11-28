import { defineMessages } from '@/i18n'

// Times as a marketer reads them: in their own zone, with the month names and phrases of the chosen language.
const m = defineMessages(
  {
    months: (i: number) => ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'][i] ?? '',
    justNow: 'just now',
    minutesAgo: (n: number) => `${n} min ago`,
    today: (hhmm: string) => `today ${hhmm}`,
    yesterday: (hhmm: string) => `yesterday ${hhmm}`,
  },
  {
    months: (i: number) => ['Oca', 'Şub', 'Mar', 'Nis', 'May', 'Haz', 'Tem', 'Ağu', 'Eyl', 'Eki', 'Kas', 'Ara'][i] ?? '',
    justNow: 'az önce',
    minutesAgo: (n: number) => `${n} dk önce`,
    today: (hhmm: string) => `bugün ${hhmm}`,
    yesterday: (hhmm: string) => `dün ${hhmm}`,
  },
)

const two = (n: number) => String(n).padStart(2, '0')
const asDate = (at: string | Date) => (at instanceof Date ? at : new Date(at))
const hhmm = (d: Date) => `${two(d.getHours())}:${two(d.getMinutes())}`
const dayOf = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
const DAY = 24 * 60 * 60 * 1000

/** hh:mm:ss: the clock of the live row and of "last checked". */
export function clockTime(at: string | Date): string {
  const d = asDate(at)
  return `${hhmm(d)}:${two(d.getSeconds())}`
}

/** hh:mm: what a stamp or a phone's clock shows. */
export function clockMinutes(at: string | Date): string {
  return hhmm(asDate(at))
}

/** hh:mm:ss.mmm, for a pause the pacer holds to the millisecond. */
export function clockTimeMs(at: string | Date): string {
  const d = asDate(at)
  return `${clockTime(d)}.${String(d.getMilliseconds()).padStart(3, '0')}`
}

/**
 * "just now", "18 min ago", "today 09:05", "yesterday 18:20", "23 Nov", "2 Mar 2025". Days are
 * counted on the calendar, not in 24-hour blocks, so 23:50 is not "yesterday" at 00:10. A time
 * in the future (the server's clock ahead of ours) reads as "just now" and never as a negative age.
 */
export function relativeTime(at: string | Date, now: Date): string {
  const d = asDate(at)
  const age = now.getTime() - d.getTime()
  if (age < 60_000) return m().justNow
  if (age < 3_600_000) return m().minutesAgo(Math.floor(age / 60_000))
  const days = Math.round((dayOf(now) - dayOf(d)) / DAY)
  if (days === 0) return m().today(hhmm(d))
  if (days === 1) return m().yesterday(hhmm(d))
  const date = `${d.getDate()} ${m().months(d.getMonth())}`
  return d.getFullYear() === now.getFullYear() ? date : `${date} ${d.getFullYear()}`
}

/** The whole moment, for a title attribute: "27 Nov 2026, 14:02:13". */
export function absoluteTime(at: string | Date): string {
  const d = asDate(at)
  return `${d.getDate()} ${m().months(d.getMonth())} ${d.getFullYear()}, ${clockTime(d)}`
}
