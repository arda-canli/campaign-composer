import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { AppInfo, Campaign } from '@/api'
import { useDraftStore } from '@/stores/draft'
import { useSessionStore } from '@/stores/session'
import { BODY, campaignOf, CART_RULE, checkOf, customer, SMS, SUBJECT, savedCampaign } from '@/test/composeFixtures'
import {
  conflict,
  CID,
  draftBackend,
  failingCheck,
  invalidDraft,
  issue,
  NO_PROPOSAL,
  PATH,
  proposalAnswer,
  scheduledCampaign,
  TOO_LONG_SMS,
  UNSCHEDULE,
  warning,
  type DraftBackend,
} from '@/test/draftFixtures'
import { appInfo } from '@/test/fixtures'
import { problemResponse } from '@/test/helpers'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { bodyOf } from '@/test/serve'
import Review from './Review.vue'

// FE5 rows 1 to 7 on the screen: the approved app-review.html on the real draft API. Fetch is an
// in-memory backend, the clock is the test's, and motion is reduced so numbers paint at once.

const env = useFrameClock()
const CHECK = `POST ${PATH}/check`
const PATCH = `PATCH ${PATH}`
let mounted: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-27T12:00:00Z'))
  setReduced(true)
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.restoreAllMocks()
})

function makeRouter(initial: string) {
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
  void router.push(initial)
  return router
}

interface Opened extends DraftBackend {
  w: VueWrapper
  router: ReturnType<typeof makeRouter>
  store: ReturnType<typeof useDraftStore>
}

/** The screen on a campaign, with the backend of a stack that is up. Anything a test does not plan for fails loudly. */
async function open(o: { path?: string; backend?: Parameters<typeof draftBackend>[0]; campaign?: Campaign; app?: Partial<AppInfo> } = {}): Promise<Opened> {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSessionStore(pinia).user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }
  const be = draftBackend({ '/v1/app': () => appInfo({ llm: { mode: 'anthropic', model: 'claude-opus-5-5' }, ...o.app }), ...o.backend }, o.campaign)
  const router = makeRouter(o.path ?? `/app/c/${CID}/review`)
  await router.isReady()
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { ...be, w: mounted, router, store: useDraftStore(pinia) }
}

async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}
/** Lets the debounce run out and the answer arrive. */
async function afterCheck() {
  await vi.advanceTimersByTimeAsync(300)
  await settle()
}

const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
/** Looking for something that must be there is an assertion, so a screen that is missing it fails on the assertion. */
function find(w: VueWrapper, selector: string) {
  const found = w.find(selector)
  expect(found.exists(), `a ${selector} on the screen`).toBe(true)
  return found
}
const hook = (w: VueWrapper, name: string) => find(w, `[data-rv="${name}"]`)
const has = (w: VueWrapper, name: string) => w.find(`[data-rv="${name}"]`).exists()
const textOf = (w: VueWrapper, name: string) => squash(hook(w, name).text())
const area = (w: VueWrapper, id: string) => find(w, `#${id}`).element as HTMLTextAreaElement
const type = async (w: VueWrapper, id: string, text: string) => {
  expect(w.find(`#${id}`).exists(), `a #${id} to type in`).toBe(true)
  await w.get(`#${id}`).setValue(text)
}
const typeAndCheck = async (w: VueWrapper, id: string, text: string) => {
  await type(w, id, text)
  await afterCheck()
}
const press = async (w: VueWrapper, name: string) => {
  await hook(w, name).trigger('click')
  await settle()
}
const asked = (be: Pick<DraftBackend, 'served'>, key: string) => be.served.asked.filter((a) => a.split('?')[0] === key).length
const checkBodies = (be: DraftBackend) => be.served.asked.filter((a) => a === CHECK).length

/** A server that finds an SMS containing UZUN too long for the longest name, and every other text fine. */
const strict = {
  [CHECK]: (_u: URL, init: RequestInit | undefined) => ((JSON.parse(String(init?.body)) as { sms_body?: string }).sms_body?.includes('UZUN') ? failingCheck() : checkOf()),
}

