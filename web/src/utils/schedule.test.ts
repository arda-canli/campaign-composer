import { describe, expect, it } from 'vitest'
import { checkSendAt, defaultSendAt, inputValue, scheduleFailureLabel, scheduledAtText, timeZoneName, untilText } from './schedule'

// Local-time parts, so the expectations hold in any zone the tests run in.
const local = (y: number, mo: number, d: number, h = 0, mi = 0, s = 0, ms = 0) => new Date(y, mo - 1, d, h, mi, s, ms)
const NOW = local(2026, 11, 28, 12, 0, 0)
const plus = (ms: number) => new Date(NOW.getTime() + ms)
const DAY = 24 * 60 * 60 * 1000

describe('checkSendAt: the server\'s window, mirrored (60 s to 30 days from now, both ends allowed)', () => {
  it('59 s ahead is too soon', () => {
    const r = checkSendAt(inputValue(plus(59_000), true), NOW)
    expect(r).toEqual({ ok: false, message: 'Pick a time at least 1 minute from now.' })
  })
  it('60 s ahead is the first time that is accepted, and the ISO it sends is that very instant', () => {
    const r = checkSendAt(inputValue(plus(60_000), true), NOW)
    expect(r.ok).toBe(true)
    if (r.ok) expect(r.iso).toBe(plus(60_000).toISOString())
  })
  it('30 days ahead is the last time that is accepted', () => {
    expect(checkSendAt(inputValue(plus(30 * DAY), true), NOW).ok).toBe(true)
  })
  it('30 days and 1 s ahead is too far', () => {
    expect(checkSendAt(inputValue(plus(30 * DAY + 1000), true), NOW)).toEqual({ ok: false, message: 'Pick a time within 30 days from now.' })
  })
  it('a time in the past is too soon', () => {
    expect(checkSendAt(inputValue(plus(-3_600_000), true), NOW)).toEqual({ ok: false, message: 'Pick a time at least 1 minute from now.' })
  })
  it('nothing chosen, or something that is not a local date-time, is asked for again', () => {
    for (const v of ['', '   ', 'tomorrow', '2026-13-40T99:99', '2026-02-30T10:00']) {
      expect(checkSendAt(v, NOW)).toEqual({ ok: false, message: 'Choose a date and time.' })
    }
  })
  it('reads the value in the browser\'s own zone (minutes only, or with seconds)', () => {
    const a = checkSendAt('2026-11-28T14:30', NOW)
    const b = checkSendAt('2026-11-28T14:30:15', NOW)
    expect(a.ok && a.iso).toBe(local(2026, 11, 28, 14, 30).toISOString())
    expect(b.ok && b.iso).toBe(local(2026, 11, 28, 14, 30, 15).toISOString())
  })
})

describe('inputValue', () => {
  it('is the local yyyy-mm-ddThh:mm of a date, padded, for a datetime-local input', () => {
    expect(inputValue(local(2026, 1, 5, 4, 7))).toBe('2026-01-05T04:07')
  })
  it('with seconds on request', () => {
    expect(inputValue(local(2026, 1, 5, 4, 7, 9), true)).toBe('2026-01-05T04:07:09')
  })
})

describe('scheduledAtText', () => {
  it('names the day and the clock, and the year only when it is not this one', () => {
    expect(scheduledAtText(local(2026, 12, 1, 9, 5).toISOString(), NOW)).toBe('1 Dec 09:05')
    expect(scheduledAtText(local(2027, 1, 2, 18, 30).toISOString(), NOW)).toBe('2 Jan 2027 18:30')
  })
})

describe('untilText', () => {
  it.each([
    [0, 'starting now'],
    [-5000, 'starting now'],
    [30_000, 'in under a minute'],
    [60_000, 'in 1 min'],
    [61_000, 'in 2 min'],
    [59 * 60_000, 'in 59 min'],
    [2 * 3_600_000, 'in 2 h'],
    [2 * 3_600_000 + 20 * 60_000, 'in 2 h'],
    [2 * 3_600_000 + 40 * 60_000, 'in 3 h'],
    [30 * 3_600_000, 'in 1 day'],
    [3 * DAY, 'in 3 days'],
  ])('%i ms ahead reads "%s"', (ms, text) => {
    expect(untilText(plus(ms).toISOString(), NOW)).toBe(text)
  })
})

describe('scheduleFailureLabel', () => {
  it('words the three reasons a schedule could not start, in plain language', () => {
    expect(scheduleFailureLabel('schedule_audience_empty')).toBe("Didn't start: nobody could be reached when it was time")
    expect(scheduleFailureLabel('schedule_crm_unavailable')).toBe("Didn't start: the customer database didn't answer")
    expect(scheduleFailureLabel('schedule_rule_rejected')).toBe("Didn't start: the audience rule is no longer valid")
  })
  it('is null for any other reason, and for none', () => {
    expect(scheduleFailureLabel('something else')).toBeNull()
    expect(scheduleFailureLabel(null)).toBeNull()
  })
})

describe('timeZoneName', () => {
  it('is the browser\'s zone, never empty', () => {
    expect(timeZoneName().length).toBeGreaterThan(0)
  })
})

describe('defaultSendAt', () => {
  it('is an hour from now, rounded up to the next quarter hour, so a first look at the field is a time that works', () => {
    expect(defaultSendAt(local(2026, 11, 28, 12, 0, 0)).getTime()).toBe(local(2026, 11, 28, 13, 0, 0).getTime())
    expect(defaultSendAt(local(2026, 11, 28, 12, 0, 1)).getTime()).toBe(local(2026, 11, 28, 13, 15, 0).getTime())
    expect(defaultSendAt(local(2026, 11, 28, 12, 44, 0)).getTime()).toBe(local(2026, 11, 28, 13, 45, 0).getTime())
  })
  it('always passes the check it is the default for', () => {
    const now = local(2026, 11, 28, 12, 7, 31)
    expect(checkSendAt(inputValue(defaultSendAt(now)), now).ok).toBe(true)
  })
})
