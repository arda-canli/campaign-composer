import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { counterGSM } from './gsm'
import { loadReference, referenceSource } from '@/test/motionReference'

// The source is evaluated here, in a function scope with a fake window, and its answer is
// the expectation: counterGSM is the one piece of logic that must match the Go side's
// encoding analysis, so it must not drift from the approved file by even a part.
const ref = loadReference()

const a = (n: number) => 'a'.repeat(n)
const s = (n: number) => 'ş'.repeat(n)

const TABLE: Array<[string, string]> = [
  ['empty', ''],
  ['one space', ' '],
  ['plain GSM-7 word', 'Merhaba'],
  ['the gallery SMS, Turkish letters in GSM-7 position (ü ö Ç)', 'Selam Elif, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30.'],
  ['the same with the Turkish-only letters (ç ş ğ ı)', 'Selam Elif, sepetindeki ürünler seni bekliyor! Kaçırma, gece yarısı bitiyor.'],
  ['ç alone (not GSM)', 'ç'],
  ['Ç alone (GSM basic)', 'Ç'],
  ['ğ alone', 'ğ'],
  ['Ğ alone', 'Ğ'],
  ['ı alone (dotless)', 'ı'],
  ['İ alone (dotted capital)', 'İ'],
  ['ş alone', 'ş'],
  ['Ş alone', 'Ş'],
  ['ö ü Ö Ü (GSM basic)', 'öüÖÜ'],
  ['the whole Turkish alphabet extras', 'çÇğĞıİöÖşŞüÜ'],
  ['extension table, all of it', '^{}\\[~]|€'],
  ['form feed (extension)', 'a\fb'],
  ['extension characters repeated', '€€€ {{ }}'],
  ['GSM-7 control characters and symbols', '£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ'],
  ['Greek capital outside GSM (alpha)', 'ΑΒΓ'],
  ['backtick and nbsp (not GSM)', 'a`b c'],
  ['160 GSM-7 characters', a(160)],
  ['161 GSM-7 characters', a(161)],
  ['306 GSM-7 characters (2 full parts)', a(306)],
  ['307 GSM-7 characters', a(307)],
  ['153 + 153 + 1', a(307) + 'b'],
  ['160 septets with an extension pair at the end', a(158) + '{'],
  ['an extension pair across the 153 boundary', a(152) + '{' + a(20)],
  ['an extension pair exactly filling a part', a(151) + '{' + a(30)],
  ['70 UCS-2 characters', s(70)],
  ['71 UCS-2 characters', s(71)],
  ['134 UCS-2 characters (2 full parts)', s(134)],
  ['135 UCS-2 characters', s(135)],
  ['an emoji surrogate pair at the part boundary (UCS-2)', s(66) + '😀' + s(10)],
  ['an emoji pair that fits in the single part', s(60) + '😀'],
  ['an emoji pair straddling 70 units', s(69) + '😀'],
  ['an emoji in an otherwise GSM text', a(158) + '😀'],
  ['only emoji', '😀😀😀'],
  ['NFC é (GSM basic)', 'Café'],
  ['NFD é composes to NFC é', 'Café'],
  ['NFD ş composes to ş (UCS-2)', 'ş'],
  ['NFD İ composes to İ', 'İ'],
  ['NFD ç composes to ç', 'ç'],
  ['NFD and NFC of the same word', 'Gülsahnur Gülşahnur'],
  ['a combining mark with no composition', 'á̂'],
  ['newlines and carriage returns', 'a\nb\r\nc'],
  ['a mix of everything', 'Hi € {name} ğ 😀 ç ö ü Ö £ ¥ \n ~'],
  ['the worst-case name from the gallery', 'Selam Gülşahnur, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.'],
]