// ================================================================== row 1
describe('Review: the check loop on the screen (FE5 row 1)', () => {
  it('opens on the saved draft, with the server\'s own check of it: the three editors, the counters, nothing edited yet', async () => {
    const { w } = await open()
    expect(find(w, 'h1').text()).toBe('Review and edit')
    expect(area(w, 'sms-body').value).toBe(SMS)
    expect(area(w, 'email-subject').value).toBe(SUBJECT)
    expect(area(w, 'email-body').value).toBe(BODY)
    expect(textOf(w, 'verdict')).toBe('All checks pass')
    expect(has(w, 'sms-edited')).toBe(false)
  })

  it('a text that fits for the person on screen but not for the longest name: the counter is the server\'s, and says so on the field', async () => {
    const be = await open({ backend: strict })
    await type(be.w, 'sms-body', 'UZUN kısa bir metin {{first_name}}')
    // Instantly, the local count for the person on screen, and the server's old numbers marked as being checked again.
    expect(textOf(be.w, 'chars')).toBe('24 characters')
    expect(hook(be.w, 'sms-count').attributes('data-stale')).toBe('true')
    expect(textOf(be.w, 'verdict')).toBe('Checking…')
    expect(has(be.w, 'sms-body-err')).toBe(false)
    await afterCheck()
    // Then the server's answer replaces them: the worst case, the alarm and the message are its own.
    expect(hook(be.w, 'sms-count').attributes('data-stale')).toBeUndefined()
    expect(textOf(be.w, 'worst')).toBe('163 / 160 · the longest first name (9 letters) · over by 3')
    expect(hook(be.w, 'sms-count').classes()).toContain('is-over')
    expect(squash(find(be.w, '#sms-body-err').text())).toBe(TOO_LONG_SMS.message)
    expect(find(be.w, '#sms-body').attributes('aria-invalid')).toBe('true')
    expect(textOf(be.w, 'verdict')).toBe('Fix 1 problem to continue')
  })

  it('shows what was typed in the request, debounced: three keystrokes inside 300 ms are one question', async () => {
    const be = await open()
    await type(be.w, 'sms-body', 'S')
    await vi.advanceTimersByTimeAsync(100)
    await type(be.w, 'sms-body', 'Se')
    await vi.advanceTimersByTimeAsync(100)
    await type(be.w, 'sms-body', 'Selam {{first_name}}')
    expect(checkBodies(be)).toBe(1)
    await afterCheck()
    expect(checkBodies(be)).toBe(2)
    expect(bodyOf(be.served, CHECK, 1)).toMatchObject({ sms_body: 'Selam {{first_name}}' })
  })

  it('the issue of the subject is on the subject and not on the SMS; the email body has its own', async () => {
    const tooLong = issue('email_subject', 'too_long_worst_case', 'email subject could reach 91 characters for the recipients with the longest values, over the limit of 80')
    const bad = issue('email_body', 'unknown_variable', 'unknown variable {{city}} (known: first_name)')
    const be = await open({ backend: { [CHECK]: () => failingCheck([tooLong, bad], { worst_case: { sms_body: 121, email_subject: 91 } }) } })
    expect(squash(find(be.w, '#email-subject-err').text())).toBe(tooLong.message)
    expect(squash(find(be.w, '#email-body-err').text())).toBe(bad.message)
    expect(be.w.find('#sms-body-err').exists()).toBe(false)
    expect(textOf(be.w, 'verdict')).toBe('Fix 2 problems to continue')
  })

  it('a problem with the name is on the name, and a problem with the rule is on the rule', async () => {
    const be = await open({
      backend: {
        [CHECK]: () =>
          failingCheck([issue('name', 'empty', 'name must not be empty'), issue('rule.conditions', 'empty', 'a rule needs at least one condition')], { audience: null }),
      },
    })
    expect(squash(find(be.w, '#campaign-name-err').text())).toBe('name must not be empty')
    expect(squash(hook(be.w, 'rule-errors').text())).toBe('a rule needs at least one condition')
  })

  it('the warnings of the check are quiet notes, in the server\'s words, and stop nothing', async () => {
    const note = warning('sms_ucs2', 'This SMS has characters outside the GSM alphabet (such as ç, ğ, ı, İ, ş), so it is sent as UCS-2: at most 70 characters per part.')
    const be = await open({ backend: { [CHECK]: () => checkOf({ warnings: [note] }) } })
    const notes = hook(be.w, 'notes')
    expect(squash(notes.text())).toContain('The SMS goes out as UCS-2')
    expect(squash(notes.text())).toContain(note.message)
    expect(notes.find('[role="alert"]').exists()).toBe(false)
    expect(textOf(be.w, 'verdict')).toBe('All checks pass')
  })

  it('no notes when the check has no warnings', async () => {
    const be = await open()
    expect(has(be.w, 'notes')).toBe(false)
  })

  it('a check the server could not answer says so, keeps the last numbers as stale, and offers Try again', async () => {
    let fail = false
    const be = await open({ backend: { [CHECK]: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) : checkOf()) } })
    fail = true
    await typeAndCheck(be.w, 'sms-body', 'başka bir metin')
    expect(textOf(be.w, 'verdict')).toBe('The check could not run')
    expect(squash(hook(be.w, 'check-error').text())).toContain('the audience service could not answer; try again in a moment')
    expect(hook(be.w, 'continue').attributes('aria-disabled')).toBe('true')
    fail = false
    await press(be.w, 'check-retry')
    expect(textOf(be.w, 'verdict')).toBe('Save your changes to continue')
  })
})

// ================================================================== row 2
describe('Review: the preview (FE5 row 2)', () => {
  it('offers up to ten of the people the rule reaches, as first name and last initial, the first chosen', async () => {
    const be = await open()
    const chooser = hook(be.w, 'preview-as')
    const buttons = chooser.findAll('button')
    expect(buttons.map((b) => squash(b.text()))).toEqual(['Elif K.', 'Mert A.', 'Gülşahnur Y.'])
    expect(buttons.map((b) => b.attributes('aria-pressed'))).toEqual(['true', 'false', 'false'])
    expect(asked(be, `GET ${PATH}/sample`)).toBe(1)
    expect(be.served.asked).toContain(`GET ${PATH}/sample?limit=10`)
    expect(has(be.w, 'sample-note')).toBe(false) // nothing is pending, so the people are those of the rule on screen
  })

  it('the phone and the inbox show the current copy for the person chosen, and change with them', async () => {
    const be = await open()
    expect(squash(hook(be.w, 'phone').get('.dp-bubble').text())).toBe(SMS.replace('{{first_name}}', 'Elif'))
    expect(squash(hook(be.w, 'mail').get('.dp-mail__subject').text())).toBe(SUBJECT.replace('{{first_name}}', 'Elif'))
    expect(squash(hook(be.w, 'mail').get('.dp-mail__from').text())).toContain('e***@example.com')

    await hook(be.w, 'preview-as').findAll('button')[2]!.trigger('click')
    await settle()
    expect(squash(hook(be.w, 'phone').get('.dp-bubble').text())).toBe(SMS.replace('{{first_name}}', 'Gülşahnur'))
    expect(squash(hook(be.w, 'mail').get('.dp-mail__subject').text())).toBe(SUBJECT.replace('{{first_name}}', 'Gülşahnur'))
    expect(squash(hook(be.w, 'mail').get('.dp-mail__from').text())).toContain('g***@example.com')
  })

  it('shows what is being typed at once, for the person chosen, before the server has said anything', async () => {
    const be = await open()
    await type(be.w, 'sms-body', 'Merhaba {{first_name}}, yeni teklif!')
    expect(squash(hook(be.w, 'phone').get('.dp-bubble').text())).toBe('Merhaba Elif, yeni teklif!')
    await type(be.w, 'email-subject', '{{first_name}}, yeni konu')
    expect(squash(hook(be.w, 'mail').get('.dp-mail__subject').text())).toBe('Elif, yeni konu')
  })

  it('states the worst case from the server and names nobody', async () => {
    const be = await open()
    const sentence = textOf(be.w, 'worst-note')
    expect(sentence).toBe('The longest first name in this audience has 9 letters; limits are checked against it.')
    for (const name of ['Elif', 'Mert', 'Gülşahnur']) expect(sentence).not.toContain(name)
  })

  it('says it per channel when the two audiences differ', async () => {
    const be = await open({ backend: { [CHECK]: () => checkOf({ audience: { total: 1284, sms: 1102, email: 968, both: 900, max_first_name_len: { sms: 9, email: 11 }, non_gsm_names: { sms: 0, email: 0 }, languages: null } }) } })
    expect(textOf(be.w, 'worst-note')).toBe('The longest first name has 9 letters among the SMS recipients and 11 among the email recipients; each limit is checked against its own.')
  })

  it('a person who has not agreed to email is shown without the inbox, with the reason and the promise', async () => {
    const be = await open()
    expect(has(be.w, 'consent-off')).toBe(false)
    await hook(be.w, 'preview-as').findAll('button')[1]!.trigger('click')
    await settle()
    const off = hook(be.w, 'consent-off')
    expect(squash(off.text())).toContain('Mert A. has not agreed to email, so they get the SMS only.')
    expect(squash(off.text())).toContain('consent is checked again right before each message')
    expect(hook(be.w, 'mail-wrap').classes()).toContain('is-off')
  })

  it('a person who has not agreed to SMS is shown without the phone', async () => {
    const be = await open({
      backend: { [`${PATH}/sample`]: () => ({ rule_version: 2, customers: [customer({ first_name: 'Can', last_initial: 'D', sms_consent: false })] }) },
    })
    expect(squash(hook(be.w, 'consent-off-sms').text())).toContain('Can D. has not agreed to SMS, so they get the email only.')
  })

  it('without a sample, the copy shows with its variables as tokens, and the page says the sample is missing', async () => {
    const be = await open({ backend: { [`${PATH}/sample`]: () => problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) } })
    expect(squash(hook(be.w, 'phone').get('.dp-bubble').text())).toContain('{{first_name}}')
    expect(squash(hook(be.w, 'sample-error').text())).toContain('A sample of the audience could not be drawn just now')
    expect(has(be.w, 'preview-as')).toBe(false)
  })

  it('a rule taken off and not saved is said to be unsaved: the people shown are those of the saved rule', async () => {
    const be = await open({ path: `/app/c/${CID}/review?drop=1` })
    expect(squash(hook(be.w, 'sample-note').text())).toBe('These people come from the saved rule; save the change to draw them again.')
  })
})

