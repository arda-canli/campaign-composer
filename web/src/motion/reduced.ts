const QUERY = '(prefers-reduced-motion: reduce)'

/**
 * Whether motion should be reduced: the OS setting, or data-dp-reduced on <html>
 * (used by galleries to preview the reduced-motion final states).
 */
export function reduced(): boolean {
  if (typeof document !== 'undefined' && document.documentElement?.hasAttribute('data-dp-reduced')) return true
  try {
    return typeof window !== 'undefined' && typeof window.matchMedia === 'function' && !!window.matchMedia(QUERY).matches
  } catch {
    return false
  }
}
