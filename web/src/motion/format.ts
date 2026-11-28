import { groupDigits } from '@/i18n/format'

/** Groups the digits of an integer string with the language's separator: "1234567" -> "1,234,567" (Turkish "1.234.567"). */
export function group(s: string): string {
  return groupDigits(s)
}

/** Left-fills with zeros to width w; never truncates. */
export function pad(n: number | string, w: number): string {
  let s = String(n)
  while (s.length < w) s = '0' + s
  return s
}

/** Formats a number with the language's grouping: 1284 -> "1,284" (Turkish "1.284"). Rounds; a non-number is 0. */
export function format(n: number): string {
  const rounded = Math.round(+n || 0)
  return (rounded < 0 ? '-' : '') + group(String(Math.abs(rounded)))
}
