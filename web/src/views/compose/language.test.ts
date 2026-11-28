import { describe, expect, it } from 'vitest'
import type { ComposeEvent } from '@/api'
import { newRun, reduceRun, type RunView } from '@/stores/composeRun'
import { checkOf, ev, savedCampaign } from '@/test/composeFixtures'
import { altOf, audienceOf, bilingual, EN, EN_BODY, EN_SMS, EN_SUBJECT, LANGUAGES } from '@/test/languageFixtures'
import { issueText, repairNote } from './issues'
import { fromProposal, fromSaved, warningTitle } from './proposal'
import { tapesOf } from './tapes'

// D-024 in the compose screen's pure parts: the alternate copy streams into its own tapes, the language split
// travels with the proposal, and the two repairs that are about languages read in plain words.

const play = (events: ComposeEvent[]): RunView => events.reduce(reduceRun, newRun('brief', 'x', 0))
const altProposal = (over = {}) =>
  ev.proposal({ alt_language: 'en', alt_sms_body: EN_SMS, alt_email_subject: EN_SUBJECT, alt_email_body: EN_BODY, count: { ...ev.proposal().count, languages: LANGUAGES }, ...over })

describe('the stream carries the alternate copy', () => {
  it('keeps the three alternate fields as drafts, each in its own slot, beside the main ones', () => {
    const run = play([ev.run(), ev.draft('sms_body', 'Selam'), ev.draft('alt_sms_body', 'Hi'), ev.draft('alt_email_subject', 'Sub'), ev.draft('alt_email_body', 'Bo')])
    expect(run.drafts.sms_body?.text).toBe('Selam')
    expect(run.drafts.alt_sms_body?.text).toBe('Hi')
    expect(run.drafts.alt_email_subject?.text).toBe('Sub')
    expect(run.drafts.alt_email_body?.text).toBe('Bo')
  })

  it('a field the page does not know is still ignored', () => {
    const run = play([ev.draft('nonsense', 'x')])
    expect(run.drafts).toEqual({})
  })
})

describe('tapesOf: the alternate prints after the main copy', () => {
  it('while the run streams, the alternate tapes show what has been written so far, not final', () => {
    const t = tapesOf(play([ev.draft('sms_body', 'Selam {{first_name}}'), ev.draft('alt_sms_body', 'Hi {{first')]), null)
    expect(t.altSms).toEqual({ text: 'Hi {{first', final: false, rejected: false })
    expect(t.altSubject.text).toBe('')
    expect(t.sms.text).toBe('Selam {{first_name}}')
  })

  it('an alternate that a failed validation turned down is marked rejected, like the main copy', () => {
    const run = play([ev.draft('alt_sms_body', 'too long'), ev.validation(false, 1, [{ field: 'alt_sms_body', code: 'too_long_worst_case', message: 'alt_sms_body is 171 characters; the limit is 160' }])])
    expect(tapesOf(run, null).altSms.rejected).toBe(true)
  })

  it('the proposal is the final text of the alternate, with its language', () => {
    const run = play([ev.draft('alt_sms_body', 'partial'), ev.validation(true, 0), altProposal(), ev.done('proposed')])
    const t = tapesOf(run, fromProposal(run.proposal!))
    expect(t.altSms).toEqual({ text: EN_SMS, final: true, rejected: false })
    expect(t.altSubject.text).toBe(EN_SUBJECT)
    expect(t.altBody.text).toBe(EN_BODY)
    expect(t.altLanguage).toBe('en')
  })

  it('no alternate in the proposal: empty, final tapes and no language', () => {
    const run = play([ev.proposal(), ev.done('proposed')])
    const t = tapesOf(run, fromProposal(run.proposal!))
    expect(t.altSms).toEqual({ text: '', final: true, rejected: false })
    expect(t.altLanguage).toBeNull()
  })

  it('a stopped run shows the draft as it stood: the saved alternate', () => {
    const view = fromSaved(bilingual(), checkOf({ audience: audienceOf() }))!
    const t = tapesOf(play([ev.run(), ev.done('canceled')]), view)
    expect(t.altSms.text).toBe(EN_SMS)
    expect(t.altLanguage).toBe('en')
  })

  it('while a refinement writes, the alternate of the draft before it stays on the tape it has not reached', () => {
    const view = fromSaved(bilingual(), checkOf({ audience: audienceOf() }))!
    const t = tapesOf(play([ev.run(), ev.draft('sms_body', 'yeni')]), view)
    expect(t.altSms.text).toBe(EN_SMS)
    expect(t.altSms.final).toBe(true)
  })
})

