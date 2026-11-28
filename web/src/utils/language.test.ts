import { describe, expect, it } from 'vitest'
import type { LanguageCount } from '@/api'
import { copyChoice, languageName, languageNameOf, splitLine, uncoveredLine } from './language'

const TR: LanguageCount = { language: 'tr', total: 1034, sms: 900, email: 800 }
const EN: LanguageCount = { language: 'en', total: 114, sms: 80, email: 70 }

describe('languageName', () => {
  it('names the two languages the product writes in, and says nothing it does not know for any other code', () => {
    expect(languageName('tr')).toBe('Turkish')
    expect(languageName('en')).toBe('English')
    expect(languageName('de')).toBe('DE')
  })
  it('a missing language is "no language recorded", not a guess', () => {
    expect(languageName(null)).toBe('No language recorded')
    expect(languageName('')).toBe('No language recorded')
  })
  it('the adjective form for a sentence', () => {
    expect(languageNameOf('tr')).toBe('Turkish')
    expect(languageNameOf(null)).toBe('no recorded language')
  })
})

describe('splitLine', () => {
  it('writes the server\'s totals in the order the server gave them', () => {
    expect(splitLine([TR, EN])).toBe('1,034 Turkish · 114 English')
  })
  it('unknown (null) says nothing: no line, not "0 Turkish"', () => {
    expect(splitLine(null)).toBeNull()
  })
  it('an empty split also says nothing', () => {
    expect(splitLine([])).toBeNull()
  })
})

describe('uncoveredLine', () => {
  it('names the uncovered languages and how many people they are, from the server\'s warning counts', () => {
    expect(uncoveredLine([EN])).toBe('English: 114 people')
    expect(uncoveredLine([EN, { language: 'de', total: 1, sms: 1, email: 0 }])).toBe('English: 114 people · DE: 1 person')
  })
  it('nothing uncovered, nothing said', () => {
    expect(uncoveredLine([])).toBeNull()
    expect(uncoveredLine(undefined)).toBeNull()
  })
})

describe('copyChoice', () => {
  const alt = { language: 'en', sms_body: 'Hi {{first_name}}', email_subject: 'Subject', email_body: 'Body' }
  it('a person who speaks the alternate language gets the alternate copy', () => {
    expect(copyChoice('en', 'sms', alt)).toBe('alt')
  })
  it('anyone else gets the main copy', () => {
    expect(copyChoice('tr', 'sms', alt)).toBe('primary')
    expect(copyChoice(null, 'sms', alt)).toBe('primary')
  })
  it('no alternate means the main copy for everybody', () => {
    expect(copyChoice('en', 'sms', null)).toBe('primary')
  })
  it('a channel whose alternate copy is not whole falls back as a whole, like the server', () => {
    expect(copyChoice('en', 'sms', { ...alt, sms_body: '  ' })).toBe('primary')
    expect(copyChoice('en', 'email', { ...alt, email_body: '' })).toBe('primary')
    expect(copyChoice('en', 'email', { ...alt, email_subject: '' })).toBe('primary')
    // the SMS of the same alternate is still whole
    expect(copyChoice('en', 'sms', { ...alt, email_body: '' })).toBe('alt')
  })
})