// ================================================================== row 3
describe('Review: the counters (FE5 row 3)', () => {
  it('the SMS counter: the server\'s worst case, encoding, parts, and the estimate of segments to send', async () => {
    const be = await open()
    expect(textOf(be.w, 'chars')).toBe('116 characters')
    expect(textOf(be.w, 'chars-of')).toBe('/ 160')
    expect(textOf(be.w, 'worst')).toBe('121 / 160 · the longest first name (9 letters)')
    expect(textOf(be.w, 'encoding')).toBe('UCS-2 · ç ı not in GSM-7')
    expect(textOf(be.w, 'parts')).toBe('2 · 67 each')
    // 2 parts at the worst case times the 1,102 people who agreed to SMS: an estimate, and labelled one.
    expect(textOf(be.w, 'segments')).toBe('≈ 2,204 · an estimate: shorter first names may need fewer parts')
  })

  it('a text in the GSM alphabet is one part, with nothing listed', async () => {
    const be = await open({ backend: { [CHECK]: () => checkOf({ worst_case: { sms_body: 70, email_subject: 53 }, sms: { encoding: 'GSM-7', parts: 1, chars: 70 } }) } })
    await typeAndCheck(be.w, 'sms-body', 'Selam {{first_name}}, sepetin seni bekliyor. Kod: SEPET30')
    expect(textOf(be.w, 'encoding')).toBe('GSM-7 · plain GSM alphabet')
    expect(textOf(be.w, 'parts')).toBe('1 · up to 160')
    expect(textOf(be.w, 'segments')).toBe('≈ 1,102 · an estimate: shorter first names may need fewer parts')
  })

  it('over the limit is alarm red and says by how much, for the longest name', async () => {
    const be = await open({ backend: { [CHECK]: () => failingCheck() } })
    expect(textOf(be.w, 'worst')).toBe('163 / 160 · the longest first name (9 letters) · over by 3')
    expect(hook(be.w, 'worst').classes()).toContain('is-bad')
    expect(hook(be.w, 'sms-count').classes()).toContain('is-over')
    // The parts and the segments are the server's too: three parts for the worst case, not what the person on screen would need.
    expect(textOf(be.w, 'parts')).toBe('3 · 67 each')
    expect(textOf(be.w, 'segments')).toBe('≈ 3,306 · an estimate: shorter first names may need fewer parts')
  })

  it('the limit itself is allowed: 160 is fine, 161 is over, for the SMS and 80 and 81 for the subject', async () => {
    const at = (sms: number, subject: number) => ({ [CHECK]: () => checkOf({ ok: sms <= 160 && subject <= 80, worst_case: { sms_body: sms, email_subject: subject } }) })
    const fine = await open({ backend: at(160, 80) })
    expect(hook(fine.w, 'sms-count').classes()).not.toContain('is-over')
    expect(hook(fine.w, 'subject-count').classes()).not.toContain('is-over')
    expect(textOf(fine.w, 'worst')).toBe('160 / 160 · the longest first name (9 letters)')
    expect(squash(hook(fine.w, 'checks').findAll('.dp-checks__item')[0]!.text())).toBe('SMS ≤ 160 for every name · worst 160')
    expect(squash(hook(fine.w, 'checks').findAll('.dp-checks__item')[1]!.text())).toBe('Subject ≤ 80 · worst 80')
    mounted?.unmount()
    setActivePinia(createPinia())
    const over = await open({ backend: at(161, 81) })
    expect(hook(over.w, 'sms-count').classes()).toContain('is-over')
    expect(hook(over.w, 'subject-count').classes()).toContain('is-over')
    expect(textOf(over.w, 'worst')).toBe('161 / 160 · the longest first name (9 letters) · over by 1')
    expect(squash(hook(over.w, 'checks').findAll('.dp-checks__item')[0]!.text())).toBe('SMS 161 for the longest name · over 160')
    expect(squash(hook(over.w, 'checks').findAll('.dp-checks__item')[1]!.text())).toBe('Subject 81 for the longest name · over 80')
  })

  it('the person on screen is counted locally and at once; the server\'s numbers wait for their own answer', async () => {
    const be = await open()
    await type(be.w, 'sms-body', 'Selam {{first_name}}!')
    expect(textOf(be.w, 'chars')).toBe('11 characters') // Selam Elif! for the person on screen
    expect(textOf(be.w, 'worst')).toBe('121 / 160 · the longest first name (9 letters)') // still the previous answer, marked stale
    expect(hook(be.w, 'sms-count').attributes('data-stale')).toBe('true')
    await afterCheck()
    expect(hook(be.w, 'sms-count').attributes('data-stale')).toBeUndefined()
  })

  it('while the server looks at new text, an old verdict does not decide: the person\'s own count does', async () => {
    const be = await open({ backend: { [CHECK]: (_u, init) => ((JSON.parse(String(init?.body)) as { sms_body?: string }).sms_body === SMS ? failingCheck() : checkOf()) } })
    expect(hook(be.w, 'sms-count').classes()).toContain('is-over') // the server's verdict on the opening text
    await type(be.w, 'sms-body', 'Selam {{first_name}}!')
    expect(hook(be.w, 'sms-count').attributes('data-stale')).toBe('true')
    expect(hook(be.w, 'sms-count').classes()).not.toContain('is-over') // the text is short now; the 163 is for text that is gone
    expect(textOf(be.w, 'worst')).toContain('163 / 160') // shown, marked stale, until the new answer
  })

  it('the server\'s encoding and parts are the worst case\'s, even where the person on screen would be counted differently', async () => {
    // Gülşahnur's ş is outside GSM-7, so her own text is UCS-2; the server sizes the worst case on a plain stand-in, and says GSM-7.
    const be = await open({ backend: { [CHECK]: () => checkOf({ worst_case: { sms_body: 40, email_subject: 53 }, sms: { encoding: 'GSM-7', parts: 1, chars: 40 } }) } })
    await hook(be.w, 'preview-as').findAll('button')[2]!.trigger('click')
    await type(be.w, 'sms-body', 'Selam {{first_name}}, indirim var.')
    await afterCheck()
    expect(textOf(be.w, 'encoding')).toBe('GSM-7 · plain GSM alphabet')
    expect(textOf(be.w, 'parts')).toBe('1 · up to 160')
    expect(hook(be.w, 'phone').get('.dp-phone__meta').text()).toContain('UCS-2') // the phone shows how it goes out to her
  })

  it('the count is for the person chosen: a longer name is a longer text', async () => {
    const be = await open()
    expect(textOf(be.w, 'chars')).toBe('116 characters')
    await hook(be.w, 'preview-as').findAll('button')[2]!.trigger('click')
    await settle()
    expect(textOf(be.w, 'chars')).toBe('121 characters')
    expect(textOf(be.w, 'chars-for')).toBe('characters for Gülşahnur')
  })

  it('the subject has its own counter and worst case, against 80', async () => {
    const be = await open()
    expect(textOf(be.w, 'subject-chars')).toBe('48 characters')
    expect(textOf(be.w, 'subject-chars-of')).toBe('/ 80')
    expect(textOf(be.w, 'subject-worst')).toBe('53 / 80 · the longest first name (9 letters)')
  })

  it('a text that does not parse has no worst case to speak of: the server\'s issue says why', async () => {
    const broken = issue('sms_body', 'malformed_template', '"{{" is never closed with "}}"')
    const be = await open({ backend: { [CHECK]: () => failingCheck([broken], { worst_case: { email_subject: 53 }, sms: null }) } })
    expect(textOf(be.w, 'worst')).toBe('not counted until the text is valid')
    expect(squash(find(be.w, '#sms-body-err').text())).toBe(broken.message)
  })

  it('nobody has agreed to SMS: the estimate says so instead of a zero that looks like a result', async () => {
    const be = await open({ backend: { [CHECK]: () => checkOf({ audience: { total: 10, sms: 0, email: 8, both: 0, max_first_name_len: { sms: 0, email: 9 }, non_gsm_names: { sms: 0, email: 0 }, languages: null } }) } })
    expect(textOf(be.w, 'segments')).toBe('≈ 0 · nobody in this audience has agreed to SMS')
  })
})

