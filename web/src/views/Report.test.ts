import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { ComposeRuns, MessageRow, ProviderStats } from '@/api'
import { campaignOf } from '@/test/composeFixtures'
import { useDialogStub } from '@/test/dialog'
import { appInfo, channelCounts, channelStats } from '@/test/fixtures'
import { problemResponse } from '@/test/helpers'
import { CID, completedCampaign, failedCampaign, MESSAGES, messageDetail, messageRow, PATH, perSecond, runStats, sendingCampaign, STATS, PROVIDER, type LiveBackend } from '@/test/liveFixtures'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { composeRun, emailRun, finishedStats, reportBackend, RUNS, smsRun } from '@/test/reportFixtures'
import { clockTime } from '@/utils/time'
import Report from './Report.vue'

// FE7 on the screen: the approved app-report.html on the campaign's own statistics. Fetch is in-memory, the clock is
// the test's, and numbers paint at once (reduced motion), so a test reads the value and not a frame of the count.

const env = useFrameClock()
// Before the other hooks of this file: they run in reverse, so the screen unmounts while the dialog stub is still there.
useDialogStub()
const NOW = new Date('2026-11-27T14:03:00Z')
let mounted: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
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
      { path: '/app/c/:id/live', name: 'live', component: Stub },
      { path: '/app/c/:id/report', name: 'report', component: Report },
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
  runs: { current: ComposeRuns }
}

