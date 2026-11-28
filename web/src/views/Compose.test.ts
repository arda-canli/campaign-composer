import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { AppInfo, ComposeEvent } from '@/api'
import DpConstellation from '@/components/ds/DpConstellation.vue'
import { useComposeStore } from '@/stores/compose'
import { useSessionStore } from '@/stores/session'
import {
  BODY,
  BRIEF,
  campaignOf,
  CART_DESCRIPTION,
  checkOf,
  CID,
  customer,
  ev,
  funnelOf,
  happyRun,
  sampleOf,
  savedCampaign,
  SMS,
  SUBJECT,
} from '@/test/composeFixtures'
import { composeResponse, liveCompose, type LiveCompose } from '@/test/composeStream'
import { appInfo, demoServices, service, system } from '@/test/fixtures'
import { problemResponse } from '@/test/helpers'
import { CanvasRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { scheduledCampaign } from '@/test/draftFixtures'
import { bodyOf, serve, type Served } from '@/test/serve'
import { useVisibility } from '@/test/visibility'
import Compose from './Compose.vue'
import { EXAMPLE_BRIEFS } from './campaigns/examples'

const env = useFrameClock()
const page = useVisibility()

const NOW = new Date('2026-11-27T12:00:00Z')
const COMPOSE = `POST /v1/campaigns/${CID}/compose`
const CANCEL = `POST /v1/campaigns/${CID}/compose/cancel`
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
const rows = (w: VueWrapper) => w.findAll('.dp-slip__row').map((r) => ({ tool: r.get('.dp-slip__tool').text(), label: r.get('.dp-slip__label').text(), state: r.attributes('data-state') }))
const printed = (w: VueWrapper, tape: string) => hook(w, `tape-${tape}`).findAll('.dp-receipt__row:not(.dp-receipt__head):not(.dp-receipt__lab):not(.dp-receipt__cut)').map((r) => r.text()).join(' ')
const checks = (w: VueWrapper) => w.findAll('.dp-checks__item').map((c) => squash(c.text()))
const body = (served: Served, key: string, n = 0) => {
  const [method, path] = key.split(' ') as [string, string]
  const calls = served.mock.mock.calls.filter(([url, init]) => String(url).split('?')[0] === path && (init?.method ?? 'GET') === method)
  const init = calls[n]?.[1]
  return init?.body === undefined ? undefined : JSON.parse(String(init.body))
}
const posts = (served: Served, path: string) => served.asked.filter((a) => a === `POST ${path}`).length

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

// ================================================================== row 2
describe('Compose: the brief (FE4 row 2)', () => {
  it('asks what to send, with a textarea for the brief, the examples beside it, and a counter', async () => {
    const { w } = await open('/app/new')
    expect(w.get('h1').text()).toBe('What do you want to send?')
    const brief = w.get('textarea#brief')
    expect(brief.attributes('aria-labelledby')).toBe(w.get('h1').attributes('id'))
    expect((brief.element as HTMLTextAreaElement).value).toBe('')
    expect(squash(w.get('[data-cp="brief-count"]').text())).toBe('0 / 1,000')
    const starters = w.findAll('.cp-starter')
    expect(starters).toHaveLength(3)
    expect(starters.map((s) => s.attributes('aria-pressed'))).toEqual(['false', 'false', 'false'])
  })

  it('a starter puts its words in the box and is the one pressed; typing something else un-presses it', async () => {
    const { w } = await open('/app/new')
    const starters = w.findAll('.cp-starter')
    await starters[1]!.trigger('click')
    expect((w.get('#brief').element as HTMLTextAreaElement).value).toBe(EXAMPLE_BRIEFS[1])
    expect(w.findAll('.cp-starter').map((s) => s.attributes('aria-pressed'))).toEqual(['false', 'true', 'false'])
    await w.get('#brief').setValue('My own words')
    expect(w.findAll('.cp-starter').map((s) => s.attributes('aria-pressed'))).toEqual(['false', 'false', 'false'])
  })

  it('the case\'s own brief, tone included, is the first starter', async () => {
    const { w } = await open('/app/new')
    await w.findAll('.cp-starter')[0]!.trigger('click')
    expect((w.get('#brief').element as HTMLTextAreaElement).value).toBe(BRIEF)
  })

  it('a brief that came in the link is in the box', async () => {
    const { w } = await open(`/app/new?brief=${encodeURIComponent(EXAMPLE_BRIEFS[2]!)}`)
    expect((w.get('#brief').element as HTMLTextAreaElement).value).toBe(EXAMPLE_BRIEFS[2])
    expect(w.findAll('.cp-starter').map((s) => s.attributes('aria-pressed'))).toEqual(['false', 'false', 'true'])
  })

  it('counts what is typed against the limit of 1,000, and refuses more without asking the server', async () => {
    const { w, served } = await open('/app/new')
    await w.get('#brief').setValue('a'.repeat(1001))
    expect(squash(w.get('[data-cp="brief-count"]').text())).toBe('1,001 / 1,000')
    expect(w.get('[data-cp="brief-count"]').classes()).toContain('is-over')
    await press(w, 'Draft it')
    expect(w.get('#brief-err').text()).toBe('The brief is 1,001 characters; the limit is 1,000.')
    expect(w.get('#brief').attributes('aria-invalid')).toBe('true')
    expect(served.asked.filter((a) => a.startsWith('POST'))).toEqual([])
  })

  it('an empty brief says what to write, and asks nothing', async () => {
    const { w, served } = await open('/app/new')
    await press(w, 'Draft it')
    expect(w.get('#brief-err').text()).toBe('Write one sentence about who should hear from you and why.')
    expect(served.asked.filter((a) => a.startsWith('POST'))).toEqual([])
  })

  it('Draft it creates the campaign, moves to its own address with a replace, and only then starts the stream', async () => {
    const live = liveCompose()
    const { w, router, served } = await open('/app/new', { backend: { [COMPOSE]: (_u, init) => live.bind(init?.signal) } })
    const replace = vi.spyOn(router, 'replace')
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    expect(replace).toHaveBeenCalledWith({ name: 'compose', params: { id: CID } })
    expect(router.currentRoute.value.fullPath).toBe(`/app/c/${CID}/compose`)
    expect(served.asked.filter((a) => a.startsWith('POST'))).toEqual(['POST /v1/campaigns', COMPOSE])
    expect(body(served, 'POST /v1/campaigns')).toEqual({ brief: BRIEF })
    expect(body(served, COMPOSE)).toEqual({ brief: BRIEF })
    await finish(live, [ev.done('canceled')])
  })

  it('the brief you wrote stays on the screen as yours while Claude works, and cannot be edited under it', async () => {
    const { w, live } = await drafting()
    expect(w.find('textarea#brief').exists()).toBe(false)
    expect(w.get('[data-cp="brief-kept"]').text()).toContain(BRIEF)
    expect(w.get('.cp-say').text()).toBe(BRIEF)
    await finish(live, [ev.done('canceled')])
  })

  it('stays on one screen across the route change: the page is not rebuilt under the run', async () => {
    const { w, live, store } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    expect(store.streaming).toBe(true)
    expect(rows(w)).toHaveLength(1)
    await finish(live, [ev.done('canceled')])
  })
})

// ================================================================== row 3
describe('Compose: the run, live (FE4 row 3)', () => {
  it('the slip gets a row per call as it starts, running until its done arrives, then done with the milliseconds', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start', { summary: CART_DESCRIPTION })])
    expect(rows(w)).toEqual([{ tool: 'count_audience', label: CART_DESCRIPTION, state: 'running' }])
    await send(live, [ev.step(1, 'count_audience', 'done', { ms: 180, summary: CART_DESCRIPTION })])
    expect(w.get('.dp-slip__row .dp-slip__time').text()).toBe('180 ms')
    expect(rows(w)[0]?.state).toBe('done')
    await finish(live, [ev.done('canceled')])
  })

  it('names the tool call, the turn and the budget in the slip\'s head, with Claude as its maker', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start'), ev.step(2, 'sample_audience', 'start')])
    const head = w.get('.dp-slip__head').findAll('span').map((s) => s.text())
    expect(head).toEqual(['Claude · routing slip', '2 calls · turn 1 of max 8'])
    await finish(live, [ev.done('canceled')])
  })

  it('a tool that fails is a row in error, with the loop going on: no page error', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'sample_audience', 'start'), ev.step(1, 'sample_audience', 'error', { ms: 90 }), ev.step(2, 'propose_campaign', 'start')])
    expect(rows(w).map((r) => r.state)).toEqual(['error', 'running'])
    expect(w.find('[data-cp="notice"]').exists()).toBe(false)
    await finish(live, [ev.done('canceled')])
  })

  it('the audience is counted before any copy: the constellation shows the server\'s numbers and the population from the app', async () => {
    const { w, live } = await drafting()
    expect(w.findComponent(DpConstellation).exists()).toBe(false)
    expect(w.get('[data-cp="audience-wait"]').text()).toContain('Claude counts the audience before it writes a word.')
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'done'), ev.audience(1284, 1102, 968)])
    const field = w.getComponent(DpConstellation)
    // The overlap is the crm's own count (900), passed through, never the bound a screen could derive (786).
    expect(field.props()).toMatchObject({ total: 1284, sms: 1102, email: 968, both: 900, population: 5000 })
    expect(w.get('.dp-constellation__hud').text()).toContain('of 5,000 customers')
    await finish(live, [ev.done('canceled')])
  })

  it('an audience event without the overlap (an older server) hands the plane no overlap at all', async () => {
    const { w, live } = await drafting()
    const legacy = { ...ev.audience(1284, 1102, 968), both: undefined } as unknown as ReturnType<typeof ev.audience>
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'done'), legacy])
    expect(w.getComponent(DpConstellation).props('both') ?? null).toBeNull()
    await finish(live, [ev.done('canceled')])
  })

  it('says exactly what is reachable on each channel, and never a bound it worked out itself', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.audience(1284, 1102, 968)])
    const reach = w.get('[data-cp="reach"]')
    expect(reach.get('.dp-eyebrow').text()).toBe('Reachable by channel')
    const meters = reach.findAll('.dp-meter').map((m) => [m.findAll('span')[0]!.text(), m.get('.dp-meter__val').text()])
    expect(meters).toEqual([['SMS', '1,102'], ['Email', '968']])
    await finish(live, [ev.done('canceled')])
  })

  it('the slip names the people a count found, from the server\'s audience event', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'done'), ev.audience(1284, 1102, 968)])
    expect(rows(w)[0]?.label).toBe(`${CART_DESCRIPTION} · 1,284 people`)
    await finish(live, [ev.done('canceled')])
  })

  it('prints each field on its own tape as Claude writes it, for a sample customer until there is a real one', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.step(3, 'propose_campaign', 'start'), ev.draft('sms_body', 'Selam {{first_name}}, sepetin'), ev.draft('email_subject', 'Sepetin')])
    expect(printed(w, 'sms')).toBe('Selam {{first_name}}, sepetin')
    expect(printed(w, 'subject')).toBe('Sepetin')
    expect(printed(w, 'body')).toBe('')
    expect(w.get('[data-cp="messages-for"]').text()).toContain('for a sample customer')
    await send(live, [ev.draft('sms_body', SMS), ev.draft('email_body', BODY)])
    expect(printed(w, 'sms')).toBe(SMS)
    expect(printed(w, 'body')).toBe(BODY)
    await finish(live, [ev.done('canceled')])
  })

  it('a draft the validator turns down is said in one quiet line, with the repair that follows; no alarm', async () => {
    const { w, live } = await drafting()
    const issue = { field: 'sms_body', code: 'too_long_worst_case', message: 'sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160' }
    await send(live, [ev.run(), ev.step(3, 'propose_campaign', 'start'), ev.draft('sms_body', 'Selam, çok çok uzun bir mesaj'), ev.step(3, 'propose_campaign', 'error'), ev.validation(false, 1, [issue])])
    const note = w.get('.cp-note--fix')
    expect(note.text()).toBe("Draft 1 didn't pass: SMS 171/160 for the longest first name (9 letters). Claude is repairing it (1 of 2).")
    expect(w.find('[data-cp="notice"]').exists()).toBe(false)
    expect(hook(w, 'tape-sms').attributes('data-rejected')).toBe('true')
    expect(hook(w, 'tape-sms').text()).toContain('rejected')
    expect(w.get('[data-cp="status"]').text()).toContain('Claude is repairing the draft.')
    await finish(live, [ev.done('canceled')])
  })

  it('once the repaired draft passes it says so next to the proposal: "Repaired once"', async () => {
    const { w, live } = await drafting()
    const issue = { field: 'sms_body', code: 'too_long_worst_case', message: 'sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160' }
    await finish(live, [ev.run(), ev.validation(false, 1, [issue]), ev.validation(true, 1), ev.proposal(), ev.done('proposed')])
    expect(w.get('[data-cp="repaired"]').text()).toContain('Repaired once')
    expect(w.get('[data-cp="repaired"]').text()).toContain('SMS 171/160')
  })

  it('a first-time pass says nothing about repairs', async () => {
    const { w, live } = await drafting()
    await finish(live, happyRun())
    expect(w.find('[data-cp="repaired"]').exists()).toBe(false)
  })

  it('Claude\'s own summary is its message, marked as its words, and is not among the checks the backend made', async () => {
    const { w, live } = await drafting()
    await finish(live, happyRun({ audience_summary: 'About 1,284 people, all consented.' }))
    const reply = w.get('[data-cp="claude-says"]')
    expect(reply.text()).toContain('About 1,284 people, all consented.')
    expect(reply.text()).toContain('Claude’s own summary. The numbers in the panels are counted by the backend.')
    expect(checks(w).join(' ')).not.toContain('About 1,284')
  })
})

