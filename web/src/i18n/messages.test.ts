import { computed } from 'vue'
import { describe, expect, it } from 'vitest'
import { defineMessages } from './messages'
import { setLocale } from './locale'

const m = defineMessages(
  { title: 'Compose', nested: { hi: 'Hello' }, sent: (n: number) => `${n} sent` },
  { title: 'Oluştur', nested: { hi: 'Merhaba' }, sent: (n: number) => `${n} gönderildi` },
)

describe('defineMessages', () => {
  it('reads the current locale on each call', () => {
    expect(m().title).toBe('Compose')
    expect(m().sent(3)).toBe('3 sent')
    setLocale('tr')
    expect(m().title).toBe('Oluştur')
    expect(m().nested.hi).toBe('Merhaba')
    expect(m().sent(3)).toBe('3 gönderildi')
  })

  it('makes a computed re-evaluate after a switch', () => {
    const title = computed(() => m().title)
    expect(title.value).toBe('Compose')
    setLocale('tr')
    expect(title.value).toBe('Oluştur')
  })

  it('is a type error when the Turkish dictionary has a missing key, an extra key or another argument list', () => {
    // These never run; vue-tsc fails the build if a @ts-expect-error stops being an error.
    const never = () => {
      // @ts-expect-error missing key `nested`
      defineMessages({ a: 'A', nested: { hi: 'x' } }, { a: 'A' })
      // @ts-expect-error extra key `b`
      defineMessages({ a: 'A' }, { a: 'A', b: 'B' })
      // @ts-expect-error argument list differs (string instead of number)
      defineMessages({ f: (n: number) => `${n}` }, { f: (s: string) => s })
      // @ts-expect-error a string where a function is required
      defineMessages({ f: (n: number) => `${n}` }, { f: 'x' })
      // @ts-expect-error missing nested key
      defineMessages({ nested: { hi: 'x', bye: 'y' } }, { nested: { hi: 'x' } })
    }
    expect(typeof never).toBe('function')
  })
})
