import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Campaign } from '@/api'
import { checkOf } from '@/test/composeFixtures'
import { CID, draftBackend, issue, PATH, proposalAnswer, scheduledCampaign, warning } from '@/test/draftFixtures'
import { altOf, audienceOf, bilingual, bilingualProposal, EN, EN_SMS, monolingual, TR } from '@/test/languageFixtures'
import { bodyOf } from '@/test/serve'
import { CHECK_DEBOUNCE_MS, useDraftStore } from './draft'

// D-024 at the draft store: the alternate-language copy is edited, checked, removed, added and reset like the
// main copy, and a PATCH tells "keep" (absent), "clear" (null) and "replace" (an object) apart.

const CHECK = `POST ${PATH}/check`
const PATCH = `PATCH ${PATH}`

beforeEach(() => {
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-28T12:00:00Z'))
})
afterEach(() => vi.useRealTimers())

async function opened(campaign: Campaign, extra: Parameters<typeof draftBackend>[0] = {}) {
  const be = draftBackend({ [`${PATH}/proposal`]: () => proposalAnswer(bilingualProposal()), [CHECK]: () => checkOf({ audience: campaign.audience }), ...extra }, campaign)
  const store = useDraftStore()
  await store.open(CID)
  await flushPromises()
  return { ...be, store }
}
const waitForCheck = () => vi.advanceTimersByTimeAsync(CHECK_DEBOUNCE_MS)
const lastCheck = (be: { served: Parameters<typeof bodyOf>[0] }) => {
  const n = be.served.mock.mock.calls.filter(([u, i]) => String(u).endsWith('/check') && i?.method === 'POST').length
  return bodyOf(be.served, CHECK, n - 1)!
}

describe('opening a bilingual draft', () => {
  it('puts the saved alternate in the editor, and says nothing is changed', async () => {
    const { store } = await opened(bilingual())
    expect(store.alt).toEqual({ present: true, language: 'en', sms_body: altOf().sms_body, email_subject: altOf().email_subject, email_body: altOf().email_body })
    expect(store.dirty).toBe(false)
  })

  it('an unchanged alternate is in the check as it is saved, so what was checked is what is on screen', async () => {
    const be = await opened(bilingual())
    be.store.edit('sms_body', 'Selam')
    await waitForCheck()
    expect(lastCheck(be).alt_copy).toEqual(altOf())
    expect(lastCheck(be)).not.toHaveProperty('language')
  })

  it('a campaign with no alternate has none in the editor', async () => {
    const { store } = await opened(monolingual())
    expect(store.alt.present).toBe(false)
    expect(store.dirty).toBe(false)
  })
})

describe('editing the alternate', () => {
  it('a keystroke in an alternate field is checked after the debounce with the whole alternate as an object', async () => {
    const be = await opened(bilingual())
    be.store.edit('alt_sms_body', 'Hi {{first_name}}!')
    expect(be.store.dirty).toBe(true)
    expect(be.store.checkState).toBe('pending')
    await waitForCheck()
    expect(lastCheck(be).alt_copy).toEqual(altOf({ sms_body: 'Hi {{first_name}}!' }))
    expect(be.store.fresh).toBe(true)
  })

  it('a save replaces the alternate with an object, sends no main-copy fields that did not change, and takes the server\'s version', async () => {
    const be = await opened(bilingual())
    be.store.edit('alt_email_subject', 'New subject {{first_name}}')
    expect(await be.store.save()).toBe(true)
    const body = bodyOf(be.served, PATCH)!
    expect(body.alt_copy).toEqual(altOf({ email_subject: 'New subject {{first_name}}' }))
    expect(body).not.toHaveProperty('sms_body')
    expect(body).not.toHaveProperty('language')
    expect(body.version).toBe(2)
    expect(be.store.dirty).toBe(false)
    expect(be.store.campaign?.alt_copy?.email_subject).toBe('New subject {{first_name}}')
  })

  it('a save of the main copy alone leaves the alternate out of the body (absent), so it is kept', async () => {
    const be = await opened(bilingual())
    be.store.edit('sms_body', 'Selam {{first_name}}')
    await be.store.save()
    expect(bodyOf(be.served, PATCH)).not.toHaveProperty('alt_copy')
  })

  it('the alternate is edited back to what is saved: nothing to save', async () => {
    const { store } = await opened(bilingual())
    store.edit('alt_sms_body', 'x')
    expect(store.dirty).toBe(true)
    store.edit('alt_sms_body', altOf().sms_body)
    expect(store.dirty).toBe(false)
  })

  it('a locked draft (scheduled) takes no edit of the alternate', async () => {
    const { store } = await opened(scheduledCampaign({ language: 'tr', alt_copy: altOf() }))
    store.edit('alt_sms_body', 'x')
    store.removeAlt()
    expect(store.alt.sms_body).toBe(altOf().sms_body)
    expect(store.alt.present).toBe(true)
  })
})

