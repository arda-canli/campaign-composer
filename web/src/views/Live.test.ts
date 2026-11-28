import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { MessageRow, Snapshot } from '@/api'
import { campaignOf, savedCampaign } from '@/test/composeFixtures'
import { scheduledCampaign } from '@/test/draftFixtures'
import DpConveyor from '@/components/ds/DpConveyor.vue'
import { useDialogStub } from '@/test/dialog'
import { channelCounts } from '@/test/fixtures'
import { FakeEventSource, installFakeEventSource, jsonResponse, problemResponse } from '@/test/helpers'
import {
  channelRun,
  channelStats,
  CID,
  completedCampaign,
  failedCampaign,
  LIVE,
  liveBackend,
  liveSnapshot,
  MESSAGES,
  messageDetail,
  messageRow,
  paused,
  PATH,
  perSecond,
  provider,
  reasonOf,
  running,
  runStats,
  sendingCampaign,
  STATS,
  PROVIDER,
  type LiveBackend,
} from '@/test/liveFixtures'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useVisibility } from '@/test/visibility'
import { clockTime, clockTimeMs } from '@/utils/time'
import Live from './Live.vue'

// FE6 on the screen: the approved app-live.html on the campaign's own stream and statistics. Fetch and
// EventSource are in-memory, the clock is the test's, and numbers paint at once (reduced motion), so a test
// reads the value and not a frame of the count.

const env = useFrameClock()
// Before the other hooks of this file: they run in reverse, so the screen unmounts while the dialog stub is still there.
useDialogStub()
const page = useVisibility()
const NOW = new Date('2026-11-27T14:02:20Z')
let mounted: VueWrapper | undefined
let sources: typeof FakeEventSource

beforeEach(() => {
  setActivePinia(createPinia())
  sources = installFakeEventSource()
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(NOW)
  setReduced(true)
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function makeRouter(initial: string) {
  const Stub = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Stub },
      { path: '/app/new', name: 'new', component: Stub },
      { path: '/app/system', name: 'system', component: Stub },
      { path: '/app/c/:id/compose', name: 'compose', component: Stub },
      { path: '/app/c/:id/review', name: 'review', component: Stub },
      { path: '/app/c/:id/approve', name: 'approve', component: Stub },
      { path: '/app/c/:id/live', name: 'live', component: Live },
      { path: '/app/c/:id/report', name: 'report', component: Stub },
      { path: '/app/c/:id/m/:mid', name: 'message', component: Stub },
    ],
  })
  void router.push(initial)
  return router
}

async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}

interface Opened extends LiveBackend {
  w: VueWrapper
  router: ReturnType<typeof makeRouter>
}

async function open(over: Partial<LiveBackend['server']> = {}, extra: Parameters<typeof liveBackend>[1] = {}): Promise<Opened> {
  const be = liveBackend(over, extra)
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = makeRouter(`/app/c/${CID}/live`)
  await router.isReady()
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { ...be, w: mounted, router }
}

const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
/** Looking for something that must be there is an assertion, so a screen that is missing it fails on the assertion. */
function find(w: VueWrapper, selector: string) {
  const found = w.find(selector)
  expect(found.exists(), `a ${selector} on the screen`).toBe(true)
  return found
}
const hook = (w: VueWrapper, name: string) => find(w, `[data-lv="${name}"]`)
const has = (w: VueWrapper, name: string) => w.find(`[data-lv="${name}"]`).exists()
const textOf = (w: VueWrapper, name: string) => squash(hook(w, name).text())
const source = () => sources.instances.find((s) => s.url === LIVE)
const push = async (s: Snapshot) => {
  expect(source(), 'a live stream of this campaign').toBeDefined()
  source()!.emit('status', JSON.stringify(s))
  await settle()
}
/** What the tally tiles say: label to the number, the "of" beside it and the small line under it. */
const tiles = (w: VueWrapper) =>
  Object.fromEntries(
    w.findAll('.dp-tally__item').map((t) => [
      t.get('.dp-tally__label').text(),
      {
        value: t.find('.dp-flap .dp-sr').exists() ? t.get('.dp-flap .dp-sr').text() : t.find('[data-lv="unknown"]').exists() ? t.get('[data-lv="unknown"]').text() : '',
        of: t.find('[data-lv="of"]').exists() ? squash(t.get('[data-lv="of"]').text()) : '',
        sub: t.find('.dp-tally__sub').exists() ? squash(t.get('.dp-tally__sub').text()) : '',
        item: t,
      },
    ]),
  )
const tile = (w: VueWrapper, label: string) => {
  const t = tiles(w)[label]
  if (!t) throw new Error(`no tile "${label}" among ${Object.keys(tiles(w)).join(', ')}`)
  return t
}

// ================================================================== the page and its header
describe('Live: the header (FE6, Header)', () => {
  it('says whose campaign it is, who approved it and when, how many messages are queued, and the status', async () => {
    const be = await open()
    expect(textOf(be.w, 'name')).toBe('Sepet hatırlatma · %30')
    expect(hook(be.w, 'name').attributes('lang')).toBe('tr')
    // 600 + 2 + 10 + 480 + 4 + 3 + 3 on SMS, 500 + 20 + 440 on email
    expect(textOf(be.w, 'sub')).toContain(`Approved by Elif K. at ${clockTime('2026-11-27T14:02:05Z')} · 2,062 messages queued`)
    expect(hook(be.w, 'pill').text()).toBe('sending')
    expect(hook(be.w, 'pill').classes()).toContain('dp-status--sending')
  })

  it('has no Pause or Cancel: the backend cannot stop a campaign that is being sent, so the screen does not pretend to', async () => {
    const be = await open()
    expect(be.w.text()).not.toMatch(/\bpause\b.*button|cancel the run/i)
    expect(be.w.findAll('button').map((b) => b.text())).not.toContain('Pause')
    expect(be.w.findAll('button').map((b) => b.text())).not.toContain('Cancel')
  })

  it('offers the report only once the run is over, and not before', async () => {
    const be = await open()
    expect(has(be.w, 'report')).toBe(false)
    await push(liveSnapshot(channelCounts({ delivered: 10 }, { delivered: 5 }), { status: 'completed', completed_at: '2026-11-27T14:02:20Z' }))
    expect(hook(be.w, 'report').text()).toContain('Open report')
    expect(hook(be.w, 'pill').text()).toBe('completed')
    await be.router.push(hook(be.w, 'report').attributes('href')!)
    expect(be.router.currentRoute.value.name).toBe('report')
    expect(be.router.currentRoute.value.params.id).toBe(CID)
  })

  it('a campaign that is still being queued says so instead of a count of nothing', async () => {
    const be = await open({ campaign: sendingCampaign({ status: 'approving', materialized_at: null, counts: channelCounts() }) })
    expect(textOf(be.w, 'sub')).toContain('queueing the messages')
    expect(textOf(be.w, 'sub')).not.toContain('0 messages')
  })

  it('a draft is not on the press: it says so and points back to the draft', async () => {
    const be = await open({ campaign: campaignOf({ status: 'draft', name: 'Taslak' }) })
    expect(textOf(be.w, 'draft')).toContain('not been sent')
    expect(hook(be.w, 'to-draft').attributes('href')).toBe(`/app/c/${CID}/review`)
    expect(has(be.w, 'tallies')).toBe(false)
    expect(sources.instances).toHaveLength(0)
  })

  it('a campaign that is not there says so, with a way back, and shows no numbers', async () => {
    const be = await open({}, { [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'campaign not found' }) })
    expect(textOf(be.w, 'load-error')).toContain('campaign not found')
    expect(hook(be.w, 'to-campaigns').attributes('href')).toBe('/app')
    expect(has(be.w, 'tallies')).toBe(false)
  })

  it('reads nothing while the page is hidden, and reads again the moment it is seen', async () => {
    const be = await open()
    const before = be.served.to(STATS).length
    page.set('hidden')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(be.served.to(STATS)).toHaveLength(before)
    page.set('visible')
    await settle()
    expect(be.served.to(STATS)).toHaveLength(before + 1)
  })

  it('stops everything when the screen goes: the stream is closed and nothing is read afterwards', async () => {
    const be = await open()
    const before = be.served.asked.length
    const stream = source()
    expect(stream, 'a live stream of this campaign').toBeDefined()
    mounted?.unmount()
    mounted = undefined
    expect(stream!.closed).toBe(true)
    await vi.advanceTimersByTimeAsync(120_000)
    expect(be.served.asked.length).toBe(before)
    expect(vi.getTimerCount()).toBe(0)
  })
})

