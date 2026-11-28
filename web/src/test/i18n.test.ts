import { describe, expect, it } from 'vitest'
import { englishLeftovers } from './i18n'

describe('englishLeftovers', () => {
  it('finds whole English function words, lower-cased, in order', () => {
    expect(englishLeftovers('Your campaign is Ready. Nothing to do')).toEqual(['your', 'is', 'nothing', 'do'])
  })
  it('is clean on Turkish, including words that only contain an English one', () => {
    expect(englishLeftovers('Kampanyanızı onaylayın. Çok teşekkürler, ışık, sonuçlar')).toEqual([])
    expect(englishLeftovers('another thematic android')).toEqual([])
  })
  it('treats Turkish letters as word characters', () => {
    expect(englishLeftovers('ıthe the')).toEqual(['the'])
  })
  it('removes the allow-listed substrings before scanning', () => {
    expect(englishLeftovers('Merhaba The Face of Fashion', ['The Face of Fashion'])).toEqual([])
    expect(englishLeftovers('Merhaba The Face', ['The Face of Fashion'])).toEqual(['the'])
  })
})