// ================================================================== editors
describe('Review: the editors', () => {
  it('marks the variables and the letters outside GSM-7 in the text, and flags a variable the server does not know', async () => {
    const be = await open()
    const mirror = find(be.w, '#sms-body').element.parentElement!.querySelector('.rv-ed__hl')!
    expect(mirror.querySelector('.rv-v')?.textContent).toBe('{{first_name}}')
    expect(Array.from(mirror.querySelectorAll('mark.dp-nongsm')).map((m) => m.textContent)).toContain('ç')
    await type(be.w, 'sms-body', 'Selam {{city}}, merhaba')
    const bad = find(be.w, '#sms-body').element.parentElement!.querySelector('.rv-v--bad')
    expect(bad?.textContent).toBe('{{city}}')
  })

  it('inserts the one known variable where the cursor is, and offers no other', async () => {
    const be = await open()
    const box = area(be.w, 'sms-body')
    box.setSelectionRange(5, 5)
    const buttons = be.w.findAll('[data-rv="sms-insert"] button')
    expect(buttons.map((b) => b.text())).toEqual(['{{first_name}}'])
    await buttons[0]!.trigger('click')
    expect(area(be.w, 'sms-body').value).toBe('Selam{{first_name}} {{first_name}}, ' + SMS.slice('Selam {{first_name}}, '.length))
    expect(be.w.text()).not.toContain('{{city}}')
  })

  it('the subject is one line: a pasted line break becomes a space', async () => {
    const be = await open()
    await type(be.w, 'email-subject', 'Birinci\nİkinci')
    expect(area(be.w, 'email-subject').value).toBe('Birinci İkinci')
  })

  it('the name is editable in the header and is checked with everything else', async () => {
    const be = await open()
    const name = find(be.w, '#campaign-name').element as HTMLInputElement
    expect(name.value).toBe(savedCampaign().name)
    await type(be.w, 'campaign-name', 'Sepet hatırlatma')
    await afterCheck()
    expect(bodyOf(be.served, CHECK, 1)).toMatchObject({ name: 'Sepet hatırlatma' })
  })

  it('an edited field says it was edited, and then that it was checked again', async () => {
    const be = await open()
    expect(has(be.w, 'sms-edited')).toBe(false)
    await type(be.w, 'sms-body', SMS + ' !')
    expect(textOf(be.w, 'sms-edited')).toBe('edited · checking…')
    await afterCheck()
    expect(textOf(be.w, 'sms-edited')).toBe('edited · re-checked')
  })

  it('arriving with ?focus=sms_body puts the cursor in the SMS, as the compose failure asks, and takes the hint out of the link', async () => {
    const be = await open({ path: `/app/c/${CID}/review?focus=sms_body` })
    expect(document.activeElement).toBe(find(be.w, '#sms-body').element)
    expect(be.router.currentRoute.value.query).toEqual({})
  })

  it('an unknown ?focus is ignored', async () => {
    const be = await open({ path: `/app/c/${CID}/review?focus=name%3Bdrop` })
    expect(document.activeElement).not.toBe(find(be.w, '#sms-body').element)
  })
})

