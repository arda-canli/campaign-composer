import { describe, expect, it } from 'vitest'
import { absoluteTime, clockMinutes, clockTime, clockTimeMs, relativeTime } from './time'

// Dates are built from local parts and handed over as ISO strings, so the expectations hold in any time zone.
const local = (y: number, mo: number, d: number, h = 0, mi = 0, s = 0, ms = 0) => new Date(y, mo - 1, d, h, mi, s, ms)
const iso = (d: Date) => d.toISOString()

describe('clockTime', () => {
  it('is hh:mm:ss in the viewer\'s time zone, padded', () => {
    expect(clockTime(iso(local(2026, 11, 27, 14, 2, 13)))).toBe('14:02:13')
    expect(clockTime(iso(local(2026, 11, 27, 4, 5, 6)))).toBe('04:05:06')
  })
  it('takes a Date as well', () => {
    expect(clockTime(local(2026, 11, 27, 23, 59, 59))).toBe('23:59:59')
  })
})

describe('clockTimeMs', () => {
  it('adds the milliseconds, padded to three digits (the pacer\'s pause is read to the millisecond)', () => {
    expect(clockTimeMs(iso(local(2026, 11, 27, 14, 2, 11, 7)))).toBe('14:02:11.007')
    expect(clockTimeMs(iso(local(2026, 11, 27, 14, 2, 11, 412)))).toBe('14:02:11.412')
  })
})

describe('relativeTime', () => {
  const now = local(2026, 11, 27, 14, 30, 0)
  it.each([
    ['seconds ago', local(2026, 11, 27, 14, 29, 30), 'just now'],
    ['a time in the future (clock skew)', local(2026, 11, 27, 14, 31, 0), 'just now'],
    ['minutes ago', local(2026, 11, 27, 14, 12, 0), '18 min ago'],
    ['earlier today', local(2026, 11, 27, 9, 5, 0), 'today 09:05'],
    ['yesterday', local(2026, 11, 26, 18, 20, 0), 'yesterday 18:20'],
    ['this year, earlier', local(2026, 11, 23, 8, 0, 0), '23 Nov'],
    ['an earlier year', local(2025, 3, 2, 8, 0, 0), '2 Mar 2025'],
  ])('%s', (_name, at, want) => {
    expect(relativeTime(iso(at), now)).toBe(want)
  })

  it('counts yesterday by the calendar, not by 24 hours: 00:10 today vs 23:50 yesterday is 20 minutes', () => {
    expect(relativeTime(iso(local(2026, 11, 26, 23, 50, 0)), local(2026, 11, 27, 0, 10, 0))).toBe('20 min ago')
    expect(relativeTime(iso(local(2026, 11, 26, 20, 0, 0)), local(2026, 11, 27, 0, 10, 0))).toBe('yesterday 20:00')
  })
})

describe('absoluteTime', () => {
  it('is the full date and time, for a title attribute', () => {
    expect(absoluteTime(iso(local(2026, 11, 27, 14, 2, 13)))).toBe('27 Nov 2026, 14:02:13')
  })
})

describe('clockMinutes', () => {
  it('is hh:mm in the marketer\'s own zone, as a stamp or a phone shows it, with no seconds', () => {
    expect(clockMinutes(new Date(2026, 10, 27, 14, 2, 59))).toBe('14:02')
    expect(clockMinutes(new Date(2026, 10, 27, 9, 5, 0))).toBe('09:05')
  })

  it('reads an RFC 3339 string the way the server sends one', () => {
    const at = '2026-11-27T11:02:05Z'
    expect(clockMinutes(at)).toBe(clockMinutes(new Date(at)))
  })
})