// ================================================================== row 4
describe('Compose: the proposal panel (FE4 row 4)', () => {
  it('shows the normalised rule as chips with its description, plus the consent chip the system adds', async () => {
    const { w, live } = await drafting()
    await finish(live, happyRun())
    expect(w.findAll('.dp-chip__text').map((c) => c.text())).toEqual(['city is İstanbul', 'added to cart in the last 30 days', 'no purchase in the last 30 days', 'consent: SMS / email'])
    expect(w.find('.dp-chip--sys').exists()).toBe(true)
    expect(w.get('[data-cp="rule-words"]').text()).toContain(CART_DESCRIPTION)
  })

  it('the counters are the server\'s worst case and SMS analysis, not recomputed', async () => {
    const { w, live } = await drafting()
    // A worst case that the browser could never get from the text: the screen must show the server's.
    await finish(live, happyRun({ worst_case: { sms_body: 137, email_subject: 61 }, sms: { encoding: 'UCS-2', units: 137, parts: 3, per_part: 67, non_gsm: ['ç', 'ş'] } }))
    const sms = squash(hook(w, 'sms-meta').text())
    expect(sms).toContain('137 / 160')
    expect(sms).toContain('the longest first name (9 letters)')
    expect(sms).toContain('UCS-2 (ç ş) · 3 SMS parts')
    expect(squash(hook(w, 'subject-meta').text())).toContain('61 / 80')
  })

  it('a GSM-7 SMS in one part says so', async () => {
    const { w, live } = await drafting()
    await finish(live, happyRun({ sms: { encoding: 'GSM-7', units: 90, parts: 1, per_part: 160, non_gsm: [] }, worst_case: { sms_body: 90, email_subject: 40 } }))
    expect(squash(hook(w, 'sms-meta').text())).toContain('GSM-7 · 1 SMS part')
  })

  it('warns in words: the server\'s sentence under a plain title', async () => {
    const { w, live } = await drafting()
    await finish(live, happyRun({ warnings: [{ code: 'brief_city_not_in_rule', message: 'The brief mentions Ankara, but the audience rule has no city condition, so it reaches customers in every city.' }, { code: 'tiny_audience', message: 'Only 3 people can be reached on the selected channels.' }] }))
    const warnings = w.findAll('[data-cp="warning"]').map((x) => [x.get('.dp-banner__title').text(), x.get('.dp-banner__text').text()])
    expect(warnings).toEqual([
      ['The rule may be wider than you asked', 'The brief mentions Ankara, but the audience rule has no city condition, so it reaches customers in every city.'],
      ['A very small audience', 'Only 3 people can be reached on the selected channels.'],
    ])
  })

  it('the checks are read from the proposal: the six, each with what it measured', async () => {
    const { w, live } = await drafting()
    await finish(live, happyRun())
    expect(checks(w)).toEqual(['Schema valid', 'Rule allow-listed', 'SMS ≤ 160 for every name · worst 121', 'Subject ≤ 80 · worst 53', 'Variables known', 'Consent filter on'])
    expect(w.findAll('.dp-checks__item .dp-check--bad')).toHaveLength(0)
  })

  it('Review proposal goes to the review of this campaign, and is not there until there is a proposal', async () => {
    const { w, live } = await drafting()
    expect(w.find('.cp-actionbar').exists()).toBe(false)
    await finish(live, happyRun())
    const link = must(button(w, 'Review proposal'), 'Review proposal')
    expect(link.attributes('href')).toBe(`/app/c/${CID}/review`)
  })

  it('a campaign with no SMS has no SMS to count, and says so rather than showing a number', async () => {
    const { w, live } = await drafting()
    await finish(live, happyRun({ channels: ['email'], sms_body: '', sms: null, worst_case: { email_subject: 53 } }))
    expect(checks(w)).toContain('No SMS in this campaign')
    expect(hook(w, 'tape-sms').exists()).toBe(false)
    expect(hook(w, 'sms-off').text()).toContain('No SMS in this campaign')
  })

  it('the summary names the number of messages the campaign can send, from the server\'s own counts', async () => {
    const { w, live } = await drafting()
    await finish(live, happyRun())
    expect(squash(w.get('[data-cp="queue-hint"]').text())).toBe('Up to 2,070 messages')
  })
})