describe('removing the alternate', () => {
  it('is an edit of the page: checked with alt_copy null, and nothing is saved until Save', async () => {
    const be = await opened(bilingual(), {})
    be.store.removeAlt()
    expect(be.store.alt.present).toBe(false)
    expect(be.store.dirty).toBe(true)
    await waitForCheck()
    const body = lastCheck(be)
    expect(body).toHaveProperty('alt_copy', null)
    expect(be.served.asked.some((a) => a.startsWith('PATCH'))).toBe(false)
  })

  it('Save sends alt_copy null (clear), not an empty object and not absent', async () => {
    const be = await opened(bilingual())
    be.store.removeAlt()
    await be.store.save()
    const body = bodyOf(be.served, PATCH)!
    expect(body).toHaveProperty('alt_copy', null)
    expect(be.store.campaign?.alt_copy).toBeNull()
    expect(be.store.dirty).toBe(false)
    expect(be.store.alt.present).toBe(false)
  })

  it('who falls back is the server\'s own warning, read from the check of the page', async () => {
    const miss = { ...warning('missing_language_copy', 'Customers who speak en have no copy in their language and will get the main copy.'), languages: [EN] }
    const be = await opened(bilingual(), { [CHECK]: (_u, init) => checkOf({ audience: audienceOf(), warnings: JSON.parse(String(init?.body)).alt_copy === null ? [miss] : [] }) })
    expect(be.store.uncovered).toEqual([])
    be.store.removeAlt()
    await waitForCheck()
    await flushPromises()
    expect(be.store.uncovered).toEqual([EN])
  })

  it('can be undone by adding it back: the text that was there returns', async () => {
    const { store } = await opened(bilingual())
    store.removeAlt()
    store.addAlt()
    expect(store.alt).toMatchObject({ present: true, sms_body: altOf().sms_body })
    expect(store.dirty).toBe(false)
  })
})

describe('adding an alternate', () => {
  it('is offered only for a language the audience has, that is not the main one, and only while there is none', async () => {
    expect((await opened(monolingual())).store.addableLanguage).toBe('en')
    setActivePinia(createPinia())
    expect((await opened(bilingual())).store.addableLanguage).toBeNull()
    setActivePinia(createPinia())
    // the audience's split is unknown (null): not a guess
    expect((await opened(monolingual({ audience: audienceOf({ languages: null }) }))).store.addableLanguage).toBeNull()
    setActivePinia(createPinia())
    // nobody who speaks English can be reached on the channels the copy is for
    expect((await opened(monolingual({ audience: audienceOf({ languages: [TR, { ...EN, sms: 0, email: 0 }] }) }))).store.addableLanguage).toBeNull()
    setActivePinia(createPinia())
    // the main copy is English: the other language is Turkish
    expect((await opened(monolingual({ language: 'en' }))).store.addableLanguage).toBe('tr')
    setActivePinia(createPinia())
    // the main language is unknown: either of the two the audience speaks could be the alternate; the larger is not offered blindly
    expect((await opened(monolingual({ language: null }))).store.addableLanguage).toBeNull()
  })

  it('opens empty editors in that language; blank is not a change, so nothing is saved or sent in the check', async () => {
    const be = await opened(monolingual())
    be.store.addAlt()
    expect(be.store.alt).toEqual({ present: true, language: 'en', sms_body: '', email_subject: '', email_body: '' })
    expect(be.store.dirty).toBe(false)
    be.store.edit('sms_body', 'Selam {{first_name}}')
    await waitForCheck()
    expect(lastCheck(be)).toHaveProperty('alt_copy', null)
    await be.store.save()
    expect(bodyOf(be.served, PATCH)).not.toHaveProperty('alt_copy')
  })

  it('the first words typed make it a change, sent as the whole object with its language', async () => {
    const be = await opened(monolingual())
    be.store.addAlt()
    be.store.edit('alt_sms_body', EN_SMS)
    expect(be.store.dirty).toBe(true)
    await waitForCheck()
    expect(lastCheck(be).alt_copy).toEqual({ language: 'en', sms_body: EN_SMS, email_subject: '', email_body: '' })
    await be.store.save()
    expect(bodyOf(be.served, PATCH)!.alt_copy).toEqual({ language: 'en', sms_body: EN_SMS, email_subject: '', email_body: '' })
  })
})

