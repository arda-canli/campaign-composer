import { locale } from './locale'

/** The thousands separator of the current language: 1,284 in English, 1.284 in Turkish. */
export function groupSeparator(): string {
  return locale() === 'tr' ? '.' : ','
}

/** Groups the digits of an integer string by threes: "1234567" -> "1,234,567" (or "1.234.567"). */
export function groupDigits(digits: string): string {
  return digits.replace(/\B(?=(\d{3})+(?!\d))/g, groupSeparator())
}

/** An integer, rounded, grouped for the current language. A non-number is 0. */
export function formatNumber(n: number): string {
  const rounded = Math.round(+n || 0)
  return (rounded < 0 ? '-' : '') + groupDigits(String(Math.abs(rounded)))
}

/** `p` is in percent units (30 is 30%). Turkish writes the sign first and a decimal comma: %12,5. */
export function formatPercent(p: number, digits = 0): string {
  const text = (+p || 0).toFixed(digits)
  return locale() === 'tr' ? `%${text.replace('.', ',')}` : `${text}%`
}