// ================================================================== row 2
describe('FE6 row 2: the tallies', () => {
  it('shows each figure from the server: sent of all, delivered with its share, retries and duplicates', async () => {
    const sms = channelRun({ retries: 7, retries_by_cause: { rate_limited: 1, unavailable: 5, timeout: 1, network: 0, replays: 2 } })
    const be = await open({ stats: runStats(sms, channelRun({ total: 968 })), provider: provider({ sms: channelStats({ duplicate_recipients: 0 }), email: channelStats({ duplicate_recipients: 0 }) }) })
    // sent: SMS 10 + 480 + 4 = 494, email 20 + 440 = 460
    expect(tile(be.w, 'Sent to providers')).toMatchObject({ value: '954', of: '/ 2,062', sub: '3 failed · 3 skipped (consent withdrawn)' })
    expect(tile(be.w, 'Delivered')).toMatchObject({ value: '920', sub: '96.4% of sent · 30 reports pending' })
    expect(tile(be.w, 'Retries')).toMatchObject({ value: '7', sub: '1 × 429 · 5 × 5xx or unreadable answer · 1 × timeout · 2 replayed' })
    expect(tile(be.w, 'Duplicates')).toMatchObject({ value: '0', sub: 'measured at the provider' })
  })

  it('follows the stream: a new snapshot moves the numbers, and a new statistics read moves the retries', async () => {
    const be = await open()
    expect(tile(be.w, 'Delivered').value).toBe('920')
    await push(liveSnapshot(channelCounts({ delivered: 700, accepted: 5 }, { delivered: 600 })))
    expect(tile(be.w, 'Delivered').value).toBe('1,300')
    expect(tile(be.w, 'Retries').value).toBe('0')
    be.server.stats = runStats(channelRun({ retries: 3, retries_by_cause: { rate_limited: 0, unavailable: 3, timeout: 0, network: 0, replays: 0 } }), null)
    await vi.advanceTimersByTimeAsync(3000)
    await settle()
    expect(tile(be.w, 'Retries')).toMatchObject({ value: '3', sub: '3 × 5xx or unreadable answer' })
  })

  it('shows a dash, not a zero, for a figure the server has not given yet', async () => {
    const be = await open({}, { [STATS]: () => new Promise<Response>(() => {}), [PROVIDER]: () => new Promise<Response>(() => {}) })
    expect(tile(be.w, 'Retries')).toMatchObject({ value: '—', sub: 'reading…' })
    expect(tile(be.w, 'Duplicates')).toMatchObject({ value: '—', sub: 'not read yet' })
  })

  it('circles the zero of duplicates once the run is over, and never while it is still running', async () => {
    const be = await open()
    expect(tile(be.w, 'Duplicates').value).toBe('0')
    expect(be.w.find('.dp-tally__item .dp-circle__ring').exists()).toBe(false)
    await push(liveSnapshot(channelCounts({ delivered: 10 }, { delivered: 5 }), { status: 'completed', completed_at: '2026-11-27T14:02:20Z' }))
    await settle()
    expect(be.w.find('.dp-tally__item .dp-circle__ring').exists()).toBe(true)
  })

  it('a duplicate is a number in the alarm tone and is never circled', async () => {
    const be = await open({ campaign: completedCampaign(), provider: provider({ sms: channelStats({ duplicate_recipients: 2 }), email: channelStats() }) })
    expect(tile(be.w, 'Duplicates').value).toBe('2')
    expect(tile(be.w, 'Duplicates').item.get('.dp-flap').classes()).toContain('dp-flap--alarm')
    expect(be.w.find('.dp-circle__ring').exists()).toBe(false)
  })

  it('names the channel whose provider could not report, and does not circle a zero it cannot vouch for', async () => {
    const be = await open({ campaign: completedCampaign(), provider: provider({ sms: null, email: channelStats() }) })
    expect(tile(be.w, 'Duplicates')).toMatchObject({ value: '0', sub: 'measured at the provider · SMS not reported' })
    expect(be.w.find('.dp-circle__ring').exists()).toBe(false)
  })

  it('a finished campaign shows its final numbers from one read of each, not a moving count', async () => {
    const be = await open({ campaign: completedCampaign() })
    expect(tile(be.w, 'Sent to providers')).toMatchObject({ value: '2,054', of: '/ 2,070' })
    expect(tile(be.w, 'Delivered').sub).toBe('99.0% of sent')
    expect(be.served.to(STATS)).toHaveLength(1)
  })
})

// ================================================================== row 3
const belts = (w: VueWrapper) => w.findAllComponents(DpConveyor)
const belt = (w: VueWrapper, channel: 'sms' | 'email') => {
  const found = belts(w).find((b) => b.props('channel') === channel)
  expect(found, `a conveyor for ${channel}`).toBeDefined()
  return found!
}
const SMS_COUNTS = { queued: 600, sending: 2, accepted: 10, delivered: 480, undelivered: 4, failed: 3, skipped: 3 }