// ================================================================== row 5
describe('Compose: the funnel and the sample (FE4 row 5)', () => {
  const proposed = async (o: Parameters<typeof open>[1] = {}) => {
    const got = await drafting(o)
    await finish(got.live, happyRun())
    return got
  }

  it('reads both after the proposal, and the funnel shows each step with the narrowest highlighted', async () => {
    const { w, served } = await proposed()
    expect(served.to(`/v1/campaigns/${CID}/funnel`)).toHaveLength(1)
    const steps = w.findAll('[data-cp="funnel"] .cp-funnel__row').map((r) => [r.find('span').text(), r.get('.cp-funnel__n').text()])
    expect(steps).toEqual([['All customers', '5,000'], ['City is İstanbul', '1,685'], ['Added to cart in the last 30 days', '1,420'], ['No purchase in the last 30 days', '1,284']])
    const narrowest = w.findAll('[data-cp="funnel"] .cp-funnel__row.is-narrowest')
    expect(narrowest.map((r) => r.text())).toEqual([expect.stringContaining('City is İstanbul')])
    expect(squash(w.get('[data-cp="funnel-note"]').text())).toBe('Narrowest step: City is İstanbul (5,000 → 1,685)')
  })

  it('says why SMS reaches fewer people: the consent of the people who are left', async () => {
    const { w } = await proposed()
    const consent = squash(w.get('[data-cp="funnel-consent"]').text())
    expect(consent).toContain('SMS 1,102')
    expect(consent).toContain('Email 968')
    expect(consent).toContain('consent')
  })

  it('a chip says what the audience is without it, on hover and on focus', async () => {
    const { w } = await proposed()
    const msg = () => squash(w.get('[data-cp="rule-msg"]').text())
    expect(msg()).toBe('Consent is added by the system and checked again right before each send.')
    const dies = w.findAll('.dp-die')
    await dies[0]!.trigger('mouseover')
    expect(msg()).toBe('Without this: 3,456')
    await dies[0]!.trigger('mouseout')
    expect(msg()).toBe('Consent is added by the system and checked again right before each send.')
    await dies[1]!.find('.dp-chip__x').trigger('focusin')
    expect(msg()).toBe('Without this: 1,500')
  })

  it('taking a chip off is not a save: it opens the review with that rule dropped, where the edit is checked', async () => {
    const { w, router, served } = await proposed()
    await w.findAll('.dp-chip__x')[1]!.trigger('click')
    await settle()
    expect(router.currentRoute.value.fullPath).toBe(`/app/c/${CID}/review?drop=1`)
    expect(served.asked.filter((a) => a.startsWith('PATCH'))).toEqual([])
  })

  it('the consent chip cannot be removed, and says so', async () => {
    const { w, router } = await proposed()
    await w.get('.dp-chip--sys').trigger('keydown', { key: 'Delete' })
    await settle()
    expect(squash(w.get('[data-cp="rule-msg"]').text())).toContain('It cannot be removed.')
    expect(router.currentRoute.value.name).toBe('compose')
  })

  it('the sample is masked people with the channels they agreed to, and the caption counts them against the audience', async () => {
    const { w } = await proposed({ backend: { [`/v1/campaigns/${CID}/sample`]: () => sampleOf([customer(), customer({ first_name: 'Mert', last_initial: 'A', district: 'Beşiktaş', phone: '+90532*****14', email: 'm***@example.com', email_consent: false })]) } })
    expect(squash(w.get('[data-cp="sample"] caption').text())).toBe('Sample · 2 of 1,284 · masked')
    const rows = w.findAll('[data-cp="sample"] tbody tr').map((r) => r.findAll('td').map((c) => squash(c.text())))
    expect(rows).toEqual([
      ['Elif K.', 'Kadıköy', '+90555*****67', 'e***@example.com', 'SMS Email'],
      ['Mert A.', 'Beşiktaş', '+90532*****14', 'm***@example.com', 'SMS Email (no consent)'],
    ])
  })

  it('the tapes are shown for the first person of the sample, by name', async () => {
    const { w } = await proposed()
    expect(w.get('[data-cp="messages-for"]').text()).toContain('for Elif')
  })

  it('a funnel the crm could not count says so and offers to try again, with the rest of the page in place', async () => {
    const { w, served } = await proposed({ backend: { [`/v1/campaigns/${CID}/funnel`]: () => problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) } })
    expect(w.get('[data-cp="funnel-error"]').text()).toContain('could not be counted')
    expect(w.find('[data-cp="sample"]').exists()).toBe(true)
    expect(w.find('.cp-actionbar').exists()).toBe(true)
    const before = served.to(`/v1/campaigns/${CID}/funnel`).length
    await press(w, 'Try again')
    expect(served.to(`/v1/campaigns/${CID}/funnel`).length).toBe(before + 1)
  })

  it('the funnel of an older draft is not shown against a newer one while the newer one is being counted', async () => {
    const live2 = liveCompose()
    let call = 0
    const { w } = await open('/app/new', { backend: { [COMPOSE]: (_u, init) => (call++ === 0 ? composeResponse(happyRun()) : live2.bind(init?.signal)) } })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    expect(w.find('[data-cp="funnel"]').exists()).toBe(true)
    await w.get('form[data-cp="refine"] textarea').setValue('Shorter')
    await w.get('form[data-cp="refine"]').trigger('submit')
    await settle()
    await send(live2, [ev.run(), ev.validation(true, 0), ev.proposal({ version: 3 })])
    expect(w.find('[data-cp="funnel"]').exists()).toBe(false)
    await finish(live2, [ev.done('proposed')])
    expect(w.find('[data-cp="funnel"]').exists()).toBe(true)
  })

  it('a sample the crm could not draw leaves a quiet note, not an empty table', async () => {
    const { w } = await proposed({ backend: { [`/v1/campaigns/${CID}/sample`]: () => problemResponse(503, { code: 'unavailable', detail: 'x' }) } })
    expect(w.get('[data-cp="sample-error"]').text()).toContain('could not be drawn')
    expect(w.find('[data-cp="sample"] tbody').exists()).toBe(false)
  })
})