async function open(over: Parameters<typeof reportBackend>[0] = {}, extra: Parameters<typeof reportBackend>[1] = {}): Promise<Opened> {
  const be = reportBackend(over, extra)
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = makeRouter(`/app/c/${CID}/report`)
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
const hook = (w: VueWrapper, name: string) => find(w, `[data-rp="${name}"]`)
const has = (w: VueWrapper, name: string) => w.find(`[data-rp="${name}"]`).exists()
const textOf = (w: VueWrapper, name: string) => squash(hook(w, name).text())
/** The cells of a row or a legend read left to right: what a person sees, with a space where the layout puts one. */
const cellsOf = (el: { element: Element }) => squash(Array.from(el.element.children).map((c) => c.textContent ?? '').join(' '))
const flapOf = (el: { find(s: string): { exists(): boolean; text(): string } }) => (el.find('.dp-flap .dp-sr').exists() ? el.find('.dp-flap .dp-sr').text() : '')

// ================================================================== row 1: the claims
describe('FE7 row 1: what this run proves', () => {
  it('is a strip of the six claims of the mock, the cap once per channel, each green and each with its source', async () => {
    const be = await open()
    const strip = hook(be.w, 'claims')
    expect(strip.attributes('aria-label')).toBe('What this run proves')
    const items = strip.findAll('.rp-claim')
    expect(items.map((i) => i.attributes('data-rp'))).toEqual(['claim-cap-sms', 'claim-cap-email', 'claim-final', 'claim-duplicates', 'claim-consent', 'claim-reports'])
    expect(items.map((i) => i.attributes('data-tone'))).toEqual(['ok', 'ok', 'ok', 'ok', 'ok', 'ok'])
    expect(items.every((i) => i.find('[data-rp="claim-source"]').text().length > 0)).toBe(true)
  })

  it('says each claim with its number, as the mock does', async () => {
    const be = await open()
    expect(textOf(be.w, 'claim-cap-sms')).toContain('SMS never above 100/s · busiest second 100/s')
    expect(textOf(be.w, 'claim-final')).toContain('Every message has one final state · 2,070 of 2,070')
    expect(textOf(be.w, 'claim-duplicates')).toContain('0 duplicates across 49 retries')
    expect(textOf(be.w, 'claim-consent')).toContain('Consent re-checked at send · 3 skipped · Consent withdrawn before sending')
    expect(textOf(be.w, 'claim-reports')).toContain('2,054 delivery reports applied: signed callbacks, plus the reconciler for any lost ones · 0 arrived late')
    expect(textOf(be.w, 'claim-cap-sms')).toContain('measured at the provider · sliding 1 s window')
  })

  it('is amber, with the number, for a channel that went over its cap, and green for the other', async () => {
    const provider: ProviderStats = { sms: channelStats({ max_in_any_second: 104 }), email: channelStats({ max_in_any_second: 98 }), checked_at: '2026-11-27T14:02:21Z' }
    const be = await open({ provider })
    expect(hook(be.w, 'claim-cap-sms').attributes('data-tone')).toBe('amber')
    expect(textOf(be.w, 'claim-cap-sms')).toContain('SMS reached 104/s against a cap of 100/s')
    expect(hook(be.w, 'claim-cap-email').attributes('data-tone')).toBe('ok')
  })

  it('holds the channel to the cap /v1/app says, not one of its own', async () => {
    const be = await open({ app: appInfo({ pacing: { sms_per_sec: 50, email_per_sec: 100, headroom: 0.1, target_sms_per_sec: 45, target_email_per_sec: 90 } }) })
    expect(textOf(be.w, 'claim-cap-sms')).toContain('SMS reached 100/s against a cap of 50/s')
  })

  it('is amber when the providers could not be asked: nothing was measured, so nothing is claimed', async () => {
    const be = await open({}, { [PROVIDER]: () => problemResponse(503, { code: 'unavailable' }) })
    expect(hook(be.w, 'claim-cap-sms').attributes('data-tone')).toBe('amber')
    expect(textOf(be.w, 'claim-cap-sms')).toContain('SMS busiest second not reported by the provider · our own records show 100/s')
    expect(hook(be.w, 'claim-duplicates').attributes('data-tone')).toBe('amber')
  })

  it('is amber on the final state when a message is not final, with how many', async () => {
    const sms = smsRun({ states: { delivered: 1070, undelivered: 14, failed: 9, skipped: 3, accepted: 6 }, reports: { applied: 1084, stale: 0 } })
    const be = await open({ stats: runStats(sms, emailRun()) })
    expect(hook(be.w, 'claim-final').attributes('data-tone')).toBe('amber')
    expect(textOf(be.w, 'claim-final')).toContain('2,064 of 2,070 messages have a final state · 6 awaiting a delivery report')
  })
})

// ================================================================== row 2: the headline
const tile = (w: VueWrapper, key: string) => hook(w, `tile-${key}`)
const tileValue = (w: VueWrapper, key: string) => flapOf(tile(w, key))

describe('FE7 row 2: the headline figures', () => {
  it('are five, in the order of the mock, under "The run in numbers"', async () => {
    const be = await open()
    expect(hook(be.w, 'tiles').attributes('aria-label')).toBe('The run in numbers')
    expect(be.w.findAll('.rp-n').map((t) => t.attributes('data-rp'))).toEqual(['tile-delivered', 'tile-drain', 'tile-rate', 'tile-retries', 'tile-duplicates'])
  })

  it('delivered is of what was sent, with the share overall and per channel', async () => {
    const be = await open()
    expect(tileValue(be.w, 'delivered')).toBe('2,033')
    expect(squash(tile(be.w, 'delivered').get('[data-rp="tile-unit"]').text())).toBe('of 2,054 sent')
    expect(squash(tile(be.w, 'delivered').get('[data-rp="tile-sub"]').text())).toBe('99.0% · SMS 98.7% · Email 99.3%')
  })

  it('time to drain is from the first acceptance to the last, with each channel\'s own', async () => {
    const be = await open()
    expect(tileValue(be.w, 'drain')).toBe('12.0')
    expect(squash(tile(be.w, 'drain').get('[data-rp="tile-unit"]').text())).toBe('s')
    expect(squash(tile(be.w, 'drain').get('[data-rp="tile-sub"]').text())).toBe('SMS 12.0 s · Email 9.7 s')
  })

  it('rate is the provider\'s peak and the average, labelled', async () => {
    const be = await open()
    expect(tileValue(be.w, 'rate')).toBe('100')
    expect(squash(tile(be.w, 'rate').get('[data-rp="tile-unit"]').text())).toBe('/s peak at the provider')
    expect(squash(tile(be.w, 'rate').get('[data-rp="tile-sub"]').text())).toBe('average SMS 90.8/s · Email 99.4/s · sent ÷ time to drain')
    expect(tile(be.w, 'rate').text()).toContain('S1')
  })

  it('retries are named by cause, with the replays counted apart', async () => {
    const be = await open()
    expect(tileValue(be.w, 'retries')).toBe('49')
    expect(squash(tile(be.w, 'retries').get('[data-rp="tile-sub"]').text())).toBe('1 × 429 · 42 × 5xx or unreadable answer · 6 × timeout · 1 replayed')
  })

  it('duplicates are a zero with a ring drawn round it, and the sentence that says what it means', async () => {
    const be = await open()
    expect(tileValue(be.w, 'duplicates')).toBe('0')
    expect(tile(be.w, 'duplicates').find('.dp-circle__ring').exists()).toBe(true)
    expect(squash(tile(be.w, 'duplicates').get('[data-rp="tile-note"]').text())).toBe('Nobody got the same message twice. 49 retries and 1 replayed acknowledgement, all under the same keys.')
  })

  it('duplicates that are not zero are a number in the alarm colour with no ring, and say what happened', async () => {
    const provider: ProviderStats = { sms: channelStats({ duplicate_recipients: 2 }), email: channelStats(), checked_at: '2026-11-27T14:02:21Z' }
    const be = await open({ provider })
    expect(tileValue(be.w, 'duplicates')).toBe('2')
    expect(tile(be.w, 'duplicates').find('.dp-circle__ring').exists()).toBe(false)
    expect(tile(be.w, 'duplicates').get('.dp-flap').classes()).toContain('dp-flap--alarm')
    expect(tile(be.w, 'duplicates').text()).toContain('2 recipients received the same message more than once')
  })

  it('duplicates are unknown, a dash and not a zero, when a provider could not say', async () => {
    const be = await open({}, { [PROVIDER]: () => problemResponse(503, { code: 'unavailable' }) })
    expect(tile(be.w, 'duplicates').find('.dp-flap').exists()).toBe(false)
    expect(tile(be.w, 'duplicates').get('[data-rp="unknown"]').text()).toBe('—')
    expect(tile(be.w, 'duplicates').find('.dp-circle__ring').exists()).toBe(false)
  })
})

// ================================================================== row 3: the print run
/** The lines of a receipt as printed: a row of two spans reads "label value". */
const printed = (w: VueWrapper, channel: 'sms' | 'email') => hook(w, `receipt-${channel}`).findAll('.dp-receipt__row').map((r) => squash(r.text()))
const lineOf = (lines: string[], start: string) => {
  const found = lines.find((l) => l.startsWith(start))
  expect(found, `a line starting "${start}" among ${lines.join(' | ')}`).toBeDefined()
  return found!
}

describe('FE7 row 3: the print run', () => {
  it('is one receipt per channel, SMS first, under "Print run"', async () => {
    const be = await open()
    expect(textOf(be.w, 'press')).toContain('Print run')
    expect(printed(be.w, 'sms')[0]).toBe('SMS · print run 01')
    expect(printed(be.w, 'email')[0]).toBe('Email · print run 02')
  })

  it('names who approved it, when, and the service that took it with its mode', async () => {
    const be = await open()
    const sms = printed(be.w, 'sms')
    expect(lineOf(sms, 'approved')).toBe(`approved Elif K. · ${clockTime('2026-11-27T14:02:05Z')}`)
    expect(lineOf(sms, 'provider')).toBe('provider sms-service · mock')
    expect(lineOf(printed(be.w, 'email'), 'provider')).toBe('provider email-service · mock')
  })

  it('the SMS funnel is the states: 1,102 queued, 3 skipped, 9 failed at send, 1,090 sent, 14 undelivered, 1,076 delivered, 98.7 %', async () => {
    const be = await open()
    const sms = printed(be.w, 'sms')
    expect(lineOf(sms, 'queued at approval')).toBe('queued at approval 1,102')
    expect(lineOf(sms, 'skipped · consent')).toBe('skipped · consent − 3')
    expect(lineOf(sms, 'failed at send')).toBe('failed at send · invalid_recipient − 9')
    expect(lineOf(sms, 'sent ·')).toBe('sent · accepted by a provider 1,090')
    expect(lineOf(sms, 'undelivered −')).toBe('undelivered − 14')
    expect(lineOf(sms, 'delivered 1,076')).toBe('delivered 1,076')
    expect(lineOf(sms, 'delivery rate')).toBe('delivery rate 98.7 %')
    expect(lineOf(sms, '1,076 of 1,090 sent')).toBe('1,076 of 1,090 sent · every one of 1,102 has a final state')
  })

  it('lists the failures by reason with the server\'s labels, the retries by cause and the replays', async () => {
    const be = await open()
    const sms = printed(be.w, 'sms')
    expect(lineOf(sms, 'Failures by reason')).toBe('Failures by reason 26')
    expect(sms).toContain('failed · Invalid phone number or email address 9')
    expect(sms).toContain('undelivered · Phone unreachable (switched off or out of coverage) 14')
    expect(lineOf(sms, 'Retries by cause')).toBe('Retries by cause 37')
    expect(sms).toContain('5xx or unreadable answer 31')
    expect(lineOf(printed(be.w, 'email'), 'replayed')).toBe('replayed · answer lost 1')
  })

  it('has its pacing and its latency', async () => {
    const be = await open()
    const sms = printed(be.w, 'sms')
    expect(lineOf(sms, 'time to drain')).toBe('time to drain 12.0 s')
    expect(lineOf(sms, 'average rate')).toBe('average rate 90.8/s')
    expect(lineOf(sms, 'peak at the provider')).toBe('peak at the provider · limit 100/s 100/s')
    expect(lineOf(sms, 'queued → accepted')).toBe('queued → accepted 140 ms / 620 ms / 1.8 s')
    expect(lineOf(sms, 'accepted → delivered')).toBe('accepted → delivered 1.1 s / 2.4 s / 3.9 s')
  })

  it('has the zero of its duplicates ringed once printed, and "Reprint" feeds the paper again', async () => {
    const be = await open()
    const zero = hook(be.w, 'receipt-sms').get('[data-rp="receipt-zero"]')
    expect(zero.text()).toBe('0')
    expect(zero.find('.dp-circle__ring').exists()).toBe(true)
    await hook(be.w, 'reprint').trigger('click')
    await settle()
    expect(hook(be.w, 'receipt-sms').get('[data-rp="receipt-zero"]').find('.dp-circle__ring').exists()).toBe(true)
  })

  it('draws the funnel card to scale, each bar a share of what was queued, each loss in words', async () => {
    const be = await open()
    const sms = hook(be.w, 'funnel-sms')
    const steps = sms.findAll('[data-rp="funnel-step"]')
    expect(steps.map((s) => s.attributes('data-key'))).toEqual(['queued', 'sent', 'delivered'])
    expect(steps.map((s) => squash(s.get('span').text()))).toEqual(['queued at approval', 'sent · accepted by a provider', 'delivered'])
    expect(steps.map((s) => s.get('[data-rp="funnel-bar"]').attributes('style'))).toEqual(['width: 100%;', 'width: 98.91%;', 'width: 97.64%;'])
    expect(steps.map((s) => squash(s.get('[data-rp="funnel-n"]').text()))).toEqual(['1,102', '1,090', '1,076'])
    expect(sms.findAll('[data-rp="funnel-drop"]').map((d) => squash(d.text()))).toEqual([
      '↳ 3 skipped · Consent withdrawn before sending',
      '↳ 9 failed at send · Invalid phone number or email address',
      '↳ 14 undelivered · Phone unreachable (switched off or out of coverage)',
    ])
    expect(hook(be.w, 'funnel-email').findAll('[data-rp="funnel-drop"]')[0]!.text()).toContain('none skipped')
  })

  it('draws the retries by cause as one bar per channel in proportion, with a legend that adds both channels up', async () => {
    const be = await open()
    const sms = hook(be.w, 'retries-sms')
    // The browser writes `flex: 31` as `flex: 31 1 0%`, so it is the weight that is read.
    const weight = (el: { attributes(name: string): string | undefined }) => Number(/flex: (\d+)/.exec(el.attributes('style') ?? '')?.[1])
    expect(sms.findAll('[data-cause]').map((i) => [i.attributes('data-cause'), weight(i)])).toEqual([
      ['rate_limited', 1],
      ['unavailable', 31],
      ['timeout', 5],
    ])
    // Email's shorter bar is left empty at its end, so the two bars share a scale: 12 of 37.
    expect(hook(be.w, 'retries-email').findAll('[data-cause]').map(weight)).toEqual([11, 1])
    expect(weight(hook(be.w, 'retries-email').get('.rp-c-none'))).toBe(25)
    expect(sms.get('[role="img"]').attributes('aria-label')).toBe('SMS retries: 1 after a 429, 31 after a 5xx or unreadable answer, 5 after a timeout')
    expect(cellsOf(sms)).toBe('SMS 37')
    expect(cellsOf(hook(be.w, 'retries-legend'))).toBe('429 1 5xx or unreadable answer 42 timeout 6')
    expect(textOf(be.w, 'retries')).toContain('49 retries')
    expect(textOf(be.w, 'retries')).toContain('1 came back as a replay')
  })

  it('says no retries were needed when there were none', async () => {
    const calm = (r: ReturnType<typeof smsRun>) => ({ ...r, retries: 0, retries_by_cause: { rate_limited: 0, unavailable: 0, timeout: 0, network: 0, replays: 0 } })
    const be = await open({ stats: runStats(calm(smsRun()), calm(emailRun())) })
    expect(textOf(be.w, 'retries')).toContain('No retries were needed')
  })
})

// ================================================================== row 4: the rate against the limit
const barsOf = (w: VueWrapper, channel: 'sms' | 'email') => w.findAll(`[data-lv="tp-bar-${channel}"]`)

describe('FE7 row 4: the rate against the limit', () => {
  it('is titled as the mock titles it, with the shared chart under it', async () => {
    const be = await open()
    expect(be.w.get('[data-lv="throughput"] .dp-card__title').text()).toBe('Rate against the limit')
    expect(barsOf(be.w, 'sms')).toHaveLength(12)
    expect(barsOf(be.w, 'email')).toHaveLength(10)
  })

  it('draws a bar for every second the server counted, and the second the 429 paused is a bar of nothing', async () => {
    const be = await open()
    expect(barsOf(be.w, 'sms').map((b) => b.attributes('data-rate'))).toEqual(['100', '100', '100', '100', '100', '0', '100', '100', '100', '100', '100', '90'])
  })

  it('draws the limit and the target of each channel from /v1/app', async () => {
    const be = await open()
    expect(squash(be.w.get('[data-lv="cap-sms"]').text())).toBe('limit 100/s')
    expect(squash(be.w.get('[data-lv="target-sms"]').text())).toBe('target 90/s')
    expect(squash(be.w.get('[data-lv="cap-email"]').text())).toBe('limit 100/s')
  })

  it('says the busiest second at the provider and in our records, and whether the limit held', async () => {
    const be = await open()
    expect(squash(be.w.get('[data-lv="busiest-sms"]').text())).toContain('Busiest second at the provider: 100/s · in our records 100/s')
    expect(squash(be.w.get('[data-lv="s1"]').text())).toBe('Never above the limit: the busiest second was 100/s against 100/s.')
  })

  it('says over the limit, in the alarm colour, when a provider counted more than the cap', async () => {
    const provider: ProviderStats = { sms: channelStats({ max_in_any_second: 104 }), email: channelStats({ max_in_any_second: 98 }), checked_at: '2026-11-27T14:02:21Z' }
    const be = await open({ provider })
    expect(squash(be.w.get('[data-lv="s1"]').text())).toBe('Over the limit: SMS reached 104/s against 100/s.')
    expect(be.w.get('[data-lv="s1"]').classes()).toContain('is-over')
  })

  it('"Show as table" gives the same seconds as numbers, a row per second and a column per channel', async () => {
    const be = await open()
    expect(be.w.find('[data-lv="table"]').exists()).toBe(false)
    await be.w.get('[data-lv="table-toggle"]').trigger('click')
    const rows = be.w.findAll('[data-lv="table"] tbody tr')
    expect(rows).toHaveLength(12)
    expect(be.w.findAll('[data-lv="table"] thead th').map((th) => th.text())).toEqual(['Second', 'SMS/s', 'Email/s'])
    expect(rows[5]!.findAll('td').map((td) => td.text())).toEqual(['0', '100'])
    expect(rows[11]!.findAll('td').map((td) => td.text())).toEqual(['90', '—'])
  })

  it('says what a bar covers when the buckets are wider than a second, and the table\'s heading says it too', async () => {
    const wide = (r: ReturnType<typeof smsRun>, counts: number[]) => ({ ...r, rate: { bucket_seconds: 2, peak_per_second: 100, series: perSecond('2026-11-27T14:02:06Z', counts, 2) } })
    const be = await open({ stats: runStats(wide(smsRun(), [200, 200, 200]), wide(emailRun(), [200, 200])) })
    expect(squash(be.w.get('[data-lv="bucket-note"]').text())).toBe('Each bar covers 2 s of the run and shows the average messages accepted a second.')
    await be.w.get('[data-lv="table-toggle"]').trigger('click')
    expect(be.w.findAll('[data-lv="table"] thead th').map((th) => th.text())).toEqual(['Second', 'SMS/s (average over 2 s)', 'Email/s (average over 2 s)'])
  })
})

// ================================================================== row 5: not delivered, by reason
const uuid = (n: number) => `0190e000-0000-7000-8000-${String(n).padStart(12, '0')}`
const list = (rows: MessageRow[], next: string | null = null) => ({ messages: rows, next })
const dialog = (w: VueWrapper) => w.get('dialog.dp-drawer')
const drawerText = (w: VueWrapper) => squash(dialog(w).text())
const drawerTitle = (w: VueWrapper) => squash(dialog(w).get('.dp-drawer__title').text())
const rowsIn = (w: VueWrapper) => dialog(w).findAll('[data-lv="msg-row"]')
const reasonRowsOf = (w: VueWrapper) => hook(w, 'reasons').findAll('[data-rp="reason-row"]')
const reasonRow = (w: VueWrapper, key: string) => hook(w, 'reasons').get(`[data-key="${key}"]`)

describe('FE7 row 5: not delivered, by reason', () => {
  it('lists every reason of both channels, the biggest first, with its channel, its words and its count', async () => {
    const be = await open()
    expect(reasonRowsOf(be.w).map(cellsOf)).toEqual([
      'sms Phone unreachable (switched off or out of coverage) 14',
      'sms Invalid phone number or email address 9',
      'email Email bounced (the address does not exist or cannot receive mail) 7',
      'email Invalid phone number or email address 4',
      'sms Consent withdrawn before sending 3',
    ])
  })

  it('says how many of how many, on one scale', async () => {
    const be = await open()
    expect(textOf(be.w, 'reasons-count')).toBe('37 of 2,070')
    const widths = reasonRowsOf(be.w).map((r) => r.get('.rp-bar__t i').attributes('style'))
    expect(widths[0]).toContain('width: 100%')
    expect(widths[4]).toContain('width: 21.4')
  })

  it('explains a 422, an undelivered message and a skipped one, naming who approved', async () => {
    const be = await open()
    const note = textOf(be.w, 'reasons-note')
    expect(note).toContain('A message the provider refuses for good (a 422) is never retried: a bad number stays bad.')
    expect(note).toContain('Skipped messages never reached a provider; their consent was withdrawn after Elif K. approved.')
  })

  it('has nothing to explain, and says so, when everything that was sent was delivered', async () => {
    const clean = (r: ReturnType<typeof smsRun>, n: number) => ({ ...r, total: n, states: { delivered: n }, reasons: [], reports: { applied: n, stale: 0 } })
    const be = await open({ stats: runStats(clean(smsRun(), 100), clean(emailRun(), 80)) })
    expect(reasonRowsOf(be.w)).toHaveLength(0)
    expect(textOf(be.w, 'reasons-none')).toContain('Every message that was sent was delivered')
    expect(textOf(be.w, 'reasons-count')).toBe('0 of 180')
  })

  describe('a reason opens its messages in a drawer', () => {
    const invalid = () => [
      messageRow({ id: uuid(1), state: 'failed', error_code: 'invalid_recipient', first_name: 'Can', to: '+90544*****31', attempts: 1 }),
      messageRow({ id: uuid(2), state: 'failed', error_code: 'too_many_tries', first_name: 'Ece', to: '+90541*****02', attempts: 6 }),
      messageRow({ id: uuid(3), state: 'failed', error_code: 'invalid_recipient', first_name: 'Mert', to: '+90532*****14', attempts: 1 }),
    ]

    it('lists that channel\'s messages in that state with that code, and no other', async () => {
      const be = await open({}, { [MESSAGES]: () => list(invalid()) })
      await reasonRow(be.w, 'sms:failed:invalid_recipient').trigger('click')
      await settle()
      expect(be.served.to(MESSAGES)).toEqual([`GET ${MESSAGES}?channel=sms&state=failed&limit=200`])
      expect(dialog(be.w).attributes('open')).toBeDefined()
      expect(drawerTitle(be.w)).toBe('SMS · failed · Invalid phone number or email address')
      expect(rowsIn(be.w).map((r) => squash(r.text()))).toEqual([
        expect.stringContaining('Can'),
        expect.stringContaining('Mert'),
      ])
      expect(drawerText(be.w)).not.toContain('Ece')
    })

    it('opens the undelivered and the skipped of the other reasons the same way', async () => {
      const be = await open({}, { [MESSAGES]: () => list([]) })
      await reasonRow(be.w, 'email:undelivered:bounced').trigger('click')
      await settle()
      expect(be.served.to(MESSAGES)).toEqual([`GET ${MESSAGES}?channel=email&state=undelivered&limit=200`])
      expect(drawerTitle(be.w)).toBe('Email · undelivered · Email bounced (the address does not exist or cannot receive mail)')
    })

    it('says how many it is looking for, and offers every message in that state instead of the state switch', async () => {
      const be = await open({}, { [MESSAGES]: () => list(invalid()) })
      await reasonRow(be.w, 'sms:failed:invalid_recipient').trigger('click')
      await settle()
      expect(drawerText(be.w)).toContain('9 messages ended failed with invalid_recipient')
      expect(dialog(be.w).find('[data-lv="state-filter"]').exists()).toBe(false)
      await dialog(be.w).get('[data-lv="all-in-state"]').trigger('click')
      await settle()
      expect(be.served.to(MESSAGES)[1]).toBe(`GET ${MESSAGES}?channel=sms&state=failed&limit=20`)
      expect(drawerTitle(be.w)).toBe('SMS · failed')
      expect(rowsIn(be.w)).toHaveLength(3)
    })

    it('says so when the list holds none of that reason, and when it could not be read', async () => {
      const be = await open({}, { [MESSAGES]: () => list([]) })
      await reasonRow(be.w, 'sms:failed:invalid_recipient').trigger('click')
      await settle()
      expect(drawerText(be.w)).toContain('No SMS message ended failed with invalid_recipient.')
      const bad = await open({}, { [MESSAGES]: () => problemResponse(503, { code: 'unavailable', detail: 'The list is not available just now.' }) })
      await reasonRow(bad.w, 'sms:failed:invalid_recipient').trigger('click')
      await settle()
      expect(drawerText(bad.w)).toContain('The list is not available just now.')
    })

    it('a row opens the inspector inside the drawer, and the full page is the inspector route', async () => {
      const detail = messageDetail({ id: uuid(1), state: 'failed', error_code: 'invalid_recipient' })
      const be = await open({}, { [MESSAGES]: () => list(invalid()), [`${MESSAGES}/${uuid(1)}`]: () => detail })
      await reasonRow(be.w, 'sms:failed:invalid_recipient').trigger('click')
      await settle()
      await rowsIn(be.w)[0]!.trigger('click')
      await settle()
      expect(be.served.to(`${MESSAGES}/${uuid(1)}`)).toHaveLength(1)
      expect(drawerTitle(be.w)).toBe('Message #0190e000')
      expect(dialog(be.w).find('[data-lv="receipt-row"]').exists()).toBe(true)
      expect(dialog(be.w).get('[data-lv="full-page"]').attributes('href')).toBe(`/app/c/${CID}/m/${uuid(1)}`)
      await dialog(be.w).get('[data-lv="back-to-list"]').trigger('click')
      await settle()
      expect(drawerTitle(be.w)).toBe('SMS · failed · Invalid phone number or email address')
      expect(rowsIn(be.w)).toHaveLength(2)
    })
  })
})

// ================================================================== row 6: how the campaign was drafted
describe('FE7 row 6: how this campaign was drafted', () => {
  it('lists the compose runs oldest first with their kind, how they ended, turns, repairs, tokens and time', async () => {
    const be = await open()
    const rows = hook(be.w, 'drafting').findAll('[data-rp="draft-row"]')
    expect(rows).toHaveLength(3)
    const cells = (i: number) => rows[i]!.findAll('td').map((td) => squash(td.text()))
    expect(cells(0)).toEqual([`Brief · Elif K. · ${clockTime('2026-11-27T13:40:00Z')}`, 'asked a question', '2', '0', '5,210 in · 1,034 out', '4,800', '4.1 s'])
    expect(cells(1)[0]).toContain('Answer')
    expect(cells(2)).toEqual([`Refine · Elif K. · ${clockTime('2026-11-27T13:52:10Z')}`, 'drafted a proposal', '2', '1', '1,900 in · 700 out', '5,200', '6.2 s'])
  })

  it('says the proposals were validated and how many repairs it took, and adds the runs up', async () => {
    const be = await open()
    expect(textOf(be.w, 'draft-sentence')).toBe('Every proposal was validated by the backend before it was saved; 1 repair was needed.')
    expect(textOf(be.w, 'draft-totals')).toBe('3 runs · 7 turns · 12,320 tokens in · 2,768 out · 14,800 read from the cache')
  })

  it('shows the cache reads as their own column, so what the cache served is not counted as input', async () => {
    const be = await open()
    expect(hook(be.w, 'drafting').findAll('thead th').map((th) => th.text())).toEqual(['Run', 'Ended', 'Turns', 'Repairs', 'Tokens', 'Cache reads', 'Time'])
  })

  it('says a campaign nobody asked Claude about was written by hand', async () => {
    const be = await open({ runs: { runs: [] } })
    expect(textOf(be.w, 'draft-empty')).toBe('Drafted by hand: no compose run is on record for this campaign.')
    expect(has(be.w, 'draft-sentence')).toBe(false)
  })

  it('says the record could not be read, rather than saying it was written by hand', async () => {
    const be = await open({}, { [RUNS]: () => problemResponse(503, { code: 'unavailable', detail: 'try again' }) })
    expect(textOf(be.w, 'draft-error')).toContain('The record of the compose runs could not be read')
    expect(has(be.w, 'draft-empty')).toBe(false)
  })

  it('a run that failed says so with its code', async () => {
    const be = await open({ runs: { runs: [composeRun({ end: 'failed', failure_code: 'max_turns' })] } })
    expect(hook(be.w, 'drafting').get('[data-rp="draft-row"]').text()).toContain('failed · max_turns')
  })
})

// ================================================================== row 7: a campaign still sending
describe('FE7 row 7: a campaign that has not finished', () => {
  const partial = () => {
    const sms = smsRun({ states: { queued: 300, sending: 5, accepted: 20, delivered: 700, undelivered: 14, failed: 9, skipped: 3 }, reports: { applied: 714, stale: 0 }, timing: { first_queued: '2026-11-27T14:02:06Z', first_accepted: '2026-11-27T14:02:06.2Z', last_accepted: '2026-11-27T14:02:12.2Z', last_finished: null } })
    return { campaign: sendingCampaign(), stats: runStats(sms, emailRun()) }
  }

  it('says it is still sending, with a link to the live send', async () => {
    const be = await open(partial())
    expect(textOf(be.w, 'sending')).toContain('This campaign is still sending')
    expect(hook(be.w, 'to-live').attributes('href')).toBe(`/app/c/${CID}/live`)
    expect(hook(be.w, 'pill').text()).toBe('sending')
  })

  it('shows the partial numbers, and labels them partial', async () => {
    const be = await open(partial())
    expect(printed(be.w, 'sms')[0]).toBe('SMS · print run 01 · partial')
    expect(squash(tile(be.w, 'delivered').get('[data-rp="tile-unit"]').text())).toContain('so far')
    expect(textOf(be.w, 'claim-duplicates')).toContain('so far')
    expect(hook(be.w, 'claim-final').attributes('data-tone')).toBe('amber')
    expect(tile(be.w, 'duplicates').find('.dp-circle__ring').exists()).toBe(false)
  })

  it('the header says sending began and has not ended', async () => {
    const be = await open(partial())
    expect(textOf(be.w, 'sub')).toContain(`Approved by Elif K. at ${clockTime('2026-11-27T14:02:05Z')} · sending since ${clockTime('2026-11-27T14:02:06.2Z')} · still running`)
  })

  it('"Read again" reads the numbers again, and the banner is gone once the campaign has finished', async () => {
    const be = await open(partial())
    be.server.campaign = completedCampaign()
    be.server.stats = finishedStats()
    await hook(be.w, 'read-again').trigger('click')
    await settle()
    expect(be.served.to(STATS)).toHaveLength(2)
    expect(has(be.w, 'sending')).toBe(false)
    expect(hook(be.w, 'pill').text()).toBe('completed')
    expect(printed(be.w, 'sms')[0]).toBe('SMS · print run 01')
  })

  it('a campaign still being queued says the numbers will come, once, and has nothing else to show', async () => {
    const be = await open({ campaign: sendingCampaign({ status: 'approving', materialized_at: null, counts: channelCounts() }), stats: runStats(null, null) })
    expect(textOf(be.w, 'sending')).toContain('The numbers will appear as soon as the first message has been queued')
    expect(textOf(be.w, 'sending')).not.toContain('partial')
    expect(has(be.w, 'nothing')).toBe(false)
    expect(has(be.w, 'claims')).toBe(false)
    expect(has(be.w, 'press')).toBe(false)
  })

  it('a finished campaign has no such banner and no "partial"', async () => {
    const be = await open()
    expect(has(be.w, 'sending')).toBe(false)
    expect(printed(be.w, 'sms')[0]).not.toContain('partial')
  })
})

// ================================================================== the header, and the other states
describe('FE7: the header', () => {
  it('says whose campaign it is, who approved it, when sending began and the last delivery report, and the status', async () => {
    const be = await open()
    expect(textOf(be.w, 'name')).toBe('Sepet hatırlatma · %30')
    expect(hook(be.w, 'name').attributes('lang')).toBe('tr')
    expect(textOf(be.w, 'sub')).toContain(`Approved by Elif K. at ${clockTime('2026-11-27T14:02:05Z')} · sending ${clockTime('2026-11-27T14:02:06.2Z')} → last delivery report ${clockTime('2026-11-27T14:02:20Z')}`)
    expect(hook(be.w, 'pill').text()).toBe('completed')
    expect(hook(be.w, 'pill').classes()).toContain('dp-status--completed')
  })

  it('links back to the live send and on to the campaigns', async () => {
    const be = await open()
    expect(hook(be.w, 'live-link').attributes('href')).toBe(`/app/c/${CID}/live`)
    expect(hook(be.w, 'campaigns-link').attributes('href')).toBe('/app')
  })
})

describe('FE7: the other states of the page', () => {
  it('a draft was never sent: it says so and points back to the draft, with no numbers', async () => {
    const be = await open({ campaign: campaignOf({ status: 'draft', name: 'Taslak' }) })
    expect(textOf(be.w, 'draft')).toContain('not been sent')
    expect(hook(be.w, 'to-draft').attributes('href')).toBe(`/app/c/${CID}/review`)
    expect(has(be.w, 'claims')).toBe(false)
    expect(be.served.to(STATS)).toEqual([])
  })

  it('a campaign that failed says why, in the server\'s words, and still shows what happened', async () => {
    const be = await open({ campaign: failedCampaign('the audience rule was rejected: city: not a known field') })
    expect(textOf(be.w, 'failed')).toContain('The press stopped')
    expect(textOf(be.w, 'failed')).toContain('Reason: the audience rule was rejected: city: not a known field.')
    expect(hook(be.w, 'pill').text()).toBe('failed')
    expect(has(be.w, 'claims')).toBe(true)
  })

  it('a campaign with nobody to send to says so instead of a page of zeros', async () => {
    const be = await open({ campaign: completedCampaign({ counts: channelCounts() }), stats: runStats(null, null) })
    expect(textOf(be.w, 'nothing')).toContain('Nothing was queued')
    expect(has(be.w, 'claims')).toBe(false)
    expect(has(be.w, 'press')).toBe(false)
  })

  it('a campaign that is not there says so, with a way back, and shows no numbers', async () => {
    const be = await open({}, { [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'campaign not found' }) })
    expect(textOf(be.w, 'load-error')).toContain('campaign not found')
    expect(hook(be.w, 'to-campaigns').attributes('href')).toBe('/app')
    expect(has(be.w, 'claims')).toBe(false)
  })

  it('statistics that could not be read say so, with a way to try again, and claim nothing', async () => {
    const be = await open({}, { [STATS]: () => problemResponse(503, { code: 'unavailable', detail: 'try again' }) })
    expect(textOf(be.w, 'stats-error')).toContain('The numbers of this run could not be read')
    expect(has(be.w, 'claims')).toBe(false)
    expect(be.served.to(STATS)).toHaveLength(1)
    await hook(be.w, 'stats-retry').trigger('click')
    await settle()
    expect(be.served.to(STATS)).toHaveLength(2)
  })
})
