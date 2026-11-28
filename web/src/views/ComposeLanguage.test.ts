import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { AppInfo, ComposeEvent } from '@/api'
import DpTape from '@/components/ds/DpTape.vue'
import { useComposeStore } from '@/stores/compose'
import { useSessionStore } from '@/stores/session'
import {
  BRIEF,
  campaignOf,
  checkOf,
  CID,
  customer,
  ev,
  funnelOf,
  sampleOf,
} from '@/test/composeFixtures'
import { altOf, audienceOf, bilingual, EN, EN_BODY, EN_SMS, EN_SUBJECT, LANGUAGES, TR } from '@/test/languageFixtures'
import { liveCompose, type LiveCompose } from '@/test/composeStream'
import { appInfo, system } from '@/test/fixtures'
import { CanvasRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { serve, type Served } from '@/test/serve'
import { useVisibility } from '@/test/visibility'
import Compose from './Compose.vue'

const env = useFrameClock()
useVisibility()

// D-024 on the compose screen: the audience's language split, and the alternate copy streaming in beside the main copy.

const NOW = new Date('2026-11-27T12:00:00Z')
const COMPOSE = `POST /v1/campaigns/${CID}/compose`
let mounted: VueWrapper | undefined

beforeEach(() => {
  CanvasRecorder.install()
  setActivePinia(createPinia())
  // The clock and the timers are the test's (the 5 s crm watch, the time on a turn); promises and streams stay real.
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(NOW)
  // Numbers and tapes paint at once, so a test reads the value and not a frame of the count.
  setReduced(true)
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.restoreAllMocks()
})

interface Opened {
  w: VueWrapper
  router: ReturnType<typeof makeRouter>
  served: Served
  store: ReturnType<typeof useComposeStore>
}

function makeRouter(initial: string) {
  const Page = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Page },
      { path: '/app/new', name: 'new', component: Compose },
      { path: '/app/c/:id/compose', name: 'compose', component: Compose },
      { path: '/app/c/:id/review', name: 'review', component: Page },
      { path: '/app/system', name: 'system', component: Page },
    ],
  })
  void router.push(initial)
  return router
}

/** The screen on `path`, with the backend of a stack that is up. Anything a test does not plan for fails loudly. */
async function open(path: string, o: { backend?: Parameters<typeof serve>[0]; app?: Partial<AppInfo> } = {}): Promise<Opened> {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSessionStore(pinia).user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }
  const served = serve({
    '/v1/app': () => appInfo({ llm: { mode: 'anthropic', model: 'claude-opus-5-5' }, ...o.app }),
    '/v1/system': () => system(),
    'POST /v1/campaigns': () => campaignOf(),
    [`/v1/campaigns/${CID}`]: () => campaignOf(),
    [`/v1/campaigns/${CID}/funnel`]: () => funnelOf(),
    [`/v1/campaigns/${CID}/sample`]: () => sampleOf(),
    [`POST /v1/campaigns/${CID}/check`]: () => checkOf(),
    ...o.backend,
  })
  const router = makeRouter(path)
  await router.isReady()
  const w = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  mounted = w
  await settle()
  return { w, router, served, store: useComposeStore(pinia) }
}

/** Promises, then the frame clock (reduced motion paints on the next frame), then the promises that came of it. */
async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}

const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const button = (w: VueWrapper, label: string) => w.findAll('button, a.dp-btn').find((b) => squash(b.text()) === label)
const must = <T>(v: T | undefined | null, what: string): T => {
  if (v === undefined || v === null) throw new Error(`not found: ${what}`)
  return v
}
const press = async (w: VueWrapper, label: string) => {
  await must(button(w, label), `a button "${label}"`).trigger('click')
  await settle()
}
const hook = (w: VueWrapper, name: string) => w.find(`[data-cp="${name}"]`)
const printed = (w: VueWrapper, tape: string) => hook(w, `tape-${tape}`).findAll('.dp-receipt__row:not(.dp-receipt__head):not(.dp-receipt__lab):not(.dp-receipt__cut)').map((r) => r.text()).join(' ')

