import { describe, expect, it } from 'vitest'
import { formatNumber, formatPercent } from './format'
import { setLocale } from './locale'

const numbers: [number, string, string][] = [
  [0, '0', '0'],
  [7, '7', '7'],
  [1284, '1,284', '1.284'],
  [1234567, '1,234,567', '1.234.567'],
  [-1284, '-1,284', '-1.284'],
  [12.6, '13', '13'],
  [Number.NaN, '0', '0'],
]

describe('formatNumber', () => {
  it.each(numbers)('%s -> en %s, tr %s', (n, en, tr) => {
    expect(formatNumber(n)).toBe(en)
    setLocale('tr')
    expect(formatNumber(n)).toBe(tr)
  })
})

describe('formatPercent', () => {
  it('puts the sign after the number in English and before it in Turkish', () => {
    expect(formatPercent(30)).toBe('30%')
    expect(formatPercent(12.5, 1)).toBe('12.5%')
    setLocale('tr')
    expect(formatPercent(30)).toBe('%30')
    expect(formatPercent(12.5, 1)).toBe('%12,5')
  })

  it('rounds to the digits asked for', () => {
    expect(formatPercent(12.56)).toBe('13%')
    setLocale('tr')
    expect(formatPercent(0.04, 1)).toBe('%0,0')
  })
})