// ================================================================== row 6
describe('Compose: refine and answer (FE4 row 6)', () => {
  it('after a proposal the box asks for a change, and a change is sent as {message} and streams like the first run', async () => {
    const live2 = liveCompose()
    let call = 0
    const { w, served } = await open('/app/new', { backend: { [COMPOSE]: () => (call++ === 0 ? composeResponse(happyRun()) : live2.response) } })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    expect(w.get('form[data-cp="refine"] label').text()).toBe('Ask Claude to change something')
    await w.get('form[data-cp="refine"] textarea').setValue('Make the SMS shorter')
    await w.get('form[data-cp="refine"]').trigger('submit')
    await settle()
    expect(body(served, COMPOSE, 1)).toEqual({ message: 'Make the SMS shorter' })
    // The new run is a turn of its own: the thread keeps the first, and the slip begins again.
    expect(w.findAll('.cp-say').map((s) => s.text())).toEqual([BRIEF, 'Make the SMS shorter'])
    expect(w.findAll('.dp-slip')).toHaveLength(1)
    live2.push([ev.run(), ev.step(1, 'propose_campaign', 'start')])
    await settle()
    expect(w.findAll('.dp-slip')).toHaveLength(2)
    expect(w.findAll('.dp-slip')[1]!.findAll('.dp-slip__row')).toHaveLength(1)
    expect(w.findAll('.dp-slip')[0]!.findAll('.dp-slip__row')).toHaveLength(3)
    await finish(live2, [ev.done('canceled')])
  })

  it('the box is emptied once the run has started, and cannot send twice while it works', async () => {
    const live2 = liveCompose()
    let call = 0
    const { w, served } = await open('/app/new', { backend: { [COMPOSE]: () => (call++ === 0 ? composeResponse(happyRun()) : live2.response) } })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    await w.get('form[data-cp="refine"] textarea').setValue('Shorter')
    await w.get('form[data-cp="refine"]').trigger('submit')
    await settle()
    live2.push(ev.run())
    await settle()
    expect((w.get('form[data-cp="refine"] textarea').element as HTMLTextAreaElement).value).toBe('')
    await w.get('form[data-cp="refine"]').trigger('submit')
    expect(posts(served, `/v1/campaigns/${CID}/compose`)).toBe(2)
    await finish(live2, [ev.done('canceled')])
  })

  it('a question is Claude\'s bubble with an answer box, and the answer is sent as {answer}', async () => {
    let call = 0
    const { w, served } = await open('/app/new', {
      backend: { [COMPOSE]: () => (call++ === 0 ? composeResponse([ev.run(), ev.step(1, 'ask_marketer', 'start'), ev.step(1, 'ask_marketer', 'done'), ev.question('Which city do you mean?'), ev.done('question')]) : composeResponse(happyRun())) },
    })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    expect(w.get('[data-cp="question"]').text()).toContain('Which city do you mean?')
    expect(w.find('form[data-cp="refine"]').exists()).toBe(false)
    expect(w.get('form[data-cp="answer"] label').text()).toBe('Your answer')
    await w.get('form[data-cp="answer"] textarea').setValue('İstanbul')
    await w.get('form[data-cp="answer"]').trigger('submit')
    await settle()
    expect(body(served, COMPOSE, 1)).toEqual({ answer: 'İstanbul' })
    expect(w.find('form[data-cp="answer"]').exists()).toBe(false)
    expect(w.find('.cp-actionbar').exists()).toBe(true)
  })

  it('there is no refine box before there is a proposal, and no send for a blank one', async () => {
    const { w, served } = await open('/app/new')
    expect(w.find('form[data-cp="refine"]').exists()).toBe(false)
    expect(served.asked.filter((a) => a.startsWith('POST'))).toEqual([])
  })
})

