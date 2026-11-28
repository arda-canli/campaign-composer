import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { Campaign } from '@/api'
import { useSessionStore } from '@/stores/session'
import { checkOf, customer, sampleOf } from '@/test/composeFixtures'
import { CID, draftBackend, issue, NO_PROPOSAL, PATH, proposalAnswer, warning, type DraftBackend } from '@/test/draftFixtures'
import { altOf, audienceOf, bilingual, bilingualProposal, EN, EN_SMS, monolingual } from '@/test/languageFixtures'
import { appInfo } from '@/test/fixtures'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { bodyOf } from '@/test/serve'
import Review from './Review.vue'

// D-024 on the review screen: the alternate copy beside the main copy, the preview in each person's own
// language, and the way on. Fetch is an in-memory backend, the clock is the test's, motion is reduced.

const env = useFrameClock()
const CHECK = `POST ${PATH}/check`
const PATCH = `PATCH ${PATH}`
let mounted: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-28T12:00:00Z'))
  setReduced(true)
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.restoreAllMocks()
})

const ALEX = customer({ first_name: 'Alex', last_initial: 'M', language: 'en', email: 'a***@example.com' })
const ELIF = customer({ language: 'tr' })
const NOBODY = customer({ first_name: 'Sam', last_initial: 'Q', language: null, email: 's***@example.com' })
const SAMPLE = sampleOf([ELIF, ALEX, NOBODY])

async function open(campaign: Campaign, backend: Parameters<typeof draftBackend>[0] = {}, path = `/app/c/${CID}/review`): Promise<{ w: VueWrapper } & DraftBackend> {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSessionStore(pinia).user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-29T09:00:00Z' }
  const be = draftBackend(
    {
      '/v1/app': () => appInfo({ llm: { mode: 'anthropic', model: 'claude-opus-5-5' } }),
      [CHECK]: () => checkOf({ audience: campaign.audience }),
      [`${PATH}/sample`]: () => SAMPLE,
      [`${PATH}/proposal`]: () => proposalAnswer(bilingualProposal()),
      ...backend,
    },
    campaign,
  )
  const Page = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Page },
      { path: '/app/c/:id/compose', name: 'compose', component: Page },
      { path: '/app/c/:id/review', name: 'review', component: Review },
      { path: '/app/c/:id/approve', name: 'approve', component: Page },
      { path: '/app/c/:id/live', name: 'live', component: Page },
      { path: '/app/c/:id/report', name: 'report', component: Page },
    ],
  })
  void router.push(path)
  await router.isReady()
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { ...be, w: mounted }
}
async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}
async function afterCheck() {
  await vi.advanceTimersByTimeAsync(300)
  await settle()
}
const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
function find(w: VueWrapper, selector: string) {
  const found = w.find(selector)
  expect(found.exists(), `a ${selector} on the screen`).toBe(true)
  return found
}
const hook = (w: VueWrapper, name: string) => find(w, `[data-rv="${name}"]`)
const has = (w: VueWrapper, name: string) => w.find(`[data-rv="${name}"]`).exists()
const textOf = (w: VueWrapper, name: string) => squash(hook(w, name).text())
const area = (w: VueWrapper, id: string) => find(w, `#${id}`).element as HTMLTextAreaElement
const typeAndCheck = async (w: VueWrapper, id: string, text: string) => {
  await find(w, `#${id}`).setValue(text)
  await afterCheck()
}
const press = async (w: VueWrapper, name: string) => {
  await hook(w, name).trigger('click')
  await settle()
}
const choose = async (w: VueWrapper, i: number) => {
  await hook(w, 'preview-as').findAll('button')[i]!.trigger('click')
  await settle()
}
const checkBody = (be: DraftBackend, n: number) => bodyOf(be.served, CHECK, n)!
const lastCheckBody = (be: DraftBackend) => checkBody(be, be.served.asked.filter((a) => a === CHECK).length - 1)
const miss = { ...warning('missing_language_copy', 'Customers who speak en have no copy in their language and will get the main copy.'), languages: [EN] }