describe('FE6 row 3: the conveyors', () => {
  it('has one conveyor per channel the campaign sends on, told the channel\'s own total and handled count', async () => {
    const be = await open()
    expect(belts(be.w)).toHaveLength(2)
    // SMS: 600 + 2 + 10 + 480 + 4 + 3 + 3 messages, of which 10 + 480 + 4 + 3 + 3 are handled
    expect(belt(be.w, 'sms').props()).toMatchObject({ total: 1102, sent: 500, paused: false, done: false })
    // Email: 500 + 20 + 440 messages, of which 20 + 440 are handled
    expect(belt(be.w, 'email').props()).toMatchObject({ total: 960, sent: 460, paused: false, done: false })
  })

  it('while the messages are still being queued, each belt is as long as the audience it will reach', async () => {
    const be = await open({ campaign: sendingCampaign({ status: 'approving', materialized_at: null, counts: channelCounts() }) })
    expect(belt(be.w, 'sms').props()).toMatchObject({ total: 1102, sent: 0, done: false })
    expect(belt(be.w, 'email').props()).toMatchObject({ total: 968, sent: 0, done: false })
  })

  it('a campaign on one channel has one conveyor', async () => {
    const be = await open({ campaign: sendingCampaign({ channels: ['email'], counts: channelCounts({}, { queued: 10, delivered: 5 }) }) })
    expect(belts(be.w).map((b) => b.props('channel'))).toEqual(['email'])
  })

  it('the gate shows the paced rate of the app, per channel', async () => {
    const be = await open({ app: { ...liveBackend().server.app, pacing: { sms_per_sec: 100, email_per_sec: 80, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 72 } } })
    expect(belt(be.w, 'sms').props('ratePerSec')).toBe(100)
    expect(belt(be.w, 'email').props('ratePerSec')).toBe(80)
    expect(belt(be.w, 'email').get('.dp-conveyor__gate').text()).toBe('80/s')
  })

  it('follows the snapshots: handled moves with them, and a pause is the throttle\'s own, with the time it ends', async () => {
    const be = await open()
    const until = '2026-11-27T14:02:21.120Z'
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS, queued: 500, delivered: 580 }, { queued: 500, accepted: 20, delivered: 440 }), { pacing: { sms: paused(until), email: running } }))
    expect(belt(be.w, 'sms').props()).toMatchObject({ sent: 600, paused: true, pauseText: `PAUSED · until ${clockTimeMs(until)}` })
    expect(belt(be.w, 'email').props()).toMatchObject({ paused: false })
    expect(be.w.get('.dp-conveyor[data-channel="sms"] .dp-conveyor__jam').text()).toContain(`PAUSED · until ${clockTimeMs(until)}`)
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS, queued: 400, delivered: 680 }, { queued: 500, accepted: 20, delivered: 440 })))
    expect(belt(be.w, 'sms').props('paused')).toBe(false)
  })

  it('a channel is done when it has nothing queued, sending or accepted; the other goes on', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ delivered: 1000, undelivered: 14, failed: 9, skipped: 3 }, { queued: 100, accepted: 20, delivered: 840 })))
    expect(belt(be.w, 'sms').props('done')).toBe(true)
    expect(belt(be.w, 'email').props('done')).toBe(false)
    expect(textOf(be.w, 'rate-sms')).toBe('done')
    expect(textOf(be.w, 'rate-email')).toBe('sending')
  })

  it('says under each how much is handled and how much is delivered', async () => {
    const be = await open()
    expect(squash(belt(be.w, 'sms').get('.dp-conveyor__count').text())).toContain('/ 1,102 handled')
    expect(belt(be.w, 'sms').get('.dp-conveyor__count > .dp-sr').text()).toBe('500')
    expect(textOf(be.w, 'delivered-sms')).toBe('480 delivered')
    expect(textOf(be.w, 'delivered-email')).toBe('440 delivered')
  })

  it('tags a channel with the 429s and the replays the statistics counted for it', async () => {
    const sms = channelRun({ retries_by_cause: { rate_limited: 2, unavailable: 0, timeout: 0, network: 0, replays: 0 } })
    const email = channelRun({ total: 968, retries_by_cause: { rate_limited: 0, unavailable: 1, timeout: 1, network: 0, replays: 1 } })
    const be = await open({ stats: runStats(sms, email) })
    expect(textOf(be.w, 'tag-sms')).toBe('2 × 429')
    expect(hook(be.w, 'tag-sms').classes()).toContain('dp-tag--alarm')
    expect(textOf(be.w, 'tag-email')).toBe('1 replayed')
    expect(hook(be.w, 'tag-email').classes()).toContain('dp-tag--cobalt')
  })
})

describe('FE6 row 3: the signal line', () => {
  it('says in words what the press is doing, with the state of the services beside it', async () => {
    const be = await open()
    expect(hook(be.w, 'signal').attributes('data-phase')).toBe('sending')
    expect(textOf(be.w, 'signal-text')).toBe('Sending. SMS up to 100/s · email up to 100/s. Consent is re-checked right before each send.')
    expect(hook(be.w, 'signal').text()).toContain('sms-service')
    expect(hook(be.w, 'signal').text()).toContain('crm')
  })

  it('turns to the jam when a channel pauses, and to the end when the run finishes', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS }, { queued: 500, accepted: 20, delivered: 440 }), { pacing: { sms: paused('2026-11-27T14:02:21.120Z'), email: running } }))
    expect(hook(be.w, 'signal').attributes('data-phase')).toBe('paused')
    expect(textOf(be.w, 'signal-text')).toContain('SMS paused')
    await push(liveSnapshot(channelCounts({ delivered: 10 }, { delivered: 5 }), { status: 'completed', completed_at: '2026-11-27T14:02:20Z' }))
    expect(hook(be.w, 'signal').attributes('data-phase')).toBe('done')
    expect(textOf(be.w, 'signal-text')).toBe(`Finished at ${clockTime('2026-11-27T14:02:20Z')}. Every message has one final state.`)
  })
})

// ---- the drawer a ticket opens
const uuid = (n: number) => `0190e000-0000-7000-8000-${String(n).padStart(12, '0')}`
const list = (rows: MessageRow[], next: string | null = null) => ({ messages: rows, next })
const dialog = (w: VueWrapper) => w.get('dialog.dp-drawer')
const drawerText = (w: VueWrapper) => squash(dialog(w).text())
const drawerTitle = (w: VueWrapper) => squash(dialog(w).get('.dp-drawer__title').text())
const asks = (be: LiveBackend) => be.served.to(MESSAGES)
/** The newest ticket on a conveyor in this state: what a person sees and clicks. */
const ticket = (w: VueWrapper, channel: 'sms' | 'email', state: 'sent' | 'sending' | 'held') => {
  const found = w.findAll(`.dp-conveyor[data-channel="${channel}"] .dp-ticket[data-state="${state}"]`).filter((t) => (t.element as HTMLElement).style.visibility !== 'hidden')
  expect(found.length, `a ${state} ticket on the ${channel} belt`).toBeGreaterThan(0)
  return found[found.length - 1]!
}
const rowsIn = (w: VueWrapper) => dialog(w).findAll('[data-lv="msg-row"]')