/** A stream the test drives. Opens the screen on a campaign and presses Draft it, so the run is in flight. */
async function drafting(o: Parameters<typeof open>[1] = {}) {
  const live = liveCompose()
  const got = await open('/app/new', { ...o, backend: { [COMPOSE]: (_u, init) => live.bind(init?.signal), ...o.backend } })
  await got.w.get('#brief').setValue(BRIEF)
  await press(got.w, 'Draft it')
  return { ...got, live }
}
const send = async (live: LiveCompose, events: ComposeEvent[]) => {
  live.push(events)
  await settle()
}
const finish = async (live: LiveCompose, events: ComposeEvent[]) => {
  live.push(events)
  live.close()
  await settle()
}


const ALEX = customer({ first_name: 'Alex', last_initial: 'M', language: 'en', email: 'a***@example.com' })
const ELIF = customer({ language: 'tr' })
const withLanguages = (over = {}) => ev.proposal({ alt_language: 'en', alt_sms_body: EN_SMS, alt_email_subject: EN_SUBJECT, alt_email_body: EN_BODY, count: { ...ev.proposal().count, languages: LANGUAGES }, ...over })
const run = (proposal: ReturnType<typeof ev.proposal>): ComposeEvent[] => [
  ev.run(),
  ev.step(1, 'count_audience', 'start'),
  ev.step(1, 'count_audience', 'done', { ms: 180 }),
  ev.audience(),
  ev.step(2, 'propose_campaign', 'start'),
  ev.draft('sms_body', 'Selam {{first_name}}, sepetin seni bekliyor'),
  ev.draft('alt_sms_body', 'Hi {{first_name}}, your cart is wa'),
  ev.step(2, 'propose_campaign', 'done', { ms: 640 }),
  ev.validation(true, 0),
  proposal,
  ev.done('proposed'),
]

describe('Compose: the audience\'s languages', () => {
  it('says how many people speak each language and what each can be reached by, all from the server\'s count', async () => {
    const { w, live } = await drafting({ backend: { [`/v1/campaigns/${CID}/sample`]: () => sampleOf([ELIF, ALEX]) } })
    await finish(live, run(withLanguages()))
    expect(squash(hook(w, 'language-split').text())).toBe('1,034 Turkish · 114 English')
    const rows = w.findAll('[data-cp="language-row"]').map((r) => squash(r.text()))
    expect(rows).toEqual(['Turkish 900 by SMS · 800 by email', 'English 100 by SMS · 90 by email'])
  })

  it('says nothing about languages while the count has no split: unknown is not "everybody speaks one"', async () => {
    const { w, live } = await drafting()
    await finish(live, run(ev.proposal()))
    expect(hook(w, 'languages').exists()).toBe(false)
  })

  it('says nothing yet when only the count of the run has arrived: the split comes with the proposal', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'done'), ev.audience()])
    expect(hook(w, 'audience-wait').exists()).toBe(false)
    expect(hook(w, 'languages').exists()).toBe(false)
    await finish(live, [ev.done('canceled')])
  })

  it('a reload reads the split from the saved audience', async () => {
    const { w } = await open(`/app/c/${CID}/compose`, {
      backend: {
        [`/v1/campaigns/${CID}`]: () => bilingual(),
        [`POST /v1/campaigns/${CID}/check`]: () => checkOf({ audience: audienceOf() }),
      },
    })
    expect(squash(hook(w, 'language-split').text())).toBe('1,034 Turkish · 114 English')
  })

  it('an email-only campaign lists the email reach and not an SMS number it has no use for', async () => {
    const { w, live } = await drafting()
    await finish(live, run(withLanguages({ channels: ['email'], sms_body: '', alt_sms_body: '' })))
    expect(w.findAll('[data-cp="language-row"]').map((r) => squash(r.text()))).toEqual(['Turkish 800 by email', 'English 90 by email'])
  })

  it('a language with nobody to reach on the campaign\'s channels is still counted, with its zeros as the server gave them', async () => {
    const { w, live } = await drafting()
    await finish(live, run(withLanguages({ channels: ['sms'], email_subject: '', email_body: '', alt_email_subject: '', alt_email_body: '', count: { ...ev.proposal().count, languages: [TR, { ...EN, sms: 0, email: 40 }] } })))
    expect(w.findAll('[data-cp="language-row"]').map((r) => squash(r.text()))).toEqual(['Turkish 900 by SMS', 'English 0 by SMS'])
  })
})