describe('the alternate copy in the editors', () => {
  it('shows the saved alternate in its own section, named by its language, with how many people it is for (the server\'s count)', async () => {
    const { w } = await open(bilingual())
    expect(textOf(w, 'alt-title')).toBe('English copy')
    expect(textOf(w, 'alt-reach')).toBe('114 people speak English · 100 reached by SMS · 90 by email')
    expect(area(w, 'alt-sms-body').value).toBe(EN_SMS)
    expect(area(w, 'alt-email-subject').value).toBe(altOf().email_subject)
    expect(area(w, 'alt-email-body').value).toBe(altOf().email_body)
    expect(has(w, 'alt-sms-edited')).toBe(false)
  })

  it('says nothing about people it was not told: with the split unknown (null) there is no head-count, only the copy', async () => {
    const { w } = await open(bilingual({ audience: audienceOf({ languages: null }) }))
    expect(textOf(w, 'alt-title')).toBe('English copy')
    expect(has(w, 'alt-reach')).toBe(false)
  })

  it('editing it is checked again after the debounce, per field, with the whole alternate in the request', async () => {
    const be = await open(bilingual())
    await find(be.w, '#alt-sms-body').setValue('Hi {{first_name}}!')
    expect(textOf(be.w, 'alt-sms-edited')).toBe('edited · checking…')
    expect(textOf(be.w, 'verdict')).toBe('Checking…')
    await afterCheck()
    expect(textOf(be.w, 'alt-sms-edited')).toBe('edited · re-checked')
    expect(lastCheckBody(be).alt_copy).toEqual(altOf({ sms_body: 'Hi {{first_name}}!' }))
  })

  it('the server\'s sentence about an alternate field is under that field, and the other fields are untouched', async () => {
    const tooLong = issue('alt_sms_body', 'too_long_worst_case', 'alt sms body could reach 163 characters for the recipients with the longest values, over the limit of 160')
    const unknown = issue('alt_email_body', 'unknown_variable', 'unknown variable {{city}} (known: first_name)')
    const be = await open(bilingual(), { [CHECK]: () => checkOf({ ok: false, issues: [tooLong, unknown], audience: audienceOf() }) })
    expect(squash(find(be.w, '#alt-sms-body-err').text())).toBe(tooLong.message)
    expect(squash(find(be.w, '#alt-email-body-err').text())).toBe(unknown.message)
    expect(find(be.w, '#alt-sms-body').attributes('aria-invalid')).toBe('true')
    expect(be.w.find('#alt-email-subject-err').exists()).toBe(false)
    expect(be.w.find('#sms-body-err').exists()).toBe(false)
    expect(textOf(be.w, 'verdict')).toBe('Fix 2 problems to continue')
    expect(hook(be.w, 'continue').attributes('aria-disabled')).toBe('true')
  })

  it('a problem with the alternate\'s language is said in the section head, not lost in the page', async () => {
    const bad = issue('alt_language', 'invalid', 'alt language must be "tr" or "en"')
    const be = await open(bilingual(), { [CHECK]: () => checkOf({ ok: false, issues: [bad], audience: audienceOf() }) })
    expect(squash(hook(be.w, 'alt-language-err').text())).toBe(bad.message)
    expect(has(be.w, 'other-issues')).toBe(false)
  })

  it('shows what changed since Claude\'s draft for the alternate too', async () => {
    const be = await open(bilingual())
    expect(textOf(be.w, 'diff-alt_sms_body')).toBe("Same as Claude's draft.")
    await typeAndCheck(be.w, 'alt-sms-body', EN_SMS + ' Hurry!')
    expect(hook(be.w, 'diff-alt_sms_body').find('ins').text()).toContain('Hurry!')
  })

  it('counts the English SMS for an English person in the sample, and leaves the length verdict to the server', async () => {
    const be = await open(bilingual())
    expect(textOf(be.w, 'alt-sms-chars')).toBe(`${EN_SMS.replace('{{first_name}}', 'Alex').length} characters for Alex`)
    expect(textOf(be.w, 'alt-sms-verdict')).toBe('Within the limit for the longest first name · checked by the server')
    await find(be.w, '#alt-sms-body').setValue('Hi')
    expect(textOf(be.w, 'alt-sms-verdict')).toBe('Checking…')
  })

  it('the verdict names the problem when the server found one on that field', async () => {
    const tooLong = issue('alt_sms_body', 'too_long_worst_case', 'alt sms body could reach 163 characters, over the limit of 160')
    const be = await open(bilingual(), { [CHECK]: () => checkOf({ ok: false, issues: [tooLong], audience: audienceOf() }) })
    expect(textOf(be.w, 'alt-sms-verdict')).toBe('Over the limit: see the message above')
  })
})