// ================================================================== row 4
describe('Review: the rule chips (FE5 row 4)', () => {
  const chipTexts = (w: VueWrapper) => w.findAll('.rv-rule .dp-chip__text').map((c) => squash(c.text()))
  const twoOrThree = {
    [CHECK]: (_u: URL, init: RequestInit | undefined) =>
      (JSON.parse(String(init?.body)) as { rule?: { conditions: unknown[] } }).rule?.conditions.length === 2
        ? checkOf({ audience: { total: 1420, sms: 1200, email: 1050, both: 960, max_first_name_len: { sms: 9, email: 9 }, non_gsm_names: { sms: 0, email: 0 }, languages: null } })
        : checkOf(),
  }
  const removeButton = (w: VueWrapper, label: string) => find(w, `button[aria-label="Remove rule: ${label}"]`)

  it('shows the rule as chips, in words, with the system\'s consent chip last and locked', async () => {
    const be = await open()
    expect(chipTexts(be.w)).toEqual([
      'city is İstanbul',
      'added to cart in the last 30 days',
      'no purchase in the last 30 days',
      'consent: SMS / email',
    ])
    expect(be.w.findAll('.rv-rule .dp-chip--sys')).toHaveLength(1)
    expect(textOf(be.w, 'rule-words')).toBe('In words: ' + checkOf().rule_description)
    expect(textOf(be.w, 'audience-total')).toContain('1,284')
  })

  it('removing a rule asks the server about the rule without it and shows the new audience; nothing is saved yet', async () => {
    const be = await open({ backend: twoOrThree })
    await removeButton(be.w, 'no purchase in the last 30 days').trigger('click')
    await settle()
    expect(hook(be.w, 'rule-pending').text()).toContain('1 rule taken off, not saved yet')
    await afterCheck()
    expect(bodyOf(be.served, CHECK, 1)?.rule).toEqual({ conditions: CART_RULE.conditions.slice(0, 2) })
    expect(textOf(be.w, 'rule-pending')).toContain('Without it: 1,420 people, was 1,284.')
    expect(textOf(be.w, 'audience-total')).toContain('1,420')
    expect(asked(be, PATCH)).toBe(0)
    expect(hook(be.w, 'save').attributes('disabled')).toBeUndefined()
  })

  it('Save commits it: the PATCH carries the version and the shorter rule, and the chip is gone for good', async () => {
    const be = await open({ backend: twoOrThree })
    await removeButton(be.w, 'no purchase in the last 30 days').trigger('click')
    await afterCheck()
    await press(be.w, 'save')
    expect(bodyOf(be.served, PATCH)).toEqual({ version: 2, rule: { conditions: CART_RULE.conditions.slice(0, 2) } })
    expect(chipTexts(be.w).filter((t) => t.startsWith('no purchase'))).toEqual([])
    expect(has(be.w, 'rule-pending')).toBe(false)
    expect(textOf(be.w, 'verdict')).toBe('All checks pass')
  })

  it('arriving with ?drop=2 starts in that pending state, and the hint is taken out of the link', async () => {
    const be = await open({ path: `/app/c/${CID}/review?drop=2`, backend: twoOrThree })
    expect(hook(be.w, 'rule-pending').text()).toContain('1 rule taken off, not saved yet')
    expect(bodyOf(be.served, CHECK, 0)?.rule).toEqual({ conditions: CART_RULE.conditions.slice(0, 2) })
    expect(be.router.currentRoute.value.query).toEqual({})
    expect(textOf(be.w, 'audience-total')).toContain('1,420')
    expect(textOf(be.w, 'verdict')).toBe('Save your changes to continue')
  })

  it('a removal can be undone before it is saved, and then there is nothing to save', async () => {
    const be = await open({ path: `/app/c/${CID}/review?drop=1`, backend: twoOrThree })
    await press(be.w, 'rule-undo')
    expect(has(be.w, 'rule-pending')).toBe(false)
    await afterCheck()
    expect(bodyOf(be.served, CHECK, 1)?.rule).toEqual(CART_RULE)
    expect(be.store.dirty).toBe(false)
    expect(hook(be.w, 'save').attributes('disabled')).toBeDefined()
  })

  it('a removed chip is put back by its own x', async () => {
    const be = await open({ path: `/app/c/${CID}/review?drop=0` })
    expect(be.store.removed).toEqual([0])
    await find(be.w, 'button[aria-label="Add rule back: city is İstanbul"]').trigger('click')
    await settle()
    expect(be.store.removed).toEqual([])
  })

  it('the consent chip is not the marketer\'s to take off', async () => {
    const be = await open()
    expect(be.w.find('button[aria-label^="Remove rule: consent"]').exists()).toBe(false)
  })

  it('a rule cannot be taken apart while Claude holds the draft', async () => {
    const be = await open({ campaign: savedCampaign({ composing: true }) })
    expect(be.w.findAll('.rv-rule .dp-chip__x')).toHaveLength(0)
  })
})

