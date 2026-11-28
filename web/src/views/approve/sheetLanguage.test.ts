import { describe, expect, it } from 'vitest'
import { checkOf, savedCampaign } from '@/test/composeFixtures'
import { warning } from '@/test/draftFixtures'
import { appInfo } from '@/test/fixtures'
import { altOf, audienceOf, bilingual, EN, monolingual, TR } from '@/test/languageFixtures'
import { sheetRows, type SheetRow } from './sheet'

// D-024 on the sign-off sheet: what the marketer signs says which languages the copy is in, how many people
// speak each, and who would get the main copy instead. The numbers are the server's (the campaign's audience
// and the check's own warning).

const row = (rows: SheetRow[], key: string): SheetRow => {
  const found = rows.find((r) => r.key === key)
  expect(found, `a row "${key}"`).toBeDefined()
  return found!
}
const withCheck = (c = bilingual(), over = {}) => ({ campaign: c, check: checkOf({ audience: c.audience, ...over }), app: appInfo() })

describe('the languages row', () => {
  it('sits between the channels and the variables, and is not there when nothing is known about languages', () => {
    expect(sheetRows(withCheck()).map((r) => r.key)).toEqual(['audience', 'sms', 'email', 'languages', 'variables', 'consent', 'pacing', 'delivery', 'when', 'mode'])
    expect(sheetRows({ campaign: savedCampaign(), check: checkOf(), app: appInfo() }).some((r) => r.key === 'languages')).toBe(false)
  })

  it('names the languages of the copy and how many people speak each, all as the server counted them', () => {
    const r = row(sheetRows(withCheck()), 'languages')
    expect(r.label).toBe('Languages')
    expect(r.main).toBe('Copy in Turkish and English · 1,034 Turkish · 114 English')
    expect(r.small).toBe('Each person is sent the copy in their own language.')
    expect(r.ok).toBe(true)
  })

  it('says who gets the main copy when the audience has a language with no copy, from the server\'s own warning', () => {
    const miss = { ...warning('missing_language_copy', 'x'), languages: [EN] }
    const r = row(sheetRows(withCheck(monolingual(), { warnings: [miss] })), 'languages')
    expect(r.main).toBe('Copy in Turkish only · 1,034 Turkish · 114 English')
    expect(r.small).toBe('English: 114 people get the Turkish copy.')
    // not a failure, and not vouched for either
    expect(r.ok).toBeNull()
  })

  it('with the split unknown (null) it still says which languages the copy is in, and no head-count', () => {
    const r = row(sheetRows(withCheck(bilingual({ audience: audienceOf({ languages: null }) }), { audience: audienceOf({ languages: null }) })), 'languages')
    expect(r.main).toBe('Copy in Turkish and English')
  })

  it('the main language unknown and no alternate: it is "Main copy" and there is nothing to say about languages', () => {
    const none = bilingual({ language: null, alt_copy: null, audience: audienceOf({ languages: null }) })
    expect(sheetRows(withCheck(none, { audience: audienceOf({ languages: null }) })).some((r) => r.key === 'languages')).toBe(false)
  })

  it('a scheduled campaign says the head-counts are an estimate, as the rest of the sheet does', () => {
    const at = { at: '2026-11-29T09:00:00.000Z', now: new Date('2026-11-28T12:00:00Z') }
    const r = row(sheetRows({ ...withCheck(), schedule: at }), 'languages')
    expect(r.main).toBe('Copy in Turkish and English · 1,034 Turkish · 114 English · estimate')
  })

  it('the variables of the alternate copy are listed too', () => {
    const c = bilingual({ sms_body: 'Selam', email_subject: 'Konu', email_body: 'Gövde', alt_copy: altOf() })
    expect(row(sheetRows(withCheck(c)), 'variables').vars).toEqual(['first_name'])
  })

  it('the split in the server\'s order, whatever the order of the languages', () => {
    const c = bilingual({ audience: audienceOf({ languages: [EN, TR] }) })
    expect(row(sheetRows(withCheck(c, { audience: c.audience })), 'languages').main).toBe('Copy in Turkish and English · 114 English · 1,034 Turkish')
  })
})