describe('arriving from a failed draft', () => {
  it('?focus=alt_sms_body puts the cursor in the alternate SMS', async () => {
    const be = await open(bilingual(), {}, `/app/c/${CID}/review?focus=alt_sms_body`)
    expect(document.activeElement).toBe(area(be.w, 'alt-sms-body'))
  })
})

describe('removing and adding the alternate', () => {
  it('Remove the English copy is checked at once, shows who falls back from the server\'s own warning, and saves alt_copy null', async () => {
    const be = await open(bilingual(), { [CHECK]: (_u, init) => checkOf({ audience: audienceOf(), warnings: JSON.parse(String(init?.body)).alt_copy === null ? [miss] : [] }) })
    expect(textOf(be.w, 'alt-remove')).toBe('Remove the English copy')
    expect(has(be.w, 'notes')).toBe(false)
    await press(be.w, 'alt-remove')
    expect(has(be.w, 'alt-title')).toBe(false)
    await afterCheck()
    expect(lastCheckBody(be)).toHaveProperty('alt_copy', null)
    const notes = textOf(be.w, 'notes')
    expect(notes).toContain('Some people get the main copy')
    expect(notes).toContain('English: 114 people')
    expect(textOf(be.w, 'verdict')).toBe('Save your changes to continue')

    await press(be.w, 'save')
    expect(bodyOf(be.served, PATCH)).toHaveProperty('alt_copy', null)
    // Saved; a warning is only a warning: the way on is open.
    expect(hook(be.w, 'continue').attributes('aria-disabled')).toBeUndefined()
    expect(textOf(be.w, 'verdict')).toBe('All checks pass')
  })

  it('an alternate is offered for the audience\'s other language when there is none, and opens empty editors', async () => {
    const be = await open(monolingual())
    expect(has(be.w, 'alt-title')).toBe(false)
    expect(textOf(be.w, 'alt-add')).toBe('Add English copy')
    expect(textOf(be.w, 'alt-offer')).toContain('114 people speak English')
    await press(be.w, 'alt-add')
    expect(has(be.w, 'alt-add')).toBe(false)
    expect(area(be.w, 'alt-sms-body').value).toBe('')
    // Nothing is changed by opening it: blank copy is none.
    expect(textOf(be.w, 'verdict')).toBe('All checks pass')
    await typeAndCheck(be.w, 'alt-sms-body', 'Hello {{first_name}}')
    expect(textOf(be.w, 'verdict')).toBe('Save your changes to continue')
    await press(be.w, 'save')
    expect(bodyOf(be.served, PATCH)!.alt_copy).toEqual({ language: 'en', sms_body: 'Hello {{first_name}}', email_subject: '', email_body: '' })
  })

  it('no offer when the audience\'s languages are unknown, or nobody of the other language can be reached', async () => {
    expect(has((await open(monolingual({ audience: audienceOf({ languages: null }) }))).w, 'alt-add')).toBe(false)
    mounted?.unmount()
    setActivePinia(createPinia())
    expect(has((await open(monolingual({ audience: audienceOf({ languages: [{ language: 'tr', total: 1284, sms: 1000, email: 890 }] }) }))).w, 'alt-add')).toBe(false)
  })

  it('a draft Claude holds has neither: Remove is off and Add is not offered', async () => {
    const be = await open(bilingual({ composing: true }))
    expect(hook(be.w, 'alt-remove').attributes('disabled')).toBeDefined()
    expect(area(be.w, 'alt-sms-body').disabled).toBe(true)
    mounted?.unmount()
    setActivePinia(createPinia())
    expect(has((await open(monolingual({ composing: true }))).w, 'alt-add')).toBe(false)
  })
})

describe('Reset to Claude\'s draft', () => {
  it('is available when only the alternate differs, and brings back both languages', async () => {
    const be = await open(bilingual())
    expect(hook(be.w, 'reset').attributes('aria-disabled')).toBe('true')
    await typeAndCheck(be.w, 'alt-sms-body', 'changed')
    await typeAndCheck(be.w, 'sms-body', 'değişti')
    expect(hook(be.w, 'reset').attributes('aria-disabled')).toBeUndefined()
    await press(be.w, 'reset')
    expect(area(be.w, 'alt-sms-body').value).toBe(EN_SMS)
    expect(area(be.w, 'sms-body').value).toBe(bilingualProposal().sms_body)
  })

  it('brings an alternate that was removed back', async () => {
    const be = await open(bilingual())
    await press(be.w, 'alt-remove')
    await press(be.w, 'reset')
    expect(area(be.w, 'alt-sms-body').value).toBe(EN_SMS)
  })
})

