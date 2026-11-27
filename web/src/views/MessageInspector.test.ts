import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { MessageDetail } from '@/api'
import { serve } from '@/test/serve'
import { problemResponse } from '@/test/helpers'
import { attempt, CID, messageDetail, MID, NAME, PATH, sendingCampaign } from '@/test/liveFixtures'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { clockTimeMs } from '@/utils/time'
import MessageInspector from './MessageInspector.vue'

// FE6 row 8: the approved app-message.html on the real record of one message. Fetch is in-memory, the clock is
// the test's and numbers paint at once.

const env = useFrameClock()
let mounted: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  setReduced(true)
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.unstubAllGlobals()
})

const MSG = `${PATH}/messages/${MID}`

function makeRouter(initial: string) {
  const Stub = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Stub },
      { path: '/app/c/:id/live', name: 'live', component: Stub },
      { path: '/app/c/:id/report', name: 'report', component: Stub },
      { path: '/app/c/:id/m/:mid', name: 'message', component: MessageInspector },
    ],
  })
  void router.push(initial)
  return router
}

async function open(detail: MessageDetail | Response = messageDetail(), extra: Parameters<typeof serve>[0] = {}) {
  const served = serve({
    [MSG]: () => detail,
    [PATH]: () => sendingCampaign({ status: 'completed' }),
    ...extra,
  })
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = makeRouter(`/app/c/${CID}/m/${MID}`)
  await router.isReady()
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { w: mounted, served, router }
}

async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}

const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
function find(w: VueWrapper, selector: string) {
  const found = w.find(selector)
  expect(found.exists(), `a ${selector} on the screen`).toBe(true)
  return found
}
const hook = (w: VueWrapper, name: string) => find(w, `[data-lv="${name}"]`)
const has = (w: VueWrapper, name: string) => w.find(`[data-lv="${name}"]`).exists()
const textOf = (w: VueWrapper, name: string) => squash(hook(w, name).text())
const receipt = (w: VueWrapper) =>
  w.findAll('[data-lv="receipt-row"]').map((r) => ({
    time: r.find('time').exists() ? r.get('time').text() : '',
    text: squash(r.get('[data-lv="row-text"]').text()),
    classes: r.classes(),
  }))

describe('FE6 row 8: the inspector\'s header', () => {
  it('names the message in its short form, with its channel, who it was to, and its state', async () => {
    const { w } = await open()
    expect(textOf(w, 'title')).toBe('Message #9b2e6c1d')
    expect(textOf(w, 'who')).toBe('SMS · Elif · +90555*****67')
    expect(hook(w, 'pill').text()).toBe('delivered')
    expect(hook(w, 'pill').classes()).toContain('dp-state--delivered')
  })

  it('reads the message and the campaign it belongs to, and links back to the live send and the report', async () => {
    const { w, served } = await open()
    expect(served.to(MSG)).toHaveLength(1)
    expect(textOf(w, 'campaign-name')).toBe(NAME)
    expect(hook(w, 'back').attributes('href')).toBe(`/app/c/${CID}/live`)
    expect(hook(w, 'to-report').attributes('href')).toBe(`/app/c/${CID}/report`)
  })

  it('still shows the message when the campaign\'s name could not be read', async () => {
    const { w } = await open(messageDetail(), { [PATH]: () => problemResponse(503, { code: 'unavailable' }) })
    expect(textOf(w, 'title')).toBe('Message #9b2e6c1d')
    expect(has(w, 'campaign-name')).toBe(false)
  })
})

