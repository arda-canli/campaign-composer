import { describe, expect, it } from 'vitest'
import { format, group, pad } from './format'
import { loadReference } from '@/test/motionReference'

describe('format', () => {
  it.each([
    [0, '0'],
    [999, '999'],
    [1000, '1,000'],
    [1284, '1,284'],
    [1234567, '1,234,567'],
    [-1284, '-1,284'],
    [1283.5, '1,284'],
    [-0.4, '0'],
    [Number.NaN, '0'],
  ])('format(%s) is %s', (n, want) => {
    expect(format(n)).toBe(want)
  })

  it('agrees with the source for a spread of numbers', () => {
    const ref = loadReference()
    for (const n of [0, 1, 9, 10, 99, 100, 999, 1000, 12345, 100000, 1e6, 123456789, -5, -1000, 0.5, 1.5, -0.5, 2.5, 1e12]) {
      expect(format(n)).toBe(ref.format(n))
    }
  })
})

describe('group and pad', () => {
  it('group puts a comma before every three digits from the right', () => {
    expect(group('968')).toBe('968')
    expect(group('0968')).toBe('0,968')
    expect(group('1234567')).toBe('1,234,567')
  })

  it('pad left-fills with zeros to the width and never truncates', () => {
    expect(pad(968, 4)).toBe('0968')
    expect(pad(12345, 4)).toBe('12345')
    expect(pad(7, 0)).toBe('7')
  })
})