// ================================================================== row 7
describe('Compose: Stop (FE4 row 7)', () => {
  it('while a run streams there is a Stop, and not before the run exists nor after it ends', async () => {
    const { w, live } = await drafting()
    expect(must(button(w, 'Stop'), 'Stop').attributes('disabled')).toBeDefined()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    expect(must(button(w, 'Stop'), 'Stop').attributes('disabled')).toBeUndefined()
    expect(w.get('[data-cp="status"]').text()).toContain('Counting the audience.')
    await finish(live, [ev.done('canceled')])
    expect(button(w, 'Stop')).toBeUndefined()
  })

  it('Stop calls the cancel route, the stream ends as stopped, and nothing claims a save', async () => {
    const { w, live, served } = await drafting({ backend: { [CANCEL]: () => ({ run_id: 'run-1' }) } })
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    await press(w, 'Stop')
    expect(posts(served, `/v1/campaigns/${CID}/compose/cancel`)).toBe(1)
    expect(w.get('[data-cp="status"]').text()).toContain('Stopping…')
    await finish(live, [ev.done('canceled')])
    // The call it was stopped in the middle of is not left spinning on the slip.
    expect(rows(w)[0]?.state).toBe('pending')
    const notice = w.get('[data-cp="notice"]')
    expect(notice.text()).toContain('Stopped. Your brief is kept; nothing was saved.')
    expect(notice.classes()).not.toContain('dp-banner--error')
    expect(w.find('.cp-actionbar').exists()).toBe(false)
    expect(w.text()).not.toContain('Draft saved')
  })

  it('a refinement that is stopped leaves the draft at its previous version, still on screen', async () => {
    const live2 = liveCompose()
    let call = 0
    const { w } = await open('/app/new', { backend: { [COMPOSE]: (_u, init) => (call++ === 0 ? composeResponse(happyRun()) : live2.bind(init?.signal)), [CANCEL]: () => ({ run_id: 'r' }) } })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    await w.get('form[data-cp="refine"] textarea').setValue('Shorter')
    await w.get('form[data-cp="refine"]').trigger('submit')
    await settle()
    live2.push([ev.run(), ev.step(1, 'propose_campaign', 'start'), ev.draft('sms_body', 'Kısa')])
    await settle()
    await finish(live2, [ev.done('canceled')])
    expect(w.get('[data-cp="notice"]').text()).toContain('The draft stays at its previous version.')
    expect(printed(w, 'sms')).toBe(SMS)
    expect(w.find('.cp-actionbar').exists()).toBe(true)
  })

  it('a stop that could not be sent says so', async () => {
    const { w, live } = await drafting({ backend: { [CANCEL]: () => problemResponse(500, { code: 'internal', detail: 'the request could not be processed; try again' }) } })
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    await press(w, 'Stop')
    expect(w.get('[data-cp="stop-error"]').text()).toContain('The run could not be stopped')
    await finish(live, [ev.done('canceled')])
  })
})