describe('FE6 row 8: the timeline', () => {
  it('prints the receipt in time order, each row with the time it happened to the millisecond', async () => {
    const { w } = await open()
    expect(receipt(w).map((r) => [r.time, r.text])).toEqual([
      [clockTimeMs('2026-11-27T14:02:07.120Z'), 'queued'],
      [clockTimeMs('2026-11-27T14:02:07.125Z'), 'sending · attempt 1'],
      [clockTimeMs('2026-11-27T14:02:07.211Z'), 'Service unavailable (HTTP 503)'],
      ['', 'HTTP 503 · 86 ms'],
      ['', 'the next attempt started 800 ms later'],
      [clockTimeMs('2026-11-27T14:02:08.011Z'), 'sending · attempt 2 · same Idempotency-Key'],
      [clockTimeMs('2026-11-27T14:02:08.095Z'), 'Accepted'],
      ['', 'HTTP 202 · 84 ms'],
      [clockTimeMs('2026-11-27T14:02:08.095Z'), 'accepted · provider id sms_01JD7QK4X'],
      [clockTimeMs('2026-11-27T14:02:09.640Z'), 'delivered · event evt_01JD7R2M'],
      ['', 'signature verified · applied once'],
    ])
  })

  it('writes the key on the paper short, so its label stays on one line, and gives the whole of it beside', async () => {
    const { w } = await open()
    expect(textOf(w, 'receipt-key')).toBe('9b2e6c1d-…-7d4e0f6a9c35')
    expect(hook(w, 'receipt-key').attributes('title')).toBe(MID)
    expect(textOf(w, 'key-value')).toContain(MID)
  })

  it('numbers every attempt and marks the ones that carry the first one\'s key; failures are in the error colour and successes in the good one', async () => {
    const { w } = await open()
    const rows = w.findAll('[data-lv="receipt-row"]')
    const attempts = rows.filter((r) => r.classes().includes('msg-ev--att'))
    expect(attempts.map((r) => r.attributes('data-att'))).toEqual(['1', '2'])
    expect(attempts.map((r) => r.find('.msg-same').exists())).toEqual([false, true])
    expect(rows[2]!.classes()).toContain('msg-ev--err')
    expect(rows[6]!.classes()).toContain('msg-ev--ok')
  })

  it('says a replay was answered from what the service stored, and that nothing was sent again', async () => {
    const detail = messageDetail({
      channel: 'email',
      attempts: 2,
      rendered: { email_subject: 'Zeynep, sepetin seni bekliyor', email_body: 'Merhaba Zeynep.' },
      attempt_log: [
        attempt(1, { outcome: 'timeout', http_status: null, label: 'Timed out: no answer in time', started_at: '2026-11-27T14:02:11.375Z', duration_ms: 2000 }),
        attempt(2, { outcome: 'replayed', label: 'Replayed: the service had already accepted this key', started_at: '2026-11-27T14:02:13.975Z', duration_ms: 76 }),
      ],
    })
    const { w } = await open(detail)
    const texts = receipt(w).map((r) => r.text)
    expect(texts).toContain('Replayed: the service had already accepted this key')
    expect(texts).toContain('the service answered from what it stored: nothing was sent again')
    expect(texts).toContain('2.0 s')
    expect(w.findAll('[data-lv="receipt-total"]').map((t) => squash(t.text()))).toEqual(['provider sends 0', 'attempts 2', 'replays 1'])
  })

  it('totals what the provider did at the foot of the receipt, the sends ruled off from the rest', async () => {
    const { w } = await open()
    const totals = w.findAll('[data-lv="receipt-total"]')
    expect(totals.map((t) => squash(t.text()))).toEqual(['provider sends 1', 'attempts 2', 'replays 0'])
    expect(totals.map((t) => t.classes().includes('dp-receipt__total'))).toEqual([true, false, false])
  })

  it('shows a skipped message the way frame 07 does: skipped before any send, withdrawn, no provider call and no retry', async () => {
    const skipped = messageDetail({ state: 'skipped', attempts: 0, attempt_log: [], error_code: 'consent_revoked', accepted_at: null, provider_message_id: null, events: [], finished_at: '2026-11-27T14:02:08.370Z' })
    const { w } = await open(skipped)
    expect(receipt(w).map((r) => r.text)).toEqual(['queued', 'skipped before any send: consent withdrawn', 'no provider call · not retried'])
    expect(w.findAll('[data-lv="receipt-total"]').map((t) => squash(t.text()))).toEqual(['provider sends 0', 'attempts 0'])
    expect(textOf(w, 'consent')).toContain('Withdrawn')
    expect(hook(w, 'consent').attributes('data-outcome')).toBe('withdrawn')
    expect(hook(w, 'pill').text()).toBe('skipped')
  })

  it('says when a message was sent before attempts were recorded, and shows the counter it has', async () => {
    const { w } = await open(messageDetail({ attempts: 3, attempt_log: [] }))
    expect(textOf(w, 'unrecorded')).toBe('No attempt record was kept for this message: it was sent before attempts were recorded. The counter says it took 3 attempts.')
    expect(w.findAll('[data-lv="receipt-total"]').map((t) => squash(t.text()))).toEqual(['attempts 3'])
  })

  it('has no such note for a message that has its record', async () => {
    const { w } = await open()
    expect(has(w, 'unrecorded')).toBe(false)
  })
})

