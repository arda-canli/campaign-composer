import { computed } from 'vue'
import { describe, expect, it } from 'vitest'
import { DEFAULT_LOCALE, LOCALES, LOCALE_STORAGE_KEY, initialLocale, locale, setLocale } from './locale'

describe('initialLocale', () => {
  it.each([
    [null, 'tr'],
    ['xx', 'tr'],
    ['', 'tr'],
    ['EN', 'tr'],
    ['en', 'en'],
    ['tr', 'tr'],
  ])('%j gives %s', (stored, want) => {
    expect(initialLocale(stored)).toBe(want)
  })

  it('defaults to Turkish and offers tr then en', () => {
    expect(DEFAULT_LOCALE).toBe('tr')
    expect(LOCALES).toEqual(['tr', 'en'])
  })
})

describe('setLocale', () => {
  it('updates the reactive read, the storage and <html lang>, both ways', () => {
    setLocale('tr')
    expect(locale()).toBe('tr')
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBe('tr')
    expect(document.documentElement.lang).toBe('tr')
    setLocale('en')
    expect(locale()).toBe('en')
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBe('en')
    expect(document.documentElement.lang).toBe('en')
  })

  it('re-runs a computed that reads locale()', () => {
    const label = computed(() => (locale() === 'tr' ? 'Merhaba' : 'Hello'))
    expect(label.value).toBe('Hello')
    setLocale('tr')
    expect(label.value).toBe('Merhaba')
  })

  it('still switches when storage throws', () => {
    const real = Storage.prototype.setItem
    Storage.prototype.setItem = () => {
      throw new Error('quota')
    }
    try {
      setLocale('tr')
      expect(locale()).toBe('tr')
    } finally {
      Storage.prototype.setItem = real
    }
  })
})