// ================================================================== row 8
describe('Compose: when it does not go to plan (FE4 row 8)', () => {
  it('a refusal is calm: cobalt, in the stated words, with the brief to edit and no retry', async () => {
    const { w, live } = await drafting()
    await finish(live, [ev.run(), ev.error('declined', 'Claude declined this request (a health claim nobody can back up).'), ev.done('failed')])
    const notice = w.get('[data-cp="notice"]')
    expect(notice.text()).toContain('Claude declined this brief')
    expect(notice.text()).toContain('Claude declined this request (a health claim nobody can back up).')
    expect(notice.text()).toContain('Nothing was drafted, nothing was saved, nothing was sent.')
    expect(notice.classes()).not.toContain('dp-banner--error')
    expect(notice.classes()).not.toContain('dp-banner--warning')
    expect(button(w, 'Try again')).toBeUndefined()
    expect(button(w, 'Retry now')).toBeUndefined()
    expect(button(w, 'Draft it')?.attributes('disabled')).toBeDefined()
    // Nothing was counted, and the page says so instead of promising a count.
    expect(w.get('[data-cp="audience-wait"]').text()).toContain('Nothing was counted.')
    await press(w, 'Edit the brief')
    expect(document.activeElement).toBe(w.get('#brief').element)
  })

  it('an edited brief can be drafted again after a refusal, as a new campaign', async () => {
    const other = '0190e000-0000-7000-8000-0000000000c2'
    let created = 0
    const { w, served } = await open('/app/new', {
      backend: {
        'POST /v1/campaigns': () => campaignOf({ id: created++ === 0 ? CID : other }),
        [COMPOSE]: () => composeResponse([ev.run(), ev.error('declined', 'Claude declined this request.'), ev.done('failed')]),
        [`POST /v1/campaigns/${other}/compose`]: () => composeResponse(happyRun()),
        [`/v1/campaigns/${other}`]: () => campaignOf({ id: other }),
        [`/v1/campaigns/${other}/funnel`]: () => funnelOf(),
        [`/v1/campaigns/${other}/sample`]: () => sampleOf(),
      },
    })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    await press(w, 'Edit the brief')
    await w.get('#brief').setValue('Ürünlerimizin neden sevildiğini anlatan bir SMS gönder.')
    await press(w, 'Draft it')
    expect(served.asked.filter((a) => a.startsWith('POST /v1/campaigns') && !a.includes('compose'))).toEqual(['POST /v1/campaigns', 'POST /v1/campaigns'])
    expect(w.find('.cp-actionbar').exists()).toBe(true)
  })

  describe('invalid after repairs (frame 04)', () => {
    const sms = (n: number) => ({ field: 'sms_body', code: 'too_long_worst_case', message: `sms_body is ${n} characters for the longest first name in this audience (9 characters); the limit is 160` })
    const exhausted = [
      ev.run(),
      ev.step(1, 'count_audience', 'start'),
      ev.step(1, 'count_audience', 'done'),
      ev.audience(),
      ev.validation(false, 1, [sms(171)]),
      ev.validation(false, 2, [sms(166)]),
      ev.validation(false, 3, [sms(163)]),
      ev.error('invalid_after_repairs', 'Claude could not produce a valid proposal after trying again.'),
      ev.done('failed'),
    ]

    it('says which field, by how much and for whom, with what was kept and the audience that was counted', async () => {
      const { w, live } = await drafting()
      await finish(live, exhausted)
      const notice = w.get('[data-cp="notice"]')
      expect(notice.classes()).toContain('dp-banner--error')
      expect(notice.text()).toContain('Proposal still invalid after 2 repairs')
      expect(notice.text()).toContain('The SMS is 163 characters for the longest first name (9 letters); the limit is 160.')
      expect(notice.text()).toContain('Nothing was approved or sent. Your brief is kept, and so is the audience that was counted: 1,284 people.')
      expect(w.getComponent(DpConstellation).props('total')).toBe(1284)
    })

    it('draws the three drafts against the limit', async () => {
      const { w, live } = await drafting()
      await finish(live, exhausted)
      const rungs = w.findAll('[data-cp="ladder"] .cp-rung').map((r) => [r.findAll('span')[0]!.text(), r.findAll('span').at(-1)!.text()])
      expect(rungs).toEqual([['draft 1', '171 / 160'], ['repair 1', '166 / 160'], ['repair 2', '163 / 160']])
    })

    it('with no draft saved there is nothing to edit in review, so it offers another try, and that is a try and not an automatic one', async () => {
      const { w, live, served } = await drafting()
      await finish(live, exhausted)
      expect(button(w, 'Edit the SMS')).toBeUndefined()
      expect(button(w, 'Try again')).toBeDefined()
      await settle()
      vi.advanceTimersByTime(60_000)
      await settle()
      expect(posts(served, `/v1/campaigns/${CID}/compose`)).toBe(1)
    })

    it('with a saved draft and a conversation: Edit the SMS opens the review on that field, and Ask again prefills the request and waits for you', async () => {
      let call = 0
      const { w, router, served } = await open('/app/new', {
        backend: { [COMPOSE]: () => (call++ === 0 ? composeResponse(happyRun()) : composeResponse(exhausted)) },
      })
      await w.get('#brief').setValue(BRIEF)
      await press(w, 'Draft it')
      await w.get('form[data-cp="refine"] textarea').setValue('Make it punchier')
      await w.get('form[data-cp="refine"]').trigger('submit')
      await settle()
      expect(w.get('[data-cp="notice"]').text()).toContain('your saved draft is unchanged')
      await press(w, 'Ask again')
      const box = w.get('form[data-cp="refine"] textarea')
      expect((box.element as HTMLTextAreaElement).value).toBe('Please make the SMS shorter: it must fit in 160 characters for the longest first name.')
      expect(document.activeElement).toBe(box.element)
      expect(posts(served, `/v1/campaigns/${CID}/compose`)).toBe(2)
      await press(w, 'Edit the SMS')
      expect(router.currentRoute.value.fullPath).toBe(`/app/c/${CID}/review?focus=sms_body`)
    })
  })

  describe('crm unavailable (frame 05)', () => {
    const down = [ev.run(), ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'error', { ms: 2000 }), ev.error('crm_unavailable', 'The customer database is not reachable right now. Try again in a moment.'), ev.done('failed')]
    const crm = (up: boolean) => system({ services: demoServices().map((s) => (s.name === 'crm' ? service('crm', { mode: 'mock', status: up ? 'up' : 'down' }) : s)) })

    it('says what happened and what was kept, and offers a retry that is not the main action while crm is down', async () => {
      const { w, live } = await drafting({ backend: { '/v1/system': () => crm(false) } })
      await finish(live, down)
      const notice = w.get('[data-cp="notice"]')
      expect(notice.classes()).toContain('dp-banner--error')
      expect(notice.text()).toContain("crm isn't answering")
      expect(notice.text()).toContain("Claude won't write copy for people it can't count.")
      expect(notice.text()).toContain('Your brief is kept. Nothing was saved.')
      expect(button(w, 'Retry now')?.classes()).not.toContain('dp-btn--primary')
      expect(w.get('[data-cp="audience-wait"]').text()).toContain("can't count right now")
      expect(w.get('[data-cp="audience-wait"]').text()).toContain('– – – –')
      // Nothing was written, so there is no paper to show: an empty receipt with a cut line would only look like a result.
      expect(w.find('#copy-h').exists()).toBe(false)
    })

    it('watches /v1/system every 5 s while the state shows, and when crm is back highlights the retry and runs nothing', async () => {
      let up = false
      const { w, live, served } = await drafting({ backend: { '/v1/system': () => crm(up) } })
      await finish(live, down)
      const looks = () => served.to('/v1/system').length
      const first = looks()
      expect(first).toBeGreaterThanOrEqual(1)
      vi.advanceTimersByTime(5000)
      await settle()
      expect(looks()).toBe(first + 1)
      expect(w.get('[data-cp="notice"]').text()).toContain('Checking crm every 5 s. It is still down.')

      up = true
      vi.advanceTimersByTime(5000)
      await settle()
      expect(w.get('[data-cp="notice"]').text()).toContain("crm is back. Retry when you're ready.")
      expect(button(w, 'Retry now')?.classes()).toContain('dp-btn--primary')
      // Nothing was re-run: a run spends tokens, and only a press starts one.
      vi.advanceTimersByTime(30_000)
      await settle()
      expect(posts(served, `/v1/campaigns/${CID}/compose`)).toBe(1)
    })

    it('Retry now runs the brief again, once, and a proposal then replaces the state', async () => {
      let call = 0
      const { w, served } = await open('/app/new', { backend: { [COMPOSE]: () => composeResponse(call++ === 0 ? down : happyRun()), '/v1/system': () => crm(true) } })
      await w.get('#brief').setValue(BRIEF)
      await press(w, 'Draft it')
      await press(w, 'Retry now')
      expect(posts(served, `/v1/campaigns/${CID}/compose`)).toBe(2)
      expect(body(served, COMPOSE, 1)).toEqual({ brief: BRIEF })
      expect(w.find('[data-cp="notice"]').exists()).toBe(false)
      expect(w.find('.cp-actionbar').exists()).toBe(true)
    })

    it('stops watching crm when the state goes away', async () => {
      const { w, live, served } = await drafting({ backend: { '/v1/system': () => crm(false) } })
      await finish(live, down)
      await w.unmount()
      mounted = undefined
      const before = served.to('/v1/system').length
      vi.advanceTimersByTime(30_000)
      await flushPromises()
      expect(served.to('/v1/system').length).toBe(before)
    })
  })

  it.each([
    ['llm_unavailable', 'The AI service is overloaded right now. Try again in a minute.', "The AI service isn't answering", 'dp-banner--warning', 'Try again'],
    ['llm_auth', 'The AI service rejected our credentials. Ask an administrator to check the API key.', 'The AI service rejected our credentials', 'dp-banner--error', 'Try again'],
    ['token_budget', 'This request needed more AI capacity than one campaign may use. Try a shorter, simpler brief.', 'That needed more AI capacity than one campaign may use', 'dp-banner--warning', 'Edit the brief'],
    ['timeout', 'This is taking too long, so it was stopped. Try again, or shorten the brief.', 'That took too long', 'dp-banner--warning', 'Try again'],
  ])('%s: in words, with the next step', async (code, message, title, tone, action) => {
    const { w, live } = await drafting()
    await finish(live, [ev.run(), ev.error(code, message), ev.done('failed')])
    const notice = w.get('[data-cp="notice"]')
    expect(notice.text()).toContain(title)
    expect(notice.text()).toContain(message)
    expect(notice.classes()).toContain(tone)
    expect(button(w, action)).toBeDefined()
  })

  it('409 composing on start: another run holds the campaign, with Stop it and Reload, and no run of ours in the thread', async () => {
    const { w, served } = await open('/app/new', {
      backend: { [COMPOSE]: () => problemResponse(409, { code: 'composing', detail: 'Claude is already working on this campaign; wait for it to finish' }), [CANCEL]: () => ({ run_id: 'other' }) },
    })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    const notice = w.get('[data-cp="notice"]')
    expect(notice.text()).toContain('Claude is already drafting this campaign')
    // The thread has the brief and nothing else: the run that was refused is not left in it.
    expect(w.findAll('.cp-turn')).toHaveLength(1)
    expect(w.findAll('.dp-slip')).toHaveLength(0)
    await press(w, 'Stop it')
    expect(posts(served, `/v1/campaigns/${CID}/compose/cancel`)).toBe(1)
  })

  it('a campaign that is being composed elsewhere is shown so on a reload, and the page checks until it is done, then shows what was saved', async () => {
    let composing = true
    const { w, served } = await open(`/app/c/${CID}/compose`, {
      backend: { [`/v1/campaigns/${CID}`]: () => (composing ? savedCampaign({ composing: true }) : savedCampaign()) },
    })
    expect(w.get('[data-cp="notice"]').text()).toContain('Claude is already drafting this campaign')
    const reads = () => served.asked.filter((a) => a === `GET /v1/campaigns/${CID}`).length
    const first = reads()
    vi.advanceTimersByTime(3000)
    await settle()
    expect(reads()).toBe(first + 1)
    composing = false
    vi.advanceTimersByTime(3000)
    await settle()
    expect(w.find('[data-cp="notice"]').exists()).toBe(false)
    expect(printed(w, 'sms')).toBe(SMS)
  })

  it('a stream that is cut says the connection dropped and the draft may still finish; Reload reads the campaign', async () => {
    let composing = true
    const live = liveCompose()
    const { w, served } = await open('/app/new', {
      backend: { [COMPOSE]: (_u, init) => live.bind(init?.signal), [`/v1/campaigns/${CID}`]: () => (composing ? savedCampaign({ composing: true }) : savedCampaign()) },
    })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    await finish(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    const notice = w.get('[data-cp="notice"]')
    expect(notice.text()).toContain('The connection dropped')
    expect(notice.text()).toContain('The draft may still finish.')
    const reads = () => served.asked.filter((a) => a === `GET /v1/campaigns/${CID}`).length
    const before = reads()
    composing = false
    await press(w, 'Reload')
    expect(reads()).toBeGreaterThan(before)
    expect(w.find('[data-cp="notice"]').exists()).toBe(false)
    expect(printed(w, 'sms')).toBe(SMS)
  })

  it('the connection failing before anything started says so and lets you try again', async () => {
    const { w } = await open('/app/new', {
      backend: {
        [COMPOSE]: () => {
          throw new TypeError('Failed to fetch')
        },
      },
    })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Draft it')
    expect(w.get('[data-cp="notice"]').text()).toContain("We couldn't reach the server")
    expect(button(w, 'Try again')).toBeDefined()
  })

  it('a campaign that does not exist says so, with a way to start another', async () => {
    const { w } = await open(`/app/c/${CID}/compose`, { backend: { [`/v1/campaigns/${CID}`]: () => problemResponse(404, { code: 'not_found', detail: 'no such campaign' }) } })
    expect(w.get('[data-cp="notice"]').text()).toContain('This campaign no longer exists')
    expect(button(w, 'New campaign')).toBeDefined()
  })
})

