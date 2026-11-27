import { describe, expect, it } from 'vitest'
import { KNOWN_VARIABLES, renderTemplate, segments, wrapWords } from './template'

describe('template segments (FE2b rows 1 and 4)', () => {
  it('knows the one variable the server allows today', () => {
    expect([...KNOWN_VARIABLES]).toEqual(['first_name'])
  })

  it('splits text and variables, with optional spaces inside the braces', () => {
    expect(segments('Selam {{first_name}}, ve {{ first_name }}!')).toEqual([
      { kind: 'text', text: 'Selam ' },
      { kind: 'var', name: 'first_name' },
      { kind: 'text', text: ', ve ' },
      { kind: 'var', name: 'first_name' },
      { kind: 'text', text: '!' },
    ])
  })

  it('carries the value a variable renders to, when it has one', () => {
    expect(segments('{{first_name}}', { first_name: 'Elif' })).toEqual([{ kind: 'var', name: 'first_name', value: 'Elif' }])
  })

  it('a blank value is no value, as on the server', () => {
    expect(segments('{{first_name}}', { first_name: '   ' })).toEqual([{ kind: 'var', name: 'first_name' }])
  })

  it('flags a variable the allow-list does not have, keeping what was typed', () => {
    expect(segments('Selam {{last_name}}')).toEqual([
      { kind: 'text', text: 'Selam ' },
      { kind: 'unknown', name: 'last_name', raw: '{{last_name}}' },
    ])
    expect(segments('{{ first name }}')).toEqual([{ kind: 'unknown', name: 'first name', raw: '{{ first name }}' }])
  })

  it('a single brace is ordinary text, and an empty string has no segments', () => {
    expect(segments('a { b } c')).toEqual([{ kind: 'text', text: 'a { b } c' }])
    expect(segments('')).toEqual([])
  })

  it('does not run the value as a template (no injection of another variable)', () => {
    expect(segments('{{first_name}}', { first_name: '{{last_name}}' })).toEqual([{ kind: 'var', name: 'first_name', value: '{{last_name}}' }])
  })
})

describe('renderTemplate (FE2b row 1)', () => {
  it('substitutes known variables that have a value', () => {
    expect(renderTemplate('Selam {{first_name}}!', { first_name: 'Elif' })).toBe('Selam Elif!')
  })

  it('leaves a variable with no value, or an unknown one, as the token', () => {
    expect(renderTemplate('Selam {{first_name}} {{last_name}}')).toBe('Selam {{first_name}} {{last_name}}')
  })

  it('normalises to NFC like the server', () => {
    expect(renderTemplate('{{first_name}}', { first_name: 'Gül' })).toBe('Gül')
  })
})

// The approved mock's wrap (docs/design/final/app-compose.html), word for word.
function mockWrap(text: string, width: number): string[] {
  const words = text.split(' ')
  const lines: string[] = []
  let line = ''
  words.forEach((w) => {
    const next = line ? line + ' ' + w : w
    if (line && next.length > width) {
      lines.push(line)
      line = w
    } else line = next
  })
  if (line) lines.push(line)
  return lines
}

describe('wrapWords: the rows of a replayed tape (FE2c row 2)', () => {
  it.each([
    'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.',
    '{{first_name}}, sepetin seni bekliyor: %30 indirim içeride',
    'kısa',
    'bir iki üç dört beş altı yedi sekiz dokuz on on bir on iki on üç',
  ])('breaks at spaces exactly as the mock does: %s', (text) => {
    const lines = wrapWords(text, 30)
    expect(lines).toEqual(mockWrap(text, 30))
    expect(lines.join(' ')).toBe(text)
  })

  it('never makes a line longer than the width, unless one word is', () => {
    for (const line of wrapWords('aaa bbb ccc ddd eee fff ggg hhh iii jjj kkk', 10)) expect(line.length).toBeLessThanOrEqual(10)
    expect(wrapWords('x supercalifragilistic y', 10)).toEqual(['x', 'supercalifragilistic', 'y'])
  })

  it('the width is 30 unless given', () => {
    expect(wrapWords('a'.repeat(20) + ' ' + 'b'.repeat(20))).toEqual(['a'.repeat(20), 'b'.repeat(20)])
  })

  it('keeps the paragraphs of a body: a blank line stays a blank row', () => {
    expect(wrapWords('Merhaba,\n\nsepetin seni bekliyor', 30)).toEqual(['Merhaba,', '', 'sepetin seni bekliyor'])
  })

  it('nothing is no rows', () => {
    expect(wrapWords('')).toEqual([])
  })
})