// ================================================================== row 5
describe('Review: saving, conflicts and the guard (FE5 row 5)', () => {
  it('Save is off until something has changed, then a PATCH with the version and only what changed', async () => {
    const be = await open()
    expect(hook(be.w, 'save').attributes('disabled')).toBeDefined()
    await typeAndCheck(be.w, 'sms-body', 'Selam {{first_name}}, kısa ve öz.')
    expect(hook(be.w, 'save').attributes('disabled')).toBeUndefined()
    await press(be.w, 'save')
    expect(bodyOf(be.served, PATCH)).toEqual({ version: 2, sms_body: 'Selam {{first_name}}, kısa ve öz.' })
    expect(hook(be.w, 'save').attributes('disabled')).toBeDefined()
    expect(textOf(be.w, 'saved')).toBe('Saved · version 3')
  })

  it('saving is explicit: waiting does not save', async () => {
    const be = await open()
    await typeAndCheck(be.w, 'sms-body', 'Selam {{first_name}}, kısa ve öz.')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(asked(be, PATCH)).toBe(0)
  })

  it('a conflict says the draft changed, keeps the text on screen to copy, and Reload takes the server\'s version', async () => {
    const be = await open({ backend: { [PATCH]: () => conflict() } })
    await typeAndCheck(be.w, 'sms-body', 'benim metnim {{first_name}}')
    be.server.campaign = savedCampaign({ version: 3, sms_body: 'başkasının metni' })
    await press(be.w, 'save')
    const banner = hook(be.w, 'notice')
    expect(squash(banner.text())).toContain('This draft changed since you opened it')
    expect(area(be.w, 'sms-body').value).toBe('benim metnim {{first_name}}')
    expect(area(be.w, 'sms-body').disabled).toBe(false)

    await press(be.w, 'notice-reload')
    expect(has(be.w, 'notice')).toBe(false)
    expect(area(be.w, 'sms-body').value).toBe('başkasının metni')
  })

  it('while Claude holds the draft the editors are off, the page says so, and it looks again every 3 seconds', async () => {
    const be = await open({ campaign: savedCampaign({ composing: true }) })
    expect(squash(hook(be.w, 'notice').text())).toContain('Claude is drafting this campaign right now')
    for (const id of ['sms-body', 'email-subject', 'email-body', 'campaign-name']) expect(find(be.w, `#${id}`).attributes('disabled')).toBeDefined()
    expect(hook(be.w, 'save').attributes('disabled')).toBeDefined()

    const before = asked(be, `GET ${PATH}`)
    await vi.advanceTimersByTimeAsync(3000)
    await settle()
    expect(asked(be, `GET ${PATH}`)).toBe(before + 1)

    // The lease ends: what Claude wrote is the draft, and the screen can be edited again.
    be.server.campaign = savedCampaign({ composing: false, version: 3, sms_body: 'Claude yazdı {{first_name}}' })
    await vi.advanceTimersByTimeAsync(3000)
    await settle()
    expect(has(be.w, 'notice')).toBe(false)
    expect(area(be.w, 'sms-body').value).toBe('Claude yazdı {{first_name}}')
    expect(find(be.w, '#sms-body').attributes('disabled')).toBeUndefined()
    const after = asked(be, `GET ${PATH}`)
    await vi.advanceTimersByTimeAsync(9000)
    expect(asked(be, `GET ${PATH}`)).toBe(after) // it stopped looking
  })

  it('a save refused because Claude took the draft meanwhile says that, not "conflict"', async () => {
    const be = await open({ backend: { [PATCH]: () => conflict() } })
    await typeAndCheck(be.w, 'sms-body', 'benim metnim {{first_name}}')
    be.server.campaign = savedCampaign({ composing: true })
    await press(be.w, 'save')
    expect(squash(hook(be.w, 'notice').text())).toContain('Claude is drafting this campaign right now')
    expect(area(be.w, 'sms-body').value).toBe('benim metnim {{first_name}}') // the text is not lost
  })

  it('the mock LLM is called by its own name, never Claude', async () => {
    const be = await open({ campaign: savedCampaign({ composing: true }), app: { llm: { mode: 'demo', model: 'scripted' } } })
    expect(squash(hook(be.w, 'notice').text())).toContain('Mock LLM is drafting this campaign right now')
    expect(hook(be.w, 'notice').text()).not.toContain('Claude')
  })

  it('a draft the server refuses says nothing was saved, and the issues are on their fields', async () => {
    const be = await open({ backend: { [PATCH]: () => invalidDraft([TOO_LONG_SMS]), ...strict } })
    await typeAndCheck(be.w, 'sms-body', 'UZUN {{first_name}}')
    await press(be.w, 'save')
    expect(squash(hook(be.w, 'notice').text())).toContain('Nothing was saved')
    expect(squash(find(be.w, '#sms-body-err').text())).toBe(TOO_LONG_SMS.message)
  })

  it('a save the server could not do keeps the text and says it can be tried again', async () => {
    const be = await open({ backend: { [PATCH]: () => problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) } })
    await typeAndCheck(be.w, 'sms-body', 'Selam {{first_name}}!')
    await press(be.w, 'save')
    expect(squash(hook(be.w, 'notice').text())).toContain('The save did not go through')
    expect(squash(hook(be.w, 'notice').text())).toContain('the audience service could not answer; try again in a moment')
    expect(area(be.w, 'sms-body').value).toBe('Selam {{first_name}}!')
    expect(hook(be.w, 'save').attributes('disabled')).toBeUndefined()
  })

  it('a campaign that was approved meanwhile is taken to its send', async () => {
    const be = await open({ backend: { [PATCH]: () => conflict() } })
    await typeAndCheck(be.w, 'sms-body', 'x {{first_name}}')
    be.server.campaign = savedCampaign({ status: 'approving', version: 3 })
    await press(be.w, 'save')
    expect(be.router.currentRoute.value.name).toBe('live')
  })

  it('a campaign that is no longer a draft is not opened for editing: it goes to the send or the report', async () => {
    for (const [status, name] of [['sending', 'live'], ['completed', 'report']] as const) {
      setActivePinia(createPinia())
      mounted?.unmount()
      const be = await open({ campaign: savedCampaign({ status }) })
      expect(be.router.currentRoute.value.name).toBe(name)
      expect(be.router.currentRoute.value.params.id).toBe(CID)
    }
  })

  it('a campaign that cannot be opened says so with the server\'s words, and Try again asks again', async () => {
    let n = 0
    const be = await open({ backend: { [PATH]: () => (n++ === 0 ? problemResponse(503, { code: 'unavailable', detail: 'the service could not answer; try again in a moment' }) : savedCampaign()) } })
    expect(squash(hook(be.w, 'load-error').text())).toContain('This campaign could not be opened')
    expect(squash(hook(be.w, 'load-error').text())).toContain('the service could not answer; try again in a moment')
    await press(be.w, 'load-retry')
    expect(area(be.w, 'sms-body').value).toBe(SMS)
  })

  describe('unsaved changes', () => {
    it('leaving with edits asks first, and staying keeps them', async () => {
      const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
      const be = await open()
      await type(be.w, 'sms-body', 'yarım kalan metin')
      await be.router.push({ name: 'campaigns' })
      await settle()
      expect(confirm).toHaveBeenCalledTimes(1)
      expect(confirm.mock.calls[0]?.[0]).toBe('You have changes that are not saved. Leave without saving them?')
      expect(be.router.currentRoute.value.name).toBe('review')
      expect(area(be.w, 'sms-body').value).toBe('yarım kalan metin')
    })

    it('leaving anyway goes', async () => {
      vi.spyOn(window, 'confirm').mockReturnValue(true)
      const be = await open()
      await type(be.w, 'sms-body', 'yarım kalan metin')
      await be.router.push({ name: 'campaigns' })
      await settle()
      expect(be.router.currentRoute.value.name).toBe('campaigns')
    })

    it('a rule taken off and not saved counts as a change too', async () => {
      const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
      const be = await open({ path: `/app/c/${CID}/review?drop=1` })
      await be.router.push({ name: 'campaigns' })
      await settle()
      expect(confirm).toHaveBeenCalledTimes(1)
    })

    it('with nothing unsaved, leaving asks nothing', async () => {
      const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
      const be = await open()
      await be.router.push({ name: 'campaigns' })
      await settle()
      expect(confirm).not.toHaveBeenCalled()
      expect(be.router.currentRoute.value.name).toBe('campaigns')
    })

    it('closing the tab with edits asks through the browser, and with none does not', async () => {
      const be = await open()
      const unload = () => {
        const event = new Event('beforeunload', { cancelable: true })
        window.dispatchEvent(event)
        return event.defaultPrevented
      }
      expect(unload()).toBe(false)
      await type(be.w, 'sms-body', 'yarım kalan metin')
      expect(unload()).toBe(true)
    })
  })
})

