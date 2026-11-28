import { ref } from 'vue'

export type Locale = 'tr' | 'en'

/** The switch's order, and the only two languages the chrome is written in. */
export const LOCALES: readonly Locale[] = ['tr', 'en']
export const DEFAULT_LOCALE: Locale = 'tr'
export const LOCALE_STORAGE_KEY = 'composer.locale'

/** A stored value that names a language, else the default: anything else in storage is not ours to trust. */
export function initialLocale(stored: string | null): Locale {
  return LOCALES.find((l) => l === stored) ?? DEFAULT_LOCALE
}

function readStored(): string | null {
  try {
    return localStorage.getItem(LOCALE_STORAGE_KEY)
  } catch {
    // Storage can be off (private mode, a blocked cookie policy): the default applies.
    return null
  }
}

// One module-level ref, so every computed and template that calls locale() re-runs on a switch.
const current = ref<Locale>(initialLocale(readStored()))
if (typeof document !== 'undefined') document.documentElement.lang = current.value

/** The language the chrome is in now. Reactive: read it inside a computed or a template. */
export function locale(): Locale {
  return current.value
}

export function setLocale(next: Locale): void {
  current.value = next
  try {
    localStorage.setItem(LOCALE_STORAGE_KEY, next)
  } catch {
    // The choice then lasts until the page is closed, which is better than failing the switch.
  }
  if (typeof document !== 'undefined') document.documentElement.lang = next
}