describe('FE6 row 3: a ticket opens the messages of its state', () => {
  const page1 = [messageRow({ id: uuid(1), first_name: 'Elif', to: '+90555*****67', attempts: 2 }), messageRow({ id: uuid(2), first_name: 'Mert', to: '+90532*****14', attempts: 1 })]

  it('a click on a handled ticket lists that channel\'s delivered messages, 20 at a time, nothing from the other channel', async () => {
    const be = await open({}, { [MESSAGES]: () => list(page1) })
    await ticket(be.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    expect(asks(be)).toEqual([`GET ${MESSAGES}?channel=sms&state=delivered&limit=20`])
    expect(dialog(be.w).attributes('open')).toBeDefined()
    expect(drawerTitle(be.w)).toBe('SMS · delivered')
    expect(rowsIn(be.w)).toHaveLength(2)
  })

  it('a ticket still filling opens the accepted messages', async () => {
    const be = await open({}, { [MESSAGES]: () => list([]) })
    // 505 handled of 1,102 at 12.5 messages a ticket: the last ticket is still filling
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS, queued: 595, delivered: 485 }, { queued: 500, accepted: 20, delivered: 440 })))
    await ticket(be.w, 'sms', 'sending').get('b').trigger('click')
    await settle()
    expect(asks(be)).toEqual([`GET ${MESSAGES}?channel=sms&state=accepted&limit=20`])
    expect(drawerTitle(be.w)).toBe('SMS · accepted')
  })

  it('a ticket held by a 429 opens the queued messages', async () => {
    const be = await open({}, { [MESSAGES]: () => list([]) })
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS, queued: 495, delivered: 585 }, { queued: 500, accepted: 20, delivered: 440 }), { pacing: { sms: paused('2026-11-27T14:02:21.120Z'), email: running } }))
    await ticket(be.w, 'sms', 'held').get('b').trigger('click')
    await settle()
    expect(asks(be)).toEqual([`GET ${MESSAGES}?channel=sms&state=queued&limit=20`])
  })

  it('each row shows who it was to (masked), its state, how many attempts it took and why it ended as it did', async () => {
    const stats = runStats(channelRun({ reasons: [reasonOf('failed', 'invalid_recipient', 'Invalid phone number or email address', 3)] }), null)
    const failed = messageRow({ id: uuid(3), state: 'failed', attempts: 1, error_code: 'invalid_recipient', first_name: 'Can', to: '+90544*****31' })
    const odd = messageRow({ id: uuid(4), state: 'failed', attempts: 3, error_code: 'something_new', first_name: 'Ece', to: '+90541*****02' })
    const be = await open({ stats }, { [MESSAGES]: () => list([...page1, failed, odd]) })
    await ticket(be.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    const [elif, , can, ece] = rowsIn(be.w)
    expect(squash(elif!.text())).toContain('Elif')
    expect(squash(elif!.text())).toContain('+90555*****67')
    expect(elif!.get('.dp-state').text()).toBe('delivered')
    expect(elif!.get('[data-lv="attempts"]').text()).toBe('2')
    expect(squash(can!.text())).toContain('Invalid phone number or email address')
    expect(can!.get('.dp-state').text()).toBe('failed')
    // A code nobody wrote words for is shown as it is, never hidden.
    expect(squash(ece!.text())).toContain('something_new')
  })

  it('pages with the cursor: Show more asks for the next 20 after the last, and is gone on the last page', async () => {
    const be = await open({}, { [MESSAGES]: (url) => (url.searchParams.get('before') === uuid(2) ? list([messageRow({ id: uuid(3) })]) : list(page1, uuid(2))) })
    await ticket(be.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    expect(rowsIn(be.w)).toHaveLength(2)
    await hook(be.w, 'more').trigger('click')
    await settle()
    expect(asks(be)[1]).toBe(`GET ${MESSAGES}?channel=sms&state=delivered&limit=20&before=${uuid(2)}`)
    expect(rowsIn(be.w)).toHaveLength(3)
    expect(has(be.w, 'more')).toBe(false)
  })

  it('has a state switch with the server\'s count of each, which lists that state of the same channel', async () => {
    const be = await open({}, { [MESSAGES]: () => list(page1) })
    await ticket(be.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    const states = dialog(be.w).findAll('[data-lv="state-filter"] button')
    expect(states.map((b) => squash(b.text()))).toEqual(['queued 600', 'sending 2', 'accepted 10', 'delivered 480', 'undelivered 4', 'failed 3', 'skipped 3'])
    expect(states.find((b) => b.attributes('aria-pressed') === 'true')?.text()).toContain('delivered')
    await states[6]!.trigger('click')
    await settle()
    expect(asks(be)[1]).toBe(`GET ${MESSAGES}?channel=sms&state=skipped&limit=20`)
    expect(drawerTitle(be.w)).toBe('SMS · skipped')
  })

  it('the state switch stays on the channel of the ticket, with that channel\'s own counts', async () => {
    const be = await open({}, { [MESSAGES]: () => list(page1) })
    await ticket(be.w, 'email', 'sent').get('b').trigger('click')
    await settle()
    const states = dialog(be.w).findAll('[data-lv="state-filter"] button')
    expect(states.map((b) => squash(b.text()))).toEqual(['queued 500', 'sending 0', 'accepted 20', 'delivered 440', 'undelivered 0', 'failed 0', 'skipped 0'])
    await states[5]!.trigger('click')
    await settle()
    expect(asks(be)[1]).toBe(`GET ${MESSAGES}?channel=email&state=failed&limit=20`)
    expect(drawerTitle(be.w)).toBe('Email · failed')
  })

  it('says so when no message is in the state, and when the list could not be read', async () => {
    const be = await open({}, { [MESSAGES]: () => list([]) })
    await ticket(be.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    expect(drawerText(be.w)).toContain('No SMS message is delivered right now.')
    const bad = await open({}, { [MESSAGES]: () => problemResponse(503, { code: 'unavailable', detail: 'The list is not available just now.' }) })
    await ticket(bad.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    expect(drawerText(bad.w)).toContain('The list is not available just now.')
    expect(has(bad.w, 'list-retry')).toBe(true)
  })

  it('a row opens the inspector inside the drawer, with a way back to the list and to the full page', async () => {
    const detail = messageDetail({ id: uuid(1) })
    const be = await open({}, { [MESSAGES]: () => list(page1), [`${MESSAGES}/${uuid(1)}`]: () => detail })
    await ticket(be.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    await rowsIn(be.w)[0]!.trigger('click')
    await settle()
    expect(be.served.to(`${MESSAGES}/${uuid(1)}`)).toHaveLength(1)
    expect(drawerTitle(be.w)).toBe('Message #0190e000')
    expect(has(be.w, 'drawer-inspector')).toBe(true)
    // The drawer holds the paper, the text and the key; the page has the rest.
    expect(dialog(be.w).findAll('[data-lv="receipt-row"]').length).toBeGreaterThan(5)
    expect(dialog(be.w).find('[data-lv="rendered"]').exists()).toBe(true)
    expect(dialog(be.w).find('[data-lv="key"]').exists()).toBe(true)
    expect(dialog(be.w).find('[data-lv="backoff"]').exists()).toBe(false)
    expect(dialog(be.w).find('.dp-drawer__head .dp-state').text()).toBe('delivered')
    expect(hook(be.w, 'full-page').attributes('href')).toBe(`/app/c/${CID}/m/${uuid(1)}`)
    await hook(be.w, 'back-to-list').trigger('click')
    await settle()
    expect(rowsIn(be.w)).toHaveLength(2)
    expect(drawerTitle(be.w)).toBe('SMS · delivered')
    expect(has(be.w, 'drawer-inspector')).toBe(false)
  })

  it('an answer for a state the person has moved on from is not shown over the one they asked for', async () => {
    let releaseFirst: (r: Response) => void = () => {}
    let n = 0
    const be = await open({}, {
      [MESSAGES]: () => (++n === 1 ? new Promise<Response>((resolve) => (releaseFirst = resolve)) : list([messageRow({ id: uuid(9), first_name: 'Selin', state: 'skipped' })])),
    })
    await ticket(be.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    await dialog(be.w).findAll('[data-lv="state-filter"] button')[6]!.trigger('click')
    await settle()
    expect(rowsIn(be.w).map((r) => squash(r.text()))[0]).toContain('Selin')
    releaseFirst(jsonResponse(list(page1)))
    await settle()
    expect(rowsIn(be.w)).toHaveLength(1)
    expect(squash(rowsIn(be.w)[0]!.text())).toContain('Selin')
  })

  it('closing the drawer forgets it: a late answer does not open it again', async () => {
    let release: (r: Response) => void = () => {}
    const be = await open({}, { [MESSAGES]: () => new Promise<Response>((resolve) => (release = resolve)) })
    await ticket(be.w, 'sms', 'sent').get('b').trigger('click')
    await settle()
    await dialog(be.w).get('[data-dp-close]').trigger('click')
    await vi.advanceTimersByTimeAsync(300) // the drawer slides out first
    await settle()
    expect(dialog(be.w).attributes('open')).toBeUndefined()
    release(jsonResponse(list(page1)))
    await settle()
    expect(rowsIn(be.w)).toHaveLength(0)
    expect(dialog(be.w).attributes('open')).toBeUndefined()
  })
})

// ================================================================== row 4
const cell = (w: VueWrapper, channel: 'sms' | 'email', state: string) => hook(w, `cell-${channel}-${state}`)
const cellValue = (w: VueWrapper, channel: 'sms' | 'email', state: string) => cell(w, channel, state).get('.dp-flap .dp-sr').text()
const STATES = ['queued', 'sending', 'accepted', 'delivered', 'undelivered', 'failed', 'skipped']

describe('FE6 row 4: every message, by state', () => {
  it('shows the seven states of each channel the campaign sends on, with the server\'s count of each', async () => {
    const be = await open()
    expect(STATES.map((s) => cellValue(be.w, 'sms', s))).toEqual(['600', '2', '10', '480', '4', '3', '3'])
    expect(STATES.map((s) => cellValue(be.w, 'email', s))).toEqual(['500', '0', '20', '440', '0', '0', '0'])
    // They stand in the order a message passes through them.
    expect(hook(be.w, 'states-sms').findAll('button').map((b) => b.attributes('data-lv'))).toEqual(STATES.map((st) => `cell-sms-${st}`))
    // Each cell names its state with the state's own pill, as everywhere else.
    expect(cell(be.w, 'sms', 'undelivered').get('.dp-state').text()).toBe('undelivered')
    expect(cell(be.w, 'sms', 'undelivered').get('.dp-state').classes()).toContain('dp-state--undelivered')
  })

  it('names each channel with how many messages it has, and draws the flow once: queued, sending, accepted, then one final state', async () => {
    const be = await open()
    expect(textOf(be.w, 'states-head')).toContain('Every message, by state')
    expect(textOf(be.w, 'states-flow')).toBe('queued → sending → accepted → one final state')
    expect(textOf(be.w, 'states-sms')).toContain('SMS')
    expect(textOf(be.w, 'states-sms')).toContain('1,102 messages')
    expect(textOf(be.w, 'states-email')).toContain('960 messages')
  })

  it('a campaign on one channel shows that channel only', async () => {
    const be = await open({ campaign: sendingCampaign({ channels: ['sms'], counts: channelCounts({ delivered: 5 }) }) })
    expect(has(be.w, 'states-sms')).toBe(true)
    expect(has(be.w, 'states-email')).toBe(false)
  })

  it('moves with the stream', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS, queued: 300, delivered: 780 }, { queued: 100, accepted: 20, delivered: 840 })))
    expect(cellValue(be.w, 'sms', 'queued')).toBe('300')
    expect(cellValue(be.w, 'sms', 'delivered')).toBe('780')
    expect(cellValue(be.w, 'email', 'delivered')).toBe('840')
  })

  it('draws a bar of the final and in-flight states per channel and says it in words for a screen reader', async () => {
    const be = await open({ campaign: completedCampaign() })
    const bar = hook(be.w, 'bar-sms')
    expect(bar.attributes('role')).toBe('img')
    expect(bar.attributes('aria-label')).toBe('SMS: 1,076 delivered, 0 in flight, 14 undelivered, 9 failed, 3 skipped, 0 queued')
    const flex = (cls: string) => bar.get(`.${cls}`).attributes('style')
    expect(flex('is-del')).toContain('flex: 1076')
    expect(flex('is-und')).toContain('flex: 14')
    expect(flex('is-fail')).toContain('flex: 9')
    expect(flex('is-skip')).toContain('flex: 3')
    // A state with nothing in it is not drawn.
    expect(bar.find('.is-acc').exists()).toBe(false)
    expect(bar.find('.is-queue').exists()).toBe(false)
  })

  it('counts what is in the air as accepted plus sending, in the bar and in its words', async () => {
    const be = await open()
    expect(hook(be.w, 'bar-sms').get('.is-acc').attributes('style')).toContain('flex: 12')
    expect(hook(be.w, 'bar-sms').attributes('aria-label')).toBe('SMS: 480 delivered, 12 in flight, 4 undelivered, 3 failed, 3 skipped, 600 queued')
  })

  it('a cell opens the messages in its state, and a state that is empty is still there as a zero, dimmed', async () => {
    const be = await open({}, { [MESSAGES]: () => list([]) })
    expect(cell(be.w, 'email', 'failed').classes()).toContain('is-zero')
    expect(cell(be.w, 'sms', 'failed').classes()).not.toContain('is-zero')
    await cell(be.w, 'sms', 'skipped').trigger('click')
    await settle()
    expect(asks(be)).toEqual([`GET ${MESSAGES}?channel=sms&state=skipped&limit=20`])
    expect(drawerTitle(be.w)).toBe('SMS · skipped')
  })
})