describe('FE6 row 8: the rest of the page', () => {
  it('shows the SMS as the recipient\'s phone does, with how it counts: characters, encoding, parts', async () => {
    const { w } = await open()
    const card = hook(w, 'rendered')
    expect(card.get('.dp-bubble').text()).toContain('Selam Elif, sepetindeki ürünler seni bekliyor!')
    expect(textOf(w, 'rendered-meta')).toBe('116 / 160 · UCS-2 · 2 SMS parts')
    expect(textOf(w, 'rendered-title')).toBe('Rendered for Elif')
  })

  it('says one part, and the plain encoding, when the text is plain and fits in one', async () => {
    const { w } = await open(messageDetail({ rendered: { sms_body: 'Selam Elif, sepetin seni bekliyor.' } }))
    expect(textOf(w, 'rendered-meta')).toBe('34 / 160 · GSM-7 · 1 SMS part')
  })

  it('shows an email as the inbox does, with the subject length against its limit and the masked address', async () => {
    const detail = messageDetail({
      channel: 'email',
      to: 'z***@example.com',
      first_name: 'Zeynep',
      rendered: { email_subject: 'Zeynep, sepetin seni bekliyor: %30 indirim içeride', email_body: 'Merhaba Zeynep, sepetine eklediğin ürünleri unutmadık.' },
    })
    const { w } = await open(detail)
    expect(hook(w, 'rendered').get('.dp-mail__subject').text()).toBe('Zeynep, sepetin seni bekliyor: %30 indirim içeride')
    expect(hook(w, 'rendered').get('.dp-mail__body').text()).toContain('Merhaba Zeynep')
    expect(textOf(w, 'rendered-meta')).toBe('subject 50 / 80 · to z***@example.com')
  })

  it('counts the subject in characters, not in the units the browser stores them in', async () => {
    const detail = messageDetail({ channel: 'email', to: 'e***@example.com', rendered: { email_subject: 'Merhaba 😀', email_body: 'Selam.' } })
    const { w } = await open(detail)
    expect(textOf(w, 'rendered-meta')).toBe('subject 9 / 80 · to e***@example.com')
  })

  it('names the key: Idempotency-Key is the message id, made of the campaign, the recipient and the channel, and says what that guarantees', async () => {
    const { w } = await open()
    expect(textOf(w, 'key-formula')).toBe('Idempotency-Key = message id = uuid5( campaign · recipient · sms )')
    expect(textOf(w, 'key-value')).toContain(MID)
    expect(textOf(w, 'key')).toContain('Same campaign, same person, same channel: the same key on every attempt.')
    expect(textOf(w, 'key')).toContain('a retry can never become a second message')
  })

  it('says what consent said, from the record, and that the worker asks again right before each send', async () => {
    const { w } = await open()
    expect(hook(w, 'consent').attributes('data-outcome')).toBe('granted')
    expect(textOf(w, 'consent')).toContain('Granted. The worker asks the CRM again right before each send')
  })

  it('explains the backoff without a number the API did not give', async () => {
    const { w } = await open()
    const text = textOf(w, 'backoff')
    expect(text).toContain('retries wait an exponentially growing, jittered delay')
    expect(text).toContain('A 429 is different: it pauses the whole channel')
    // the heading may carry a requirement tag; the explanation has no figure of its own
    expect(hook(w, 'backoff').get('p').text()).not.toMatch(/\d/)
  })

  it('lists the delivery reports it received with their ids and times, and what a signed report guarantees', async () => {
    const { w } = await open()
    const card = hook(w, 'reports')
    expect(squash(card.text())).toContain('evt_01JD7R2M')
    expect(squash(card.text())).toContain('delivered')
    expect(squash(card.text())).toContain(`applied`)
    expect(squash(card.text())).toContain('The same event twice is acknowledged and ignored. States only move forward.')
  })

  it('says no report has arrived when none has', async () => {
    const { w } = await open(messageDetail({ state: 'accepted', events: [], finished_at: null }))
    expect(textOf(w, 'reports')).toContain('No delivery report has arrived yet.')
  })
})