describe('Compose: the alternate copy', () => {
  it('prints on its own tapes under the main copy, while it is written, labelled with its place', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.step(2, 'propose_campaign', 'start'), ev.draft('sms_body', 'Selam {{first_name}}'), ev.draft('alt_sms_body', 'Hi {{first_name}}, your cart')])
    expect(printed(w, 'sms')).toContain('Selam')
    expect(printed(w, 'alt-sms')).toContain('Hi')
    expect(printed(w, 'alt-sms')).toContain('your cart')
    expect(squash(hook(w, 'alt-lang').text())).toContain('Second language')
    await finish(live, [ev.done('canceled')])
  })

  it('once proposed, both languages are named and the alternate says how many people it is for', async () => {
    const { w, live } = await drafting()
    await finish(live, run(withLanguages()))
    expect(squash(hook(w, 'main-lang').text())).toBe('Turkish · main copy')
    expect(squash(hook(w, 'alt-lang').text())).toBe('English · for 114 people')
    expect(printed(w, 'alt-sms')).toBe(EN_SMS)
    expect(printed(w, 'alt-subject')).toBe(EN_SUBJECT)
    expect(printed(w, 'alt-body')).toBe(EN_BODY)
  })

  it('the variables in the alternate stand for an English person of the sample, not the first person', async () => {
    const { w, live } = await drafting({ backend: { [`/v1/campaigns/${CID}/sample`]: () => sampleOf([ELIF, ALEX]) } })
    await finish(live, run(withLanguages()))
    const vars = (head: string) => w.findAllComponents(DpTape).find((t) => t.props('head') === head && t.props('channel') === 'sms')?.props('vars')
    expect(w.findAllComponents(DpTape).map((t) => t.props('vars'))).toContainEqual({ first_name: 'Alex' })
    expect(vars('SMS · v2')).toBeDefined()
    // the main tapes keep the first person, the alternate has the English one
    expect(w.findAllComponents(DpTape).filter((t) => t.props('vars')?.first_name === 'Elif').length).toBeGreaterThan(0)
  })

  it('no alternate in the proposal: no second block, and the main copy has no language heading to explain', async () => {
    const { w, live } = await drafting()
    await finish(live, run(ev.proposal()))
    expect(hook(w, 'alt-tapes').exists()).toBe(false)
    expect(hook(w, 'main-lang').exists()).toBe(false)
  })

  it('a reload shows the saved alternate', async () => {
    const { w } = await open(`/app/c/${CID}/compose`, {
      backend: {
        [`/v1/campaigns/${CID}`]: () => bilingual(),
        [`POST /v1/campaigns/${CID}/check`]: () => checkOf({ audience: audienceOf() }),
      },
    })
    expect(printed(w, 'alt-sms')).toBe(altOf().sms_body)
    expect(squash(hook(w, 'alt-lang').text())).toBe('English · for 114 people')
  })

  it('a language repair is told to the marketer in words, and the repaired draft is shown', async () => {
    const { w, live } = await drafting()
    const missing = { field: 'alt_language', code: 'missing_language_copy', message: 'the audience has consented customers whose language no copy covers: "en" (114 consented customers). Set alt_language to that language...' }
    await send(live, [ev.run(), ev.draft('sms_body', 'Selam'), ev.validation(false, 1, [missing])])
    expect(w.text()).toContain("Draft 1 didn't pass: Copy: some of the audience speak a language the copy did not cover. Claude is repairing it (1 of 2).")
    expect(w.text()).not.toContain('Set alt_language')
    await finish(live, [ev.done('canceled')])
  })
})