// ================================================================== row 5
const RUN_START = '2026-11-27T14:02:06Z'
const throughput = () =>
  runStats(
    channelRun({ rate: { bucket_seconds: 1, peak_per_second: 94, series: perSecond(RUN_START, [0, 60, 94, 90, 40]) } }),
    channelRun({ total: 968, rate: { bucket_seconds: 1, peak_per_second: 91, series: perSecond(RUN_START, [0, 91, 90, 90, 90, 12]) } }),
  )
const barsOf = (w: VueWrapper, channel: 'sms' | 'email') => w.findAll(`[data-lv="tp-bar-${channel}"]`)

describe('FE6 row 5: throughput', () => {
  it('draws a bar for every bucket of the server\'s series, per channel, each as many messages a second as it holds', async () => {
    const be = await open({ stats: throughput() })
    expect(barsOf(be.w, 'sms').map((b) => b.attributes('data-rate'))).toEqual(['0', '60', '94', '90', '40'])
    expect(barsOf(be.w, 'email').map((b) => b.attributes('data-rate'))).toEqual(['0', '91', '90', '90', '90', '12'])
    expect(barsOf(be.w, 'sms')[2]!.attributes('data-t')).toBe('2026-11-27T14:02:08.000Z')
  })

  it('draws the limit and the target of each channel from /v1/app, not a number of its own', async () => {
    const be = await open({ stats: throughput(), app: { ...liveBackend().server.app, pacing: { sms_per_sec: 100, email_per_sec: 80, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 72 } } })
    expect(textOf(be.w, 'cap-sms')).toBe('limit 100/s')
    expect(textOf(be.w, 'target-sms')).toBe('target 90/s')
    expect(textOf(be.w, 'cap-email')).toBe('limit 80/s')
    expect(textOf(be.w, 'target-email')).toBe('target 72/s')
  })

  it('draws no limit line before the app has said what the limit is', async () => {
    const be = await open({ stats: throughput() }, { '/v1/app': () => new Promise<Response>(() => {}) })
    expect(barsOf(be.w, 'sms')).toHaveLength(5)
    expect(has(be.w, 'cap-sms')).toBe(false)
  })

  it('says the busiest second at the provider, per channel, from what the provider counted, and what our own records say beside it', async () => {
    const be = await open({ stats: throughput(), provider: provider({ sms: channelStats({ max_in_any_second: 93 }), email: channelStats({ max_in_any_second: 90 }) }) })
    expect(textOf(be.w, 'busiest-sms')).toBe('SMS Busiest second at the provider: 93/s · in our records 94/s')
    expect(textOf(be.w, 'busiest-email')).toBe('Email Busiest second at the provider: 90/s · in our records 91/s')
  })

  it('says a provider that did not report did not, and still gives our own record', async () => {
    const be = await open({ stats: throughput(), provider: provider({ sms: null, email: channelStats({ max_in_any_second: 90 }) }) })
    expect(textOf(be.w, 'busiest-sms')).toBe('SMS Busiest second at the provider: not reported · in our records 94/s')
  })

  it('says the limit held when no second was above it, and that it did not when one was', async () => {
    const held = await open({ stats: throughput(), provider: provider({ sms: channelStats({ max_in_any_second: 96 }), email: channelStats({ max_in_any_second: 90 }) }) })
    expect(textOf(held.w, 's1')).toBe('Never above the limit: the busiest second was 96/s against 100/s.')
    expect(hook(held.w, 's1').classes()).not.toContain('is-over')
    mounted?.unmount()
    const broke = await open({ stats: throughput(), provider: provider({ sms: channelStats({ max_in_any_second: 104 }), email: channelStats({ max_in_any_second: 90 }) }) })
    expect(textOf(broke.w, 's1')).toBe('Over the limit: SMS reached 104/s against 100/s.')
    expect(hook(broke.w, 's1').classes()).toContain('is-over')
  })

  it('a second that reaches the limit exactly is not over it', async () => {
    const be = await open({ stats: throughput(), provider: provider({ sms: channelStats({ max_in_any_second: 100 }), email: channelStats({ max_in_any_second: 90 }) }) })
    expect(textOf(be.w, 's1')).toBe('Never above the limit: the busiest second was 100/s against 100/s.')
  })

  it('names the channel that came closest to its own limit, not the one with the biggest number', async () => {
    const stats = runStats(
      channelRun({ rate: { bucket_seconds: 1, peak_per_second: 90, series: perSecond(RUN_START, [90]) } }),
      channelRun({ rate: { bucket_seconds: 1, peak_per_second: 80, series: perSecond(RUN_START, [80]) } }),
    )
    const be = await open({
      stats,
      provider: provider({ sms: channelStats({ max_in_any_second: 88 }), email: channelStats({ max_in_any_second: 79 }) }),
      app: { ...liveBackend().server.app, pacing: { sms_per_sec: 100, email_per_sec: 80, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 72 } },
    })
    expect(textOf(be.w, 's1')).toBe('Never above the limit: the busiest second was 80/s against 80/s.')
  })

  it('names every channel that broke its limit', async () => {
    const be = await open({
      stats: throughput(),
      provider: provider({ sms: channelStats({ max_in_any_second: 104 }), email: channelStats({ max_in_any_second: 103 }) }),
    })
    expect(textOf(be.w, 's1')).toBe('Over the limit: SMS reached 104/s against 100/s, Email reached 103/s against 100/s.')
  })

  it('marks a bar that is over the limit', async () => {
    const stats = runStats(channelRun({ rate: { bucket_seconds: 1, peak_per_second: 104, series: perSecond(RUN_START, [100, 104]) } }), null)
    const be = await open({ stats })
    expect(barsOf(be.w, 'sms').map((b) => b.classes().includes('is-over'))).toEqual([false, true])
  })

  it('keeps the numbers in a table that is shown on request, the same series with the same rates', async () => {
    const be = await open({ stats: throughput() })
    expect(has(be.w, 'table')).toBe(false)
    expect(hook(be.w, 'table-toggle').attributes('aria-expanded')).toBe('false')
    expect(hook(be.w, 'table-toggle').text()).toBe('Show as table')
    await hook(be.w, 'table-toggle').trigger('click')
    expect(hook(be.w, 'table-toggle').attributes('aria-expanded')).toBe('true')
    expect(hook(be.w, 'table-toggle').text()).toBe('Hide the table')
    const rows = hook(be.w, 'table').findAll('tbody tr').map((r) => r.findAll('th, td').map((c) => squash(c.text())))
    expect(rows[0]).toEqual([clockTime('2026-11-27T14:02:06Z'), '0', '0'])
    expect(rows[2]).toEqual([clockTime('2026-11-27T14:02:08Z'), '94', '90'])
    expect(rows[5]).toEqual([clockTime('2026-11-27T14:02:11Z'), '—', '12'])
    expect(hook(be.w, 'table').find('caption').exists()).toBe(true)
    expect(hook(be.w, 'table').findAll('thead th').map((h) => h.text())).toEqual(['Second', 'SMS/s', 'Email/s'])
    await hook(be.w, 'table-toggle').trigger('click')
    expect(has(be.w, 'table')).toBe(false)
  })

  it('labels bars that are wider than a second, and shows their average per second in the bars and in the table', async () => {
    const stats = runStats(channelRun({ rate: { bucket_seconds: 5, peak_per_second: 80, series: perSecond(RUN_START, [400, 250], 5) } }), null)
    const be = await open({ stats })
    expect(textOf(be.w, 'bucket-note')).toBe('Each bar covers 5 s of the run and shows the average messages accepted a second.')
    expect(barsOf(be.w, 'sms').map((b) => b.attributes('data-rate'))).toEqual(['80', '50'])
    await hook(be.w, 'table-toggle').trigger('click')
    expect(hook(be.w, 'table').findAll('thead th').map((h) => h.text())).toEqual(['Second', 'SMS/s (average over 5 s)'])
  })

  it('says the limits when the channels have different ones', async () => {
    const be = await open({ stats: throughput(), app: { ...liveBackend().server.app, pacing: { sms_per_sec: 100, email_per_sec: 120, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 108 } } })
    expect(hook(be.w, 'plot').attributes('aria-label')).toBe('Messages accepted a second. SMS peaked at 94 a second and email at 91, against limits of SMS 100 and email 120 a second.')
  })

  it('has no note when every bar is a second', async () => {
    const be = await open({ stats: throughput() })
    expect(has(be.w, 'bucket-note')).toBe(false)
  })

  it('has a name for the chart and says in words what it shows', async () => {
    const be = await open({ stats: throughput() })
    expect(hook(be.w, 'plot').attributes('role')).toBe('img')
    expect(hook(be.w, 'plot').attributes('aria-label')).toBe('Messages accepted a second. SMS peaked at 94 a second and email at 91, against a limit of 100 a second.')
  })

  it('says when there is nothing to draw yet, and when the statistics have not been read', async () => {
    const quiet = await open({ stats: runStats(null, null) })
    expect(textOf(quiet.w, 'plot-empty')).toBe('The rate appears when the first message is accepted.')
    mounted?.unmount()
    const waiting = await open({}, { [STATS]: () => new Promise<Response>(() => {}) })
    expect(textOf(waiting.w, 'plot-empty')).toBe('Reading the run\'s statistics…')
  })

  it('draws only the channels that have sent something', async () => {
    const stats = runStats(channelRun({ rate: { bucket_seconds: 1, peak_per_second: 50, series: perSecond(RUN_START, [50, 50]) } }), null)
    const be = await open({ stats })
    expect(barsOf(be.w, 'sms')).toHaveLength(2)
    expect(barsOf(be.w, 'email')).toHaveLength(0)
  })
})

