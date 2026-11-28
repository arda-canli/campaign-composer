import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { absoluteTime, relativeTime } from './time'

const local = (y: number, mo: number, d: number, h = 0, mi = 0, s = 0) => new Date(y, mo - 1, d, h, mi, s)
beforeEach(() => setLocale('tr'))

describe('relativeTime in Turkish', () => {
  const now = local(2026, 11, 27, 14, 30)
  it.each([
    [local(2026, 11, 27, 14, 29, 30), 'az önce'],
    [local(2026, 11, 27, 14, 31), 'az önce'],
    [local(2026, 11, 27, 14, 12), '18 dk önce'],
    [local(2026, 11, 27, 9, 5), 'bugün 09:05'],
    [local(2026, 11, 26, 18, 20), 'dün 18:20'],
    [local(2026, 11, 23, 8), '23 Kas'],
    [local(2025, 3, 2, 8), '2 Mar 2025'],
  ])('%s -> %s', (at, want) => {
    expect(relativeTime(at, now)).toBe(want)
  })
  it('has every month abbreviation', () => {
    const got = Array.from({ length: 12 }, (_, i) => relativeTime(local(2025, i + 1, 5, 8), now).split(' ')[1])
    expect(got).toEqual(['Oca', 'Şub', 'Mar', 'Nis', 'May', 'Haz', 'Tem', 'Ağu', 'Eyl', 'Eki', 'Kas', 'Ara'])
  })
})

describe('absoluteTime in Turkish', () => {
  it('is the full date and time', () => {
    expect(absoluteTime(local(2026, 11, 27, 14, 2, 13))).toBe('27 Kas 2026, 14:02:13')
  })
})
