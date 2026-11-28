import { beforeEach } from 'vitest'
import { LOCALE_STORAGE_KEY, setLocale } from '@/i18n/locale'

// The suite was written against the English UI, and Turkish is the product default. Every test
// starts in English with no stored choice; a test about Turkish says so with setLocale('tr').
beforeEach(() => {
  localStorage.removeItem(LOCALE_STORAGE_KEY)
  setLocale('en')
  // setLocale stores its choice, and the next test must not inherit it.
  localStorage.removeItem(LOCALE_STORAGE_KEY)
})