describe('FE6 row 8: another message, or the same one again', () => {
  it('opening another message reads it, and the name of the campaign that answers last-asked is the one shown', async () => {
    const OTHER = '0190e000-0000-7000-8000-0000000000aa'
    let release: (r: Response) => void = () => {}
    let n = 0
    const { w, router, served } = await open(messageDetail(), {
      [PATH]: () => (++n === 1 ? new Promise<Response>((resolve) => (release = resolve)) : sendingCampaign({ name: 'Second campaign' })),
      [`${PATH}/messages/${OTHER}`]: () => messageDetail({ id: OTHER, first_name: 'Mert' }),
    })
    await router.push(`/app/c/${CID}/m/${OTHER}`)
    await settle()
    expect(served.to(`${PATH}/messages/${OTHER}`)).toHaveLength(1)
    expect(textOf(w, 'title')).toBe('Message #0190e000')
    expect(textOf(w, 'who')).toContain('Mert')
    release(new Response(JSON.stringify(sendingCampaign({ name: 'First campaign' })), { status: 200, headers: { 'Content-Type': 'application/json' } }))
    await settle()
    expect(textOf(w, 'campaign-name')).toBe('Second campaign')
  })
})

describe('FE6 row 8: a message that is not there', () => {
  it('says it is not in this campaign, with the way back', async () => {
    const { w } = await open(problemResponse(404, { code: 'not_found', detail: 'message not found' }))
    expect(textOf(w, 'not-found')).toContain('This message isn\'t in this campaign')
    expect(hook(w, 'not-found-back').attributes('href')).toBe(`/app/c/${CID}/live`)
    expect(has(w, 'receipt')).toBe(false)
  })

  it('says what went wrong for anything else, and offers to try again', async () => {
    let n = 0
    const { w, served } = await open(messageDetail(), { [MSG]: () => (++n === 1 ? problemResponse(503, { code: 'unavailable', detail: 'The receipt is not available just now.' }) : messageDetail()) })
    expect(textOf(w, 'load-error')).toContain('The receipt is not available just now.')
    expect(has(w, 'not-found')).toBe(false)
    await hook(w, 'load-retry').trigger('click')
    await settle()
    expect(served.to(MSG)).toHaveLength(2)
    expect(textOf(w, 'title')).toBe('Message #9b2e6c1d')
  })

  it('shows a loading line while it waits', async () => {
    const { w } = await open(messageDetail(), { [MSG]: () => new Promise<Response>(() => {}) })
    expect(textOf(w, 'loading')).toBe('Opening the receipt…')
  })
})