// ================================================================== row 6
describe('Review: what changed, and Reset (FE5 row 6)', () => {
  it('shows a word-level diff of each field against Claude\'s draft: deleted and inserted words, marked for a screen reader too', async () => {
    const be = await open()
    expect(textOf(be.w, 'diff-sms_body')).toContain('Same as Claude\'s draft')
    await type(be.w, 'sms-body', SMS.replace('seni bekliyor', 'seni çağırıyor'))
    const diff = hook(be.w, 'diff-sms_body')
    expect(squash(diff.get('summary').text())).toBe('What changed since Claude\'s draft · 2 words')
    expect(diff.findAll('del').map((d) => squash(d.text()))).toEqual(['removed: bekliyor!'])
    expect(diff.findAll('ins').map((d) => squash(d.text()))).toEqual(['added: çağırıyor!'])
    // Not by colour alone: the words are in their own elements and the screen reader has the labels.
    expect(diff.findAll('del .dp-sr, ins .dp-sr')).toHaveLength(2)
  })

  it('the SMS, the subject and the body each have their own diff', async () => {
    const be = await open()
    await type(be.w, 'email-subject', 'Yeni konu {{first_name}}')
    expect(squash(hook(be.w, 'diff-email_subject').get('summary').text())).toContain('What changed since Claude\'s draft')
    expect(textOf(be.w, 'diff-email_body')).toContain('Same as Claude\'s draft')
  })

  it('Reset to Claude\'s draft puts the text back in the editor and saves nothing', async () => {
    const be = await open()
    await type(be.w, 'sms-body', 'tamamen başka bir metin')
    await type(be.w, 'email-body', 'başka bir gövde')
    await press(be.w, 'reset')
    expect(area(be.w, 'sms-body').value).toBe(SMS)
    expect(area(be.w, 'email-body').value).toBe(BODY)
    expect(asked(be, PATCH)).toBe(0)
    await afterCheck()
    expect(bodyOf(be.served, CHECK, 1)).toMatchObject({ sms_body: SMS, email_body: BODY })
  })

  it('Reset restores what Claude wrote, which can differ from what is saved: it is then saved only by Save', async () => {
    const be = await open({ backend: { [`${PATH}/proposal`]: () => proposalAnswer({ sms_body: 'İlk taslak {{first_name}}' }) } })
    expect(hook(be.w, 'save').attributes('disabled')).toBeDefined()
    await press(be.w, 'reset')
    expect(area(be.w, 'sms-body').value).toBe('İlk taslak {{first_name}}')
    expect(hook(be.w, 'save').attributes('disabled')).toBeUndefined()
    expect(asked(be, PATCH)).toBe(0)
  })

  it('Reset has nothing to do when the text already is Claude\'s', async () => {
    const be = await open()
    expect(hook(be.w, 'reset').attributes('aria-disabled')).toBe('true')
  })

  it('the mock LLM\'s draft is called by that name', async () => {
    const be = await open({ app: { llm: { mode: 'demo', model: 'scripted' } } })
    expect(squash(hook(be.w, 'reset').text())).toBe("Reset to Mock LLM's draft")
    expect(textOf(be.w, 'diff-sms_body')).toContain("Same as Mock LLM's draft")
  })

  it('without a proposal there is no diff and no Reset', async () => {
    const be = await open({ backend: { [`${PATH}/proposal`]: () => NO_PROPOSAL } })
    await type(be.w, 'sms-body', 'kendi metnim')
    expect(be.w.findAll('[data-rv^="diff-"]')).toHaveLength(0)
    expect(has(be.w, 'reset')).toBe(false)
  })
})