describe('Claude\'s draft and the diff', () => {
  it('knows when only the alternate differs from the proposal', async () => {
    const be = await opened(bilingual())
    expect(be.store.differsFromProposal).toBe(false)
    be.store.edit('alt_sms_body', 'Hello {{first_name}}')
    expect(be.store.differsFromProposal).toBe(true)
  })

  it('the diff covers the alternate fields, word by word', async () => {
    const be = await opened(bilingual())
    be.store.edit('alt_sms_body', EN_SMS + ' Hurry!')
    expect(be.store.altDiffs?.sms_body.some((p) => p.kind === 'ins' && p.text.includes('Hurry'))).toBe(true)
    expect(be.store.altDiffs?.email_subject.every((p) => p.kind === 'same')).toBe(true)
  })

  it('Reset restores both languages', async () => {
    const be = await opened(bilingual())
    be.store.edit('sms_body', 'x')
    be.store.edit('alt_sms_body', 'y')
    be.store.edit('alt_email_body', 'z')
    be.store.resetToProposal()
    expect(be.store.working.sms_body).toBe(be.store.proposal!.sms_body)
    expect(be.store.alt).toEqual({ present: true, language: 'en', sms_body: EN_SMS, email_subject: altOf().email_subject, email_body: altOf().email_body })
    expect(be.store.differsFromProposal).toBe(false)
  })

  it('Reset after the alternate was removed brings it back', async () => {
    const be = await opened(bilingual())
    be.store.removeAlt()
    expect(be.store.differsFromProposal).toBe(true)
    be.store.resetToProposal()
    expect(be.store.alt.present).toBe(true)
    expect(be.store.differsFromProposal).toBe(false)
  })

  it('Reset when Claude wrote no alternate takes the one the marketer added away', async () => {
    const be = await opened(monolingual(), { [`${PATH}/proposal`]: () => proposalAnswer(bilingualProposal({ alt_language: null, alt_sms_body: null, alt_email_subject: null, alt_email_body: null })) })
    be.store.addAlt()
    be.store.edit('alt_sms_body', 'Hello')
    expect(be.store.differsFromProposal).toBe(true)
    be.store.resetToProposal()
    expect(be.store.alt.present).toBe(false)
    expect(be.store.differsFromProposal).toBe(false)
  })
})

describe('the way on', () => {
  it('an issue on an alternate field shuts it, like one on the main copy', async () => {
    const tooLong = issue('alt_sms_body', 'too_long_worst_case', 'alt sms body could reach 163 characters for the recipients with the longest values, over the limit of 160')
    const be = await opened(bilingual(), { [CHECK]: () => checkOf({ ok: false, issues: [tooLong], audience: audienceOf() }) })
    be.store.edit('alt_sms_body', EN_SMS + 'x')
    await waitForCheck()
    await flushPromises()
    expect(be.store.issues).toEqual([tooLong])
    expect(be.store.canContinue).toBe(false)
  })

  it('a language the audience speaks without copy is a warning, which does not shut it', async () => {
    const miss = { ...warning('missing_language_copy', 'Customers who speak en have no copy in their language and will get the main copy.'), languages: [EN] }
    const be = await opened(monolingual(), { [CHECK]: () => checkOf({ warnings: [miss], audience: audienceOf() }) })
    expect(be.store.canContinue).toBe(true)
    expect(be.store.uncovered).toEqual([EN])
  })

  it('unsaved alternate edits shut it: save first', async () => {
    const be = await opened(bilingual())
    be.store.edit('alt_sms_body', 'x')
    await waitForCheck()
    await flushPromises()
    expect(be.store.canContinue).toBe(false)
    await be.store.save()
    await flushPromises()
    expect(be.store.canContinue).toBe(true)
  })
})
