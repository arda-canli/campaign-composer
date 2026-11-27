// Small DOM helpers shared by the animations.
import { reduced } from './reduced'

export function noop(): void {}

/** A callback option that may be missing: calling the result is always safe. */
export function callback<A extends unknown[]>(f: ((...args: A) => void) | null | undefined): (...args: A) => void {
  return typeof f === 'function' ? f : noop
}

export function mk<K extends keyof HTMLElementTagNameMap>(tag: K, cls?: string | null, text?: string | null): HTMLElementTagNameMap[K] {
  const n = document.createElement(tag)
  if (cls) n.className = cls
  if (text != null) n.textContent = text
  return n
}

export function clamp(v: number, a: number, b: number): number {
  return v < a ? a : v > b ? b : v
}

/** The text as a string in NFC: a missing value is empty. */
export function nfc(s: unknown): string {
  return String(s == null ? '' : s).normalize('NFC')
}

/** A number from a CSS custom property or other computed value, or the fallback when it is not one. */
export function cssNum(el: Element, prop: string, fallback: number): number {
  const v = parseFloat(getComputedStyle(el).getPropertyValue(prop))
  return Number.isFinite(v) ? v : fallback
}

// Web Animations for tiny mechanical accents (flicks, slams). Skipped under reduced motion.
export function accent(el: Element | null | undefined, frames: Keyframe[], options: KeyframeAnimationOptions): Animation | null {
  if (!el || typeof el.animate !== 'function' || reduced()) return null
  try {
    return el.animate(frames, options)
  } catch {
    return null
  }
}