// ================================================================== reload
describe('Compose: a reload (FE4 behaviour 3)', () => {
  it('shows the brief and the latest saved proposal, with the server\'s own numbers for it, and no slip: past slips are not replayed', async () => {
    const { w } = await open(`/app/c/${CID}/compose`, { backend: { [`/v1/campaigns/${CID}`]: () => savedCampaign() } })
    expect(w.get('[data-cp="brief-kept"]').text()).toContain(BRIEF)
    expect(w.findAll('.dp-chip__text').map((c) => c.text())).toContain('city is İstanbul')
    expect(printed(w, 'sms')).toBe(SMS)
    expect(printed(w, 'subject')).toBe(SUBJECT)
    expect(squash(hook(w, 'sms-meta').text())).toContain('121 / 160')
    expect(checks(w)).toContain('SMS ≤ 160 for every name · worst 121')
    expect(w.findAll('.dp-slip')).toHaveLength(0)
    expect(w.findAll('.cp-turn').length).toBe(1) // the brief
    expect(w.getComponent(DpConstellation).props('total')).toBe(1284)
    expect(w.find('form[data-cp="refine"]').exists()).toBe(true)
    expect(button(w, 'Review proposal')?.attributes('href')).toBe(`/app/c/${CID}/review`)
  })

  it('a campaign with only a brief shows it and lets you draft it', async () => {
    const { w, served } = await open(`/app/c/${CID}/compose`)
    expect((w.get('textarea#brief').element as HTMLTextAreaElement).value).toBe(BRIEF)
    expect(button(w, 'Draft it')).toBeDefined()
    expect(w.find('.cp-actionbar').exists()).toBe(false)
    expect(served.asked.filter((a) => a.startsWith('POST'))).toEqual([])
  })

  it('coming back to a run that was still streaming when you left does not show half of it', async () => {
    const { w, store, live } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    expect(rows(w)).toHaveLength(1)
    w.unmount()
    mounted = undefined
    await flushPromises()
    expect(store.streaming).toBe(false)
  })
})

