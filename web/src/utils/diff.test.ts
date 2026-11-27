import { describe, expect, it } from 'vitest'
import { changedWords, diffWords, type DiffPart } from './diff'

// FE5 row 6: "what changed" is a word-level diff of Claude's proposal against the marketer's text.
const before = (parts: DiffPart[]) => parts.filter((p) => p.kind !== 'ins').map((p) => p.text).join('')
const after = (parts: DiffPart[]) => parts.filter((p) => p.kind !== 'del').map((p) => p.text).join('')

describe('diffWords', () => {
  it('identical text is one unchanged run', () => {
    expect(diffWords('Selam {{first_name}}, hoş geldin', 'Selam {{first_name}}, hoş geldin')).toEqual([{ kind: 'same', text: 'Selam {{first_name}}, hoş geldin' }])
  })

  it('a replaced word is its deletion and its insertion, with the rest kept', () => {
    const parts = diffWords('Selam {{first_name}}, sepetin seni bekliyor', 'Selam {{first_name}}, sepetin seni çağırıyor')
    expect(parts.filter((p) => p.kind === 'del').map((p) => p.text)).toEqual(['bekliyor'])
    expect(parts.filter((p) => p.kind === 'ins').map((p) => p.text)).toEqual(['çağırıyor'])
    expect(parts[0]).toEqual({ kind: 'same', text: 'Selam {{first_name}}, sepetin seni ' })
  })

  it('words added in the middle are insertions only', () => {
    const parts = diffWords('Kaçırma, gece yarısı bitiyor.', 'Kaçırma, bugün gece yarısı bitiyor.')
    expect(parts.some((p) => p.kind === 'del')).toBe(false)
    expect(parts.filter((p) => p.kind === 'ins').map((p) => p.text.trim())).toEqual(['bugün'])
  })

  it('words taken out are deletions only', () => {
    const parts = diffWords('Bugüne özel %30 indirim kodun', 'Bugüne özel indirim kodun')
    expect(parts.some((p) => p.kind === 'ins')).toBe(false)
    expect(parts.filter((p) => p.kind === 'del').map((p) => p.text.trim())).toEqual(['%30'])
  })

  it('a variable is one word, never split at its braces', () => {
    const parts = diffWords('Selam {{first_name}}!', 'Merhaba {{first_name}}!')
    expect(parts.flatMap((p) => (p.kind === 'same' ? [p.text] : []))).toEqual(['{{first_name}}!'])
    expect(after(parts)).toBe('Merhaba {{first_name}}!')
  })

  it('an empty side is all insertion or all deletion', () => {
    expect(diffWords('', 'yeni metin')).toEqual([{ kind: 'ins', text: 'yeni metin' }])
    expect(diffWords('eski metin', '')).toEqual([{ kind: 'del', text: 'eski metin' }])
    expect(diffWords('', '')).toEqual([])
  })

  it('keeps line breaks and spacing, so the two sides can be read back whole', () => {
    const a = 'Merhaba {{first_name}},\n\nsepetine eklediğin ürünleri unutmadık.\n\nKeyifli alışverişler!'
    const b = 'Merhaba {{first_name}},\n\nsepetindeki ürünleri sakladık.\n\nKeyifli alışverişler!'
    const parts = diffWords(a, b)
    expect(before(parts)).toBe(a)
    expect(after(parts)).toBe(b)
  })

  it('merges neighbouring words of one kind into a single run', () => {
    const parts = diffWords('bir iki üç dört', 'bir beş altı dört')
    expect(parts.map((p) => p.kind)).toEqual(['same', 'del', 'ins', 'same'])
    expect(parts[1]?.text).toBe('iki üç ')
    expect(parts[2]?.text).toBe('beş altı ')
  })
})

describe('changedWords', () => {
  it('counts the words inserted or deleted, not the spaces between them', () => {
    expect(changedWords(diffWords('bir iki üç dört', 'bir beş altı dört'))).toBe(4)
    expect(changedWords(diffWords('aynı metin', 'aynı metin'))).toBe(0)
  })
})