// ================================================================== row 6
const entries = (w: VueWrapper) => hook(w, 'log').findAll('[data-lv="log-item"]').map((i) => ({ time: i.get('time').text(), text: squash(i.get('span').text()), classes: i.classes() }))
const filter = async (w: VueWrapper, label: string) => {
  const b = hook(w, 'log-filter').findAll('button').find((x) => x.text() === label)
  expect(b, `a ${label} filter`).toBeDefined()
  await b!.trigger('click')
}
const UNTIL = '2026-11-27T14:02:21.120Z'

describe('FE6 row 6: the event log', () => {
  it('starts with nothing in it, and says why: it lists what changes while the page is open', async () => {
    const be = await open({ stats: runStats(channelRun({ retries: 4, retries_by_cause: { rate_limited: 0, unavailable: 4, timeout: 0, network: 0, replays: 0 } }), null) })
    expect(entries(be.w)).toEqual([])
    expect(textOf(be.w, 'log-empty')).toBe('Nothing has changed since this page opened. The log lists what changes while you watch.')
  })

  it('a pause and its end are entries with the server\'s time, newest first, in the colours of the log', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS }, { queued: 500, accepted: 20, delivered: 440 }), { at: '2026-11-27T14:02:20Z', pacing: { sms: paused(UNTIL), email: running } }))
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS }, { queued: 500, accepted: 20, delivered: 440 }), { at: '2026-11-27T14:02:22Z', pacing: { sms: running, email: running } }))
    expect(entries(be.w)).toEqual([
      { time: clockTime('2026-11-27T14:02:22Z'), text: 'sms · resumed', classes: expect.arrayContaining(['dp-log__item--ok']) },
      { time: clockTime('2026-11-27T14:02:20Z'), text: `sms · paused · the provider asked us to slow down (429) · until ${clockTimeMs(UNTIL)}`, classes: expect.arrayContaining(['dp-log__item--err']) },
    ])
    expect(has(be.w, 'log-empty')).toBe(false)
  })

  it('a status change is an entry at the time the server stamped it', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ delivered: 1076 }, { delivered: 957 }), { status: 'completed', completed_at: '2026-11-27T14:02:20Z' }))
    expect(entries(be.w)[0]).toMatchObject({ time: clockTime('2026-11-27T14:02:20Z'), text: 'campaign completed · 2,033 delivered of 2,033 sent' })
  })

  it('the retries that happened between two reads of the statistics are an entry, named for their cause', async () => {
    const be = await open()
    be.server.stats = runStats(channelRun({ retries: 2, retries_by_cause: { rate_limited: 0, unavailable: 2, timeout: 0, network: 0, replays: 0 } }), null, '2026-11-27T14:02:16Z')
    await vi.advanceTimersByTimeAsync(3000)
    await settle()
    expect(entries(be.w)).toEqual([{ time: clockTime('2026-11-27T14:02:16Z'), text: 'sms · +2 retries · 5xx or unreadable answer', classes: expect.arrayContaining(['dp-log__item--err']) }])
  })

  it('a message moving through its states is not an entry: there are none for a single message', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS, delivered: 481, accepted: 9 }, { queued: 500, accepted: 20, delivered: 440 })))
    expect(entries(be.w)).toEqual([])
  })

  it('a rise in skipped messages is an entry in the problems colour, with why', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS, skipped: 6 }, { queued: 500, accepted: 20, delivered: 440 })))
    expect(entries(be.w)[0]).toMatchObject({ text: 'sms · +3 skipped · consent withdrawn after approval', classes: expect.arrayContaining(['lv-log__warn']) })
  })

  it('filters by channel and to the problems, and All gives everything back', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS }, { queued: 500, accepted: 20, delivered: 440 }), { pacing: { sms: paused(UNTIL), email: running } }))
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS, skipped: 5 }, { queued: 500, accepted: 20, delivered: 440 }), { pacing: { sms: running, email: running } }))
    be.server.stats = runStats(channelRun(), channelRun({ total: 968, retries_by_cause: { rate_limited: 0, unavailable: 0, timeout: 1, network: 0, replays: 1 } }), '2026-11-27T14:02:30Z')
    await vi.advanceTimersByTimeAsync(3000)
    await settle()
    await push(liveSnapshot(channelCounts({ delivered: 1000 }, { delivered: 968 }), { status: 'completed', completed_at: '2026-11-27T14:02:40Z' }))
    const all = entries(be.w).map((e) => e.text)
    expect(all).toHaveLength(6)
    await filter(be.w, 'SMS')
    expect(entries(be.w).map((e) => e.text)).toEqual(all.filter((t) => t.startsWith('sms')))
    await filter(be.w, 'Email')
    expect(entries(be.w).map((e) => e.text)).toEqual(all.filter((t) => t.startsWith('email')))
    await filter(be.w, 'Problems')
    // the pause, the skips and the retries are problems; the resume, the replay and the finish are not
    expect(entries(be.w).map((e) => e.text)).toEqual(all.filter((t) => /paused|skipped|retr(y|ies)/.test(t)))
    expect(hook(be.w, 'log-filter').findAll('button').filter((b) => b.attributes('aria-pressed') === 'true').map((b) => b.text())).toEqual(['Problems'])
    await filter(be.w, 'All')
    expect(entries(be.w).map((e) => e.text)).toEqual(all)
  })

  it('says so when a filter has nothing in it', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS_COUNTS }, { queued: 500, accepted: 20, delivered: 440 }), { pacing: { sms: paused(UNTIL), email: running } }))
    await filter(be.w, 'Email')
    expect(textOf(be.w, 'log-empty')).toBe('Nothing in this view yet.')
  })

  it('a failed run is a problem: it shows under Problems, with the reason', async () => {
    const be = await open({ campaign: sendingCampaign({ status: 'approving', materialized_at: null, counts: channelCounts() }) })
    await push(liveSnapshot(channelCounts(), { status: 'failed', failure_reason: 'the audience could not be loaded after 5 attempts: crm is down' }))
    await filter(be.w, 'Problems')
    expect(entries(be.w).map((e) => e.text)).toEqual(['campaign failed · the audience could not be loaded after 5 attempts: crm is down'])
  })
})