// ================================================================== row 9
describe('Compose: the mock LLM is never Claude (FE4 row 9)', () => {
  const demo = { llm: { mode: 'demo', model: 'claude-opus-5-5' } } as const

  it('the slip is titled as the mock\'s, with the one-line note that the tools and counts are real', async () => {
    const { w, live } = await drafting({ app: demo })
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    expect(w.get('.dp-slip__head span').text()).toBe('Mock LLM · routing slip')
    expect(w.get('[data-cp="mock-note"]').text()).toBe('A scripted stand-in is drafting; the tools, the audience count and the validation are real.')
    await finish(live, [ev.done('canceled')])
  })

  it('no word on the screen calls it Claude: not the bubbles, not the labels, not the server\'s own sentences', async () => {
    const issue = { field: 'sms_body', code: 'too_long_worst_case', message: 'sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160' }
    const { w, live } = await drafting({ app: demo })
    await send(live, [ev.run(), ev.audience(), ev.step(1, 'propose_campaign', 'start'), ev.validation(false, 1, [issue])])
    expect(w.text()).not.toContain('Claude')
    await finish(live, [ev.validation(true, 1), ev.proposal({ audience_summary: 'Demo modu: bu özet Claude değil, hazır bir şablondur.' }), ev.done('proposed')])
    // The summary is the server's text and is shown as it came; the screen's own labels around it are not Claude's.
    const text = w.text().replace('Demo modu: bu özet Claude değil, hazır bir şablondur.', '')
    expect(text).not.toContain('Claude')
    expect(w.get('[data-cp="claude-says"]').text()).toContain('Mock LLM')
    expect(w.get('form[data-cp="refine"] label').text()).toBe('Ask the Mock LLM to change something')
  })

  it('a refusal or a failure in demo mode is the mock\'s, in the server\'s sentence renamed', async () => {
    const { w, live } = await drafting({ app: demo })
    await finish(live, [ev.run(), ev.error('declined', 'Claude declined this request.'), ev.done('failed')])
    expect(w.get('[data-cp="notice"]').text()).toContain('Mock LLM declined this brief')
    expect(w.text()).not.toContain('Claude')
  })

  it('a question in demo mode is the mock\'s', async () => {
    const { w, live } = await drafting({ app: demo })
    await finish(live, [ev.run(), ev.question('Which city?'), ev.done('question')])
    expect(w.get('[data-cp="question"]').text()).toContain('Mock LLM')
    expect(w.text()).not.toContain('Claude')
  })

  it('with the real model it is Claude, by its model name, and there is no mock note', async () => {
    const { w, live } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    expect(w.get('.dp-slip__head span').text()).toBe('Claude · routing slip')
    expect(w.find('[data-cp="mock-note"]').exists()).toBe(false)
    expect(w.get('.cp-turn .cp-meta').text()).toBe('claude-opus-5-5')
    await finish(live, [ev.done('canceled')])
  })

  it('until the app has said which it is, nothing is called Claude and Draft it waits', async () => {
    const { w } = await open('/app/new', { backend: { '/v1/app': () => new Promise<Response>(() => undefined) as never } })
    expect(w.text()).not.toContain('Claude')
    expect(button(w, 'Draft it')?.attributes('disabled')).toBeDefined()
  })
})

// ================================================================== leave
describe('Compose: leaving', () => {
  it('stops checking the campaign when the screen goes, for a run held elsewhere', async () => {
    const { w, served } = await open(`/app/c/${CID}/compose`, { backend: { [`/v1/campaigns/${CID}`]: () => savedCampaign({ composing: true }) } })
    w.unmount()
    mounted = undefined
    const before = served.asked.length
    vi.advanceTimersByTime(60_000)
    await flushPromises()
    expect(served.asked.length).toBe(before)
  })

  it('leaving the screen mid-run closes the stream and keeps no timer or watcher behind', async () => {
    const { w, live, served } = await drafting()
    await send(live, [ev.run(), ev.step(1, 'count_audience', 'start')])
    w.unmount()
    mounted = undefined
    const before = served.asked.length
    vi.advanceTimersByTime(60_000)
    await flushPromises()
    expect(served.asked.length).toBe(before)
    void page
  })
})

// ================================================================== FE9
describe('Compose: a scheduled campaign is read-only (FE9, D-023)', () => {
  const UNSCHEDULE_PATH = `POST /v1/campaigns/${CID}/unschedule`
  const sched = () => scheduledCampaign({ send_at: '2026-11-27T14:00:00Z' })

  it('shows the banner with its time and a cancel; there is no way to refine, and nothing is checked', async () => {
    const { w, served } = await open(`/app/c/${CID}/compose`, { backend: { [`/v1/campaigns/${CID}`]: () => sched() } })
    expect(squash(w.get('[data-sched="banner"]').text())).toContain('Cancel the schedule to edit.')
    expect(squash(w.get('[data-sched="banner"]').text())).toMatch(/Scheduled for 27 Nov \d{2}:\d{2} \(in 2 h\)\./)
    expect(w.find('form[data-cp="refine"]').exists()).toBe(false)
    expect(served.asked.filter((a) => a.includes('/check'))).toEqual([])
    // What it was is still on the page.
    expect(printed(w, 'sms')).toBe(SMS)
  })

  it('Cancel schedule sends the scheduled version, and the draft can be refined again', async () => {
    const draftAgain = savedCampaign({ version: 4, status: 'draft', send_at: null })
    const { w, served } = await open(`/app/c/${CID}/compose`, { backend: { [`/v1/campaigns/${CID}`]: () => sched(), [UNSCHEDULE_PATH]: () => draftAgain } })
    await w.get('[data-sched="cancel"]').trigger('click')
    await settle()
    expect(bodyOf(served, UNSCHEDULE_PATH)).toEqual({ version: 3 })
    expect(w.find('[data-sched="banner"]').exists()).toBe(false)
    expect(w.find('form[data-cp="refine"]').exists()).toBe(true)
  })

  it('a cancel that failed says so in the banner', async () => {
    const { w } = await open(`/app/c/${CID}/compose`, {
      backend: { [`/v1/campaigns/${CID}`]: () => sched(), [UNSCHEDULE_PATH]: () => problemResponse(503, { code: 'unavailable', detail: 'try later' }) },
    })
    await w.get('[data-sched="cancel"]').trigger('click')
    await settle()
    expect(w.get('[data-sched="error"]').text()).toContain('try later')
    expect(w.find('[data-sched="banner"]').exists()).toBe(true)
  })

  it('a 409 `scheduled` on a refine (scheduled in another tab) shows the same banner, not a generic notice', async () => {
    let scheduled = false
    const { w, store } = await open(`/app/c/${CID}/compose`, {
      backend: {
        [`/v1/campaigns/${CID}`]: () => (scheduled ? sched() : savedCampaign()),
        [COMPOSE]: () => problemResponse(409, { code: 'scheduled', detail: 'the campaign is scheduled; unschedule it to change it' }),
      },
    })
    scheduled = true
    await w.get('form[data-cp="refine"] textarea').setValue('Make it shorter')
    await w.get('form[data-cp="refine"]').trigger('submit')
    await settle()
    expect(w.find('[data-sched="banner"]').exists()).toBe(true)
    expect(store.problem).toBeNull()
    expect(w.find('[data-cp="notice"]').exists()).toBe(false)
  })
})
