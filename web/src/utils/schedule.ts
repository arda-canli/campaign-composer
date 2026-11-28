// Scheduled sending (D-023) as the marketer sees it: when a send may be set for, how a time reads, and
// why a schedule that could not start says so. The window mirrors the server's (approval.go: from
// MinLead to MaxLead, both ends allowed), so the screen refuses what the server would refuse, in words;
// the server still has the last word (422 `send_at_out_of_range`).
import { defineMessages } from '@/i18n'

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

const m = defineMessages(
  {
    months: (i: number) => ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'][i] ?? '',
    chooseDateTime: 'Choose a date and time.',
    tooSoon: 'Pick a time at least 1 minute from now.',
    tooFar: 'Pick a time within 30 days from now.',
    startingNow: 'starting now',
    underMinute: 'in under a minute',
    inMinutes: (n: number) => `in ${n} min`,
    inHours: (n: number) => `in ${n} h`,
    inDays: (n: number) => `in ${n} ${n === 1 ? 'day' : 'days'}`,
    localTime: 'local time',
    failure: {
      schedule_audience_empty: "Didn't start: nobody could be reached when it was time",
      schedule_crm_unavailable: "Didn't start: the customer database didn't answer",
      schedule_rule_rejected: "Didn't start: the audience rule is no longer valid",
    },
  },
  {
    months: (i: number) => ['Oca', 'Şub', 'Mar', 'Nis', 'May', 'Haz', 'Tem', 'Ağu', 'Eyl', 'Eki', 'Kas', 'Ara'][i] ?? '',
    chooseDateTime: 'Tarih ve saat seçin.',
    tooSoon: 'Şu andan en az 1 dakika sonrası için bir zaman seçin.',
    tooFar: 'Şu andan en fazla 30 gün sonrası için bir zaman seçin.',
    startingNow: 'şimdi başlıyor',
    underMinute: '1 dakikadan kısa süre sonra',
    inMinutes: (n: number) => `${n} dk sonra`,
    inHours: (n: number) => `${n} sa sonra`,
    inDays: (n: number) => `${n} gün sonra`,
    localTime: 'yerel saat',
    failure: {
      schedule_audience_empty: 'Başlamadı: zamanı geldiğinde kimseye ulaşılamadı',
      schedule_crm_unavailable: 'Başlamadı: müşteri veritabanı yanıt vermedi',
      schedule_rule_rejected: 'Başlamadı: kitle kuralı artık geçerli değil',
    },
  },
)

/** The shortest lead the server accepts by default, and the longest it ever accepts. */
export const MIN_LEAD_MS = MINUTE
export const MAX_LEAD_MS = 30 * DAY

export type SendAtCheck = { ok: true; at: Date; iso: string } | { ok: false; message: string }

const two = (n: number) => String(n).padStart(2, '0')

/** The local `yyyy-mm-ddThh:mm` (with `:ss` on request) that a datetime-local input holds. */
export function inputValue(d: Date, withSeconds = false): string {
  const day = `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`
  const clock = `${two(d.getHours())}:${two(d.getMinutes())}${withSeconds ? `:${two(d.getSeconds())}` : ''}`
  return `${day}T${clock}`
}

/** What the field holds when Schedule is first chosen: an hour ahead, on the next quarter hour. */
export function defaultSendAt(now: Date): Date {
  const QUARTER = 15 * MINUTE
  return new Date(Math.ceil((now.getTime() + HOUR) / QUARTER) * QUARTER)
}

/** A datetime-local value read in the browser's own zone; null for anything that is not a real moment. */
function parseLocal(value: string): Date | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(value.trim())
  if (!m) return null
  const [y, mo, d, h, mi, s] = [Number(m[1]), Number(m[2]), Number(m[3]), Number(m[4]), Number(m[5]), Number(m[6] ?? 0)]
  const at = new Date(y, mo - 1, d, h, mi, s)
  // `new Date` rolls 30 February over to March: a value that does not survive the round trip was not a date.
  const same = at.getFullYear() === y && at.getMonth() === mo - 1 && at.getDate() === d && at.getHours() === h && at.getMinutes() === mi && at.getSeconds() === s
  return same ? at : null
}

/** Whether a chosen local time is one the server will take, and the instant to send if it is. */
export function checkSendAt(value: string, now: Date): SendAtCheck {
  const at = parseLocal(value)
  if (!at) return { ok: false, message: m().chooseDateTime }
  const lead = at.getTime() - now.getTime()
  if (lead < MIN_LEAD_MS) return { ok: false, message: m().tooSoon }
  if (lead > MAX_LEAD_MS) return { ok: false, message: m().tooFar }
  return { ok: true, at, iso: at.toISOString() }
}

/** "1 Dec 09:05", with the year when it is not this one: the day and the clock in the viewer's zone. */
export function scheduledAtText(at: string | Date, now: Date): string {
  const d = at instanceof Date ? at : new Date(at)
  const year = d.getFullYear() === now.getFullYear() ? '' : ` ${d.getFullYear()}`
  return `${d.getDate()} ${m().months(d.getMonth())}${year} ${two(d.getHours())}:${two(d.getMinutes())}`
}

/** "in 2 h", "in 5 min": how far off a start is. A start that is due or late is "starting now". */
export function untilText(at: string | Date, now: Date): string {
  const ms = (at instanceof Date ? at : new Date(at)).getTime() - now.getTime()
  if (ms <= 0) return m().startingNow
  if (ms < MINUTE) return m().underMinute
  if (ms < HOUR) return m().inMinutes(Math.ceil(ms / MINUTE))
  if (ms < DAY) return m().inHours(Math.round(ms / HOUR))
  return m().inDays(Math.round(ms / DAY))
}

/** The zone the browser reports, for the line that says which clock the time is on. */
export function timeZoneName(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || m().localTime
}

// What the backend writes on a draft whose schedule could not start (D-023): the campaign is back to a
// draft with the work kept, and the reason is one of these codes.
export function scheduleFailureLabel(reason: string | null | undefined): string | null {
  const labels: Record<string, string> = m().failure
  return reason && Object.hasOwn(labels, reason) ? labels[reason]! : null
}