// ================================================================== row 7
describe('Review: the way on (FE5 row 7)', () => {
  const go = (w: VueWrapper) => hook(w, 'continue')

  it('Continue to approval is open when the latest check is ok and everything is saved: a link to the sign-off', async () => {
    const be = await open()
    expect(go(be.w).attributes('aria-disabled')).toBeUndefined()
    expect(go(be.w).attributes('href')).toBe(`/app/c/${CID}/approve`)
    expect(textOf(be.w, 'verdict')).toBe('All checks pass')
  })

  it('is closed while the text is being checked, then while it is checked but not saved, then open once saved', async () => {
    const be = await open()
    await type(be.w, 'sms-body', 'Selam {{first_name}}, yeni.')
    expect(go(be.w).attributes('aria-disabled')).toBe('true')
    expect(go(be.w).attributes('href')).toBeUndefined()
    expect(textOf(be.w, 'verdict')).toBe('Checking…')
    await afterCheck()
    expect(go(be.w).attributes('aria-disabled')).toBe('true')
    expect(textOf(be.w, 'verdict')).toBe('Save your changes to continue')
    await press(be.w, 'save')
    expect(go(be.w).attributes('aria-disabled')).toBeUndefined()
    expect(go(be.w).attributes('href')).toBe(`/app/c/${CID}/approve`)
  })

  it('is closed while the check finds a problem, with the count of what to fix', async () => {
    const be = await open({ backend: { [CHECK]: () => failingCheck() } })
    expect(go(be.w).attributes('aria-disabled')).toBe('true')
    expect(textOf(be.w, 'verdict')).toBe('Fix 1 problem to continue')
    expect(hook(be.w, 'verdict').classes()).toContain('is-bad')
  })

  it('names the checks after personalisation: SMS and subject for every name, the variables, the consent filter', async () => {
    const be = await open()
    const items = hook(be.w, 'checks').findAll('.dp-checks__item').map((i) => squash(i.text()))
    expect(items).toEqual(['SMS ≤ 160 for every name · worst 121', 'Subject ≤ 80 · worst 53', 'Variables known', 'Consent filter on'])
  })

  it('a check that finds the SMS too long says so in the bar, for the longest name', async () => {
    const be = await open({ backend: { [CHECK]: () => failingCheck() } })
    const items = hook(be.w, 'checks').findAll('.dp-checks__item')
    expect(squash(items[0]!.text())).toBe('SMS 163 for the longest name · over 160')
    expect(items[0]!.classes()).toContain('is-bad')
  })

  it('an unknown variable fails the variables check', async () => {
    const bad = issue('sms_body', 'unknown_variable', 'unknown variable {{city}} (known: first_name)')
    const be = await open({ backend: { [CHECK]: () => failingCheck([bad], { worst_case: { email_subject: 53 }, sms: null }) } })
    const items = hook(be.w, 'checks').findAll('.dp-checks__item').map((i) => squash(i.text()))
    expect(items).toContain('An unknown variable or a broken brace: see the fields marked')
  })

  it('a campaign with no SMS copy says so in the bar instead of claiming a check it did not make', async () => {
    const be = await open({
      campaign: savedCampaign({ sms_body: '', channels: ['email'] }),
      backend: { [CHECK]: () => checkOf({ worst_case: { email_subject: 53 }, sms: null }) },
    })
    expect(squash(hook(be.w, 'checks').findAll('.dp-checks__item')[0]!.text())).toBe('No SMS in this campaign')
  })
})

// A campaign that has no draft yet is not a review: the screen shows a way back, not empty editors.
describe('Review: a campaign with nothing to review', () => {
  it('names the way back to the draft when there is no rule and no copy', async () => {
    const be = await open({
      campaign: campaignOf(),
      backend: { [CHECK]: () => checkOf({ ok: true, audience: null, worst_case: {}, sms: null, warnings: [warning('no_rule', 'No audience yet: describe who should receive this campaign.')] }) },
    })
    expect(squash(hook(be.w, 'notes').text())).toContain('No audience yet: describe who should receive this campaign.')
    expect(hook(be.w, 'continue').attributes('aria-disabled')).toBe('true')
  })
})

describe('Review: a scheduled campaign (FE9, D-023)', () => {
  const SCHEDULED = () => scheduledCampaign({ send_at: new Date('2026-11-27T14:00:00Z').toISOString() })

  it('shows the banner with its time and a cancel, and nothing is checked or asked of the server', async () => {
    const be = await open({ campaign: SCHEDULED() })
    const banner = squash(find(be.w, '[data-sched="banner"]').text())
    expect(banner).toContain('Cancel the schedule to edit.')
    expect(banner).toMatch(/Scheduled for 27 Nov \d{2}:\d{2} \(in 2 h\)\./)
    expect(asked(be, CHECK)).toBe(0)
    expect(be.router.currentRoute.value.name).toBe('review')
  })

  it('every editor, the name, the rule chips, Save and Continue are off', async () => {
    const be = await open({ campaign: SCHEDULED() })
    expect(be.w.find('#campaign-name').attributes('disabled')).toBeDefined()
    expect(area(be.w, 'sms-body').disabled).toBe(true)
    expect(area(be.w, 'email-subject').disabled).toBe(true)
    expect(area(be.w, 'email-body').disabled).toBe(true)
    expect(hook(be.w, 'save').attributes('disabled')).toBeDefined()
    expect(hook(be.w, 'continue').attributes('aria-disabled') === 'true' || hook(be.w, 'continue').attributes('disabled') !== undefined).toBe(true)
    expect(be.w.find('.rv-chip__x, [data-rv="remove"]').exists()).toBe(false)
  })

  it('the line beside the way on says why it is shut', async () => {
    const be = await open({ campaign: SCHEDULED() })
    expect(squash(be.w.text())).toContain('Editing is paused while the campaign is scheduled')
  })

  it('Cancel schedule sends the scheduled version, and the editors come back, checked again', async () => {
    const be = await open({ campaign: SCHEDULED(), backend: { [UNSCHEDULE]: () => savedCampaign({ version: 4, status: 'draft', send_at: null }) } })
    await be.w.get('[data-sched="cancel"]').trigger('click')
    await settle()
    expect(bodyOf(be.served, UNSCHEDULE)).toEqual({ version: 3 })
    expect(be.w.find('[data-sched="banner"]').exists()).toBe(false)
    expect(area(be.w, 'sms-body').disabled).toBe(false)
    expect(asked(be, CHECK)).toBe(1)
  })

  it('a cancel that failed says so in the banner and leaves the campaign scheduled', async () => {
    const be = await open({ campaign: SCHEDULED(), backend: { [UNSCHEDULE]: () => problemResponse(503, { code: 'unavailable', detail: 'try later' }) } })
    await be.w.get('[data-sched="cancel"]').trigger('click')
    await settle()
    expect(be.w.get('[data-sched="error"]').text()).toContain('try later')
    expect(be.w.find('[data-sched="banner"]').exists()).toBe(true)
    expect(has(be.w, 'notice')).toBe(false)
  })

  it('a 409 `scheduled` on a save from a draft shows the same banner, and no "changed since you opened it"', async () => {
    const be = await open({ backend: { [`PATCH ${PATH}`]: () => problemResponse(409, { code: 'scheduled', detail: 'the campaign is scheduled; unschedule it to change it' }) } })
    await typeAndCheck(be.w, 'sms-body', 'Yeni {{first_name}}')
    be.server.campaign = SCHEDULED()
    await press(be.w, 'save')
    expect(be.w.find('[data-sched="banner"]').exists()).toBe(true)
    expect(has(be.w, 'notice')).toBe(false)
  })
})