// ================================================================== row 7
describe('FE6 row 7: a campaign that failed', () => {
  const REASON = 'the audience could not be loaded after 5 attempts: crm is down'

  it('says why in words, and what happened to the messages that were still waiting', async () => {
    const be = await open({ campaign: failedCampaign(REASON) })
    const banner = hook(be.w, 'failed')
    expect(banner.attributes('role')).toBe('alert')
    expect(squash(banner.text())).toContain('The press stopped')
    expect(squash(banner.text())).toContain(REASON)
    expect(squash(banner.text())).toContain('Nothing more was sent. Messages that were still queued were failed, so none is left waiting.')
    expect(hook(be.w, 'pill').text()).toBe('failed')
  })

  it('shows it as it happens: a campaign that fails while its messages are being queued turns the screen to the failure', async () => {
    const be = await open({ campaign: sendingCampaign({ status: 'approving', materialized_at: null, counts: channelCounts() }) })
    expect(has(be.w, 'failed')).toBe(false)
    await push(liveSnapshot(channelCounts(), { status: 'failed', failure_reason: REASON, materialized_at: null }))
    expect(squash(hook(be.w, 'failed').text())).toContain(REASON)
    expect(hook(be.w, 'signal').attributes('data-phase')).toBe('failed')
    expect(textOf(be.w, 'signal-text')).toBe('The press stopped. Nothing more was sent.')
  })

  it('does not double the full stop when the reason brings its own', async () => {
    const be = await open({ campaign: failedCampaign('the audience rule was rejected. ') })
    expect(squash(hook(be.w, 'failed').text())).toContain('Reason: the audience rule was rejected. Nothing more was sent.')
  })

  it('says so when the server did not say why', async () => {
    const be = await open({ campaign: failedCampaign('') })
    expect(squash(hook(be.w, 'failed').text())).toContain('The server did not say why.')
  })

  it('the conveyors stop and say stopped, not done, and the numbers stay on the screen', async () => {
    const be = await open({ campaign: failedCampaign(REASON, { counts: channelCounts({ failed: 600 }, { failed: 500 }) }) })
    expect(belt(be.w, 'sms').props('done')).toBe(true)
    expect(textOf(be.w, 'rate-sms')).toBe('stopped')
    expect(hook(be.w, 'rate-sms').classes()).toContain('dp-state--failed')
    expect(tile(be.w, 'Sent to providers').sub).toBe('1,100 failed')
  })

  it('offers the report and a new campaign', async () => {
    const be = await open({ campaign: failedCampaign(REASON) })
    expect(hook(be.w, 'report').attributes('href')).toBe(`/app/c/${CID}/report`)
    expect(hook(be.w, 'failed-new').attributes('href')).toBe('/app/new')
  })

  it('a campaign that did not fail has no such banner', async () => {
    const be = await open()
    expect(has(be.w, 'failed')).toBe(false)
    mounted?.unmount()
    const done = await open({ campaign: completedCampaign() })
    expect(has(done.w, 'failed')).toBe(false)
  })
})

