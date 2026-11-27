import { describe, expect, it } from 'vitest'
import { KNOWN_VARIABLES, renderTemplate, segments } from './template'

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