describe('the preview, in each person\'s own language', () => {
  it('lists each person with their language, and a person with none recorded without one', async () => {
    const { w } = await open(bilingual())
    expect(hook(w, 'preview-as').findAll('button').map((b) => squash(b.text()))).toEqual(['Elif K. · TR', 'Alex M. · EN', 'Sam Q.'])
  })

  it('a Turkish person sees the main copy, tagged with its language', async () => {
    const { w } = await open(bilingual())
    expect(squash(hook(w, 'phone').get('.dp-bubble').text())).toContain('sepetindeki')
    expect(textOf(w, 'copy-tag-sms')).toBe('Turkish copy')
    expect(textOf(w, 'copy-tag-email')).toBe('Turkish copy')
  })

  it('an English person sees the alternate, as typed, on the phone and in the inbox', async () => {
    const be = await open(bilingual())
    await choose(be.w, 1)
    expect(squash(hook(be.w, 'phone').get('.dp-bubble').text())).toBe(EN_SMS.replace('{{first_name}}', 'Alex'))
    expect(squash(hook(be.w, 'mail').get('.dp-mail__subject').text())).toBe(altOf().email_subject.replace('{{first_name}}', 'Alex'))
    expect(textOf(be.w, 'copy-tag-sms')).toBe('English copy')
    // what is being typed shows at once
    await find(be.w, '#alt-sms-body').setValue('Dear {{first_name}}')
    expect(squash(hook(be.w, 'phone').get('.dp-bubble').text())).toBe('Dear Alex')
  })

  it('an English person with no English copy gets the main copy, and the tag says it is a fallback', async () => {
    const be = await open(monolingual())
    await choose(be.w, 1)
    expect(squash(hook(be.w, 'phone').get('.dp-bubble').text())).toContain('Alex')
    expect(squash(hook(be.w, 'phone').get('.dp-bubble').text())).toContain('sepetindeki')
    expect(textOf(be.w, 'copy-tag-sms')).toBe('Turkish copy · no English copy for Alex')
    expect(hook(be.w, 'copy-tag-sms').classes()).toContain('is-fallback')
  })

  it('half an English email falls back as a whole: the phone is English, the inbox is Turkish', async () => {
    const be = await open(bilingual({ alt_copy: altOf({ email_body: '' }) }))
    await choose(be.w, 1)
    expect(textOf(be.w, 'copy-tag-sms')).toBe('English copy')
    expect(textOf(be.w, 'copy-tag-email')).toBe('Turkish copy · no English copy for Alex')
    expect(squash(hook(be.w, 'mail').get('.dp-mail__subject').text())).toContain('sepetin')
  })

  it('a person with no recorded language gets the main copy without any suggestion that something is missing', async () => {
    const be = await open(bilingual())
    await choose(be.w, 2)
    expect(textOf(be.w, 'copy-tag-sms')).toBe('Turkish copy')
    expect(hook(be.w, 'copy-tag-sms').classes()).not.toContain('is-fallback')
  })

  it('with the main language unknown the tag says "Main copy"', async () => {
    const be = await open(bilingual({ language: null, alt_copy: null }))
    expect(textOf(be.w, 'copy-tag-sms')).toBe('Main copy')
  })
})

describe('the way on', () => {
  it('an uncovered language is a note, and Continue stays open', async () => {
    const be = await open(monolingual(), { [CHECK]: () => checkOf({ audience: audienceOf(), warnings: [miss] }) })
    expect(textOf(be.w, 'notes')).toContain('English: 114 people')
    expect(hook(be.w, 'continue').attributes('aria-disabled')).toBeUndefined()
  })

  it('without a proposal there is nothing to diff or reset, and the alternate still edits', async () => {
    const be = await open(bilingual(), { [`${PATH}/proposal`]: () => NO_PROPOSAL })
    expect(has(be.w, 'reset')).toBe(false)
    expect(has(be.w, 'diff-alt_sms_body')).toBe(false)
    await typeAndCheck(be.w, 'alt-sms-body', 'x {{first_name}}')
    expect(lastCheckBody(be).alt_copy).toMatchObject({ sms_body: 'x {{first_name}}' })
  })
})