// ================================================================== FE9
describe('Live: a campaign waiting for its time (FE9, D-023)', () => {
  // NOW is 14:02:20Z; two hours on.
  const SEND_AT = '2026-11-27T16:02:20Z'
  const waiting = (over = {}) => scheduledCampaign({ send_at: SEND_AT, counts: channelCounts(), ...over })
  const UNSCHEDULE = `POST ${PATH}/unschedule`

  it('says when it starts and how far off that is, in a state of its own: no tallies, no press', async () => {
    const be = await open({ campaign: waiting() })
    expect(textOf(be.w, 'scheduled')).toMatch(/^Starts at 27 Nov \d{2}:\d{2} \(in 2 h\)/)
    expect(textOf(be.w, 'scheduled')).toContain('Nothing has been queued')
    expect(hook(be.w, 'pill').text()).toBe('scheduled')
    expect(has(be.w, 'tallies')).toBe(false)
    expect(be.w.findAllComponents(DpConveyor)).toHaveLength(0)
    expect(be.served.to(STATS)).toHaveLength(0)
    expect(be.served.to(PROVIDER)).toHaveLength(0)
  })

  it('"in 2 h" moves with the clock of a page left open', async () => {
    const be = await open({ campaign: waiting() })
    vi.setSystemTime(new Date('2026-11-27T15:42:20Z'))
    await vi.advanceTimersByTimeAsync(15_000)
    await settle()
    expect(textOf(be.w, 'scheduled')).toContain('(in 20 min)')
  })

  it('switches to the live view on its own when the stream reports the campaign approving', async () => {
    const be = await open({ campaign: waiting() })
    await push(liveSnapshot(channelCounts({ queued: 5 }, { queued: 4 }), { status: 'approving' }))
    expect(has(be.w, 'scheduled')).toBe(false)
    expect(has(be.w, 'tallies')).toBe(true)
    expect(hook(be.w, 'pill').text()).toBe('approving')
    expect(be.served.to(STATS).length).toBeGreaterThan(0)
  })

  it('and when it reports sending', async () => {
    const be = await open({ campaign: waiting() })
    await push(liveSnapshot(channelCounts({ queued: 5, delivered: 3 }, { queued: 4 }), { status: 'sending' }))
    expect(has(be.w, 'scheduled')).toBe(false)
    expect(has(be.w, 'tallies')).toBe(true)
    expect(hook(be.w, 'pill').text()).toBe('sending')
  })

  it('Cancel schedule returns the draft and says so: not sent, and a way back to it', async () => {
    const be = await open({ campaign: waiting() }, { [UNSCHEDULE]: () => savedCampaign({ status: 'draft', version: 4, send_at: null }) })
    await hook(be.w, 'cancel-schedule').trigger('click')
    await settle()
    expect(has(be.w, 'scheduled')).toBe(false)
    expect(textOf(be.w, 'draft')).toContain('not been sent')
  })

  it('a cancel that failed says why beside the button and the campaign stays scheduled', async () => {
    const be = await open({ campaign: waiting() }, { [UNSCHEDULE]: () => problemResponse(503, { code: 'unavailable', detail: 'try later' }) })
    await hook(be.w, 'cancel-schedule').trigger('click')
    await settle()
    expect(textOf(be.w, 'cancel-error')).toBe('try later')
    expect(has(be.w, 'scheduled')).toBe(true)
  })

  it('has a link back to Campaigns', async () => {
    const be = await open({ campaign: waiting() })
    expect(hook(be.w, 'to-campaigns-scheduled').attributes('href')).toBe('/app')
  })

  it('a draft whose schedule could not start says why', async () => {
    const be = await open({ campaign: campaignOf({ status: 'draft', name: 'Taslak', failure_reason: 'schedule_audience_empty' }) })
    expect(textOf(be.w, 'draft')).toContain("Didn't start: nobody could be reached when it was time")
  })
})