describe('counterGSM parity with the source (row 1)', () => {
  it('has at least 25 hand-picked inputs', () => {
    expect(TABLE.length).toBeGreaterThanOrEqual(25)
  })

  it.each(TABLE)('%s', (_name, text) => {
    expect(counterGSM(text)).toEqual(ref.counterGSM(text))
  })

  it('has the known answers for the boundaries, so a wrong reference cannot make a wrong port pass', () => {
    expect(counterGSM('')).toEqual({ chars: 0, encoding: 'GSM-7', units: 0, parts: 0, nonGsm: [], ext: [], single: 160, perPart: 153 })
    expect(pick(counterGSM(a(160)), ['units', 'parts'])).toEqual({ units: 160, parts: 1 })
    expect(pick(counterGSM(a(161)), ['units', 'parts'])).toEqual({ units: 161, parts: 2 })
    expect(pick(counterGSM(a(306)), ['units', 'parts'])).toEqual({ units: 306, parts: 2 })
    expect(pick(counterGSM(a(307)), ['units', 'parts'])).toEqual({ units: 307, parts: 3 })
    expect(counterGSM(s(70))).toMatchObject({ encoding: 'UCS-2', units: 70, parts: 1, single: 70, perPart: 67, nonGsm: ['ş'] })
    expect(pick(counterGSM(s(71)), ['units', 'parts'])).toEqual({ units: 71, parts: 2 })
    expect(counterGSM('^{}\\[~]|€')).toMatchObject({ encoding: 'GSM-7', units: 18, ext: ['^', '{', '}', '\\', '[', '~', ']', '|', '€'] })
    expect(counterGSM('çğıİşÇöü').nonGsm).toEqual(['ç', 'ğ', 'ı', 'İ', 'ş'])
    // The pair is never split: 66 units, then an emoji (2) would end at 68 > 67, so it opens part 2.
    expect(counterGSM(s(66) + '😀' + s(10))).toMatchObject({ chars: 77, units: 78, parts: 2 })
    // NFC first: the decomposed é is one character, and é is in the GSM table.
    expect(counterGSM('Café')).toMatchObject({ chars: 4, encoding: 'GSM-7' })
  })

  it('treats a missing text as empty, like the source', () => {
    for (const bad of [undefined, null] as unknown as string[]) {
      expect(counterGSM(bad)).toEqual(ref.counterGSM(bad))
      expect(counterGSM(bad).parts).toBe(0)
    }
  })

  it('agrees with the source on every single character of the first 1,280 code points and the punctuation block', () => {
    // Walks the whole GSM 03.38 table and its extension table, one character at a time, so a mistyped table cannot hide.
    const points = [...Array.from({ length: 0x500 }, (_, i) => i), ...Array.from({ length: 0x70 }, (_, i) => 0x2000 + i), 0x1f600, 0xfffd]
    for (const cp of points) {
      if (cp >= 0xd800 && cp <= 0xdfff) continue // a lone surrogate is not a character
      const text = 'a' + String.fromCodePoint(cp) + 'b'
      expect(counterGSM(text), 'U+' + cp.toString(16)).toEqual(ref.counterGSM(text))
    }
  })

  it('agrees with the source on 600 generated texts (seeded)', () => {
    const alphabet = [
      ...'abcdeXYZ 0123456789.,!?%:;@',
      ...'çÇğĞıİöÖşŞüÜ',
      ...'£$¥èéùìòØøÅåΔΦΓΛΩΠΨΣΘΞÆæßÉÄÖÑÜ§¿äöñüà',
      ...'^{}\\[~]|€\f',
      '\n',
      '\r',
      '😀',
      '🇹🇷',
      '́',
      '̧',
      '`',
      ' ',
      'ΑΒ',
    ]
    let state = 20261127
    const rnd = () => {
      state = (state * 1664525 + 1013904223) >>> 0
      return state / 4294967296
    }
    for (let i = 0; i < 600; i++) {
      // Bias toward lengths around the part boundaries, where an off-by-one hides.
      const len = [0, 1, 5, 66, 67, 68, 69, 70, 71, 134, 135, 152, 153, 154, 159, 160, 161, 305, 306, 307, 400][i % 21]! + (i % 3) - 1
      let text = ''
      for (let k = 0; k < Math.max(0, len); k++) text += alphabet[Math.floor(rnd() * alphabet.length)]
      expect(counterGSM(text), JSON.stringify(text)).toEqual(ref.counterGSM(text))
    }
  })
})

describe('the source fixture', () => {
  // A path, not `new URL(..., import.meta.url)`: under jsdom that URL class resolves against the page, not the file.
  const original = resolve(import.meta.dirname, '../../../docs/design/final/motion.js')

  // The fixture is a copy because the web container sees only web/; where docs/ is reachable it must still be the approved file.
  it.skipIf(!existsSync(original))('is byte for byte the approved docs/design/final/motion.js', () => {
    expect(referenceSource).toBe(readFileSync(original, 'utf8'))
  })
})

function pick<T extends object, K extends keyof T>(o: T, keys: K[]): Pick<T, K> {
  const out = {} as Pick<T, K>
  for (const k of keys) out[k] = o[k]
  return out
}