describe('the view of a proposal and of a saved draft', () => {
  it('the proposal carries the audience\'s language split and its alternate, as the server counted and wrote them', () => {
    const view = fromProposal(altProposal())
    expect(view.count.languages).toEqual(LANGUAGES)
    expect(view.altLanguage).toBe('en')
    expect(view.altCopy).toEqual({ sms_body: EN_SMS, email_subject: EN_SUBJECT, email_body: EN_BODY })
  })

  it('a proposal with no alternate has none, and an unknown split stays unknown', () => {
    const view = fromProposal(ev.proposal({ count: { ...ev.proposal().count, languages: null } }))
    expect(view.altLanguage).toBeNull()
    expect(view.altCopy).toBeNull()
    expect(view.count.languages).toBeNull()
  })

  it('a saved draft reads the language and the alternate from the campaign, and the split from the check, else the campaign', () => {
    const view = fromSaved(bilingual(), checkOf({ audience: audienceOf({ languages: [EN] }) }))!
    expect(view.language).toBe('tr')
    expect(view.altLanguage).toBe('en')
    expect(view.altCopy).toEqual({ sms_body: altOf().sms_body, email_subject: altOf().email_subject, email_body: altOf().email_body })
    expect(view.count.languages).toEqual([EN])
    expect(fromSaved(bilingual(), null)!.count.languages).toEqual(LANGUAGES)
  })

  it('a saved draft with no alternate and an unknown split says neither', () => {
    const view = fromSaved(savedCampaign(), checkOf())!
    expect(view.altLanguage).toBeNull()
    expect(view.count.languages).toBeNull()
  })
})

describe('the repairs that are about languages', () => {
  const missing = { field: 'alt_language', code: 'missing_language_copy', message: 'the audience has consented customers whose language no copy covers: "en" (114 consented customers). Set alt_language to that language and write alt_sms_body...' }
  const primary = { field: 'language', code: 'primary_language', message: 'the copy languages follow the audience, not the brief: the consented customers speak "tr". Write the main copy in "tr" and set language to "tr"' }

  it('a missing language is said as what it means for people, not as a field name for Claude', () => {
    expect(issueText(missing)).toBe('Copy: some of the audience speak a language the copy did not cover')
  })

  it('a main copy in the wrong language is said in plain words too', () => {
    expect(issueText(primary)).toBe('Copy: the main copy was not in the language most of the audience speaks')
  })

  it('both read in the note under the slip, with the repair count', () => {
    expect(repairNote({ repair: 1, issues: [missing] }, 'Claude')).toBe("Draft 1 didn't pass: Copy: some of the audience speak a language the copy did not cover. Claude is repairing it (1 of 2).")
  })

  it('a problem in an alternate field is named as the alternate, in words', () => {
    const tooLong = { field: 'alt_sms_body', code: 'too_long_worst_case', message: 'alt_sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160' }
    expect(issueText(tooLong)).toBe('Alternate SMS 171/160 for the longest first name (9 letters)')
    expect(issueText({ field: 'alt_email_subject', code: 'unknown_variable', message: 'alt_email_subject: unknown variable {{city}}' })).toBe('Alternate email subject: unknown variable {{city}}')
  })

  it('the warning of a language with no copy has a heading', () => {
    expect(warningTitle('missing_language_copy')).toBe('Some people get the main copy')
  })
})
