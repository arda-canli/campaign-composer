import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { useDialogStub } from '@/test/dialog'
import { audienceOf, EMAIL_LANGUAGES, PEOPLE, SMS_LANGUAGES } from '@/test/languageFixtures'
import { CID, completedCampaign, runStats, sendingCampaign } from '@/test/liveFixtures'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { emailRun, reportBackend, smsRun } from '@/test/reportFixtures'
import Report from './Report.vue'

// D-024 and the people count on the report: people are not messages, each channel splits by language, and a
// campaign that was scheduled shows its estimate beside what was counted when it started.

const env = useFrameClock()
useDialogStub()
let mounted: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-28T14:03:00Z'))
  setReduced(true)
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

async function open(over: Parameters<typeof reportBackend>[0] = {}) {
  const be = reportBackend(over)
  const pinia = createPinia()
  setActivePinia(pinia)
  const Stub = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Stub },
      { path: '/app/c/:id/review', name: 'review', component: Stub },
      { path: '/app/c/:id/live', name: 'live', component: Stub },
      { path: '/app/c/:id/report', name: 'report', component: Report },
      { path: '/app/c/:id/m/:mid', name: 'message', component: Stub },
    ],
  })
  void router.push(`/app/c/${CID}/report`)
  await router.isReady()
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
  return { ...be, w: mounted }
}

const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const hook = (w: VueWrapper, name: string) => {
  const found = w.find(`[data-rp="${name}"]`)
  expect(found.exists(), `a [data-rp="${name}"] on the screen`).toBe(true)
  return found
}
const has = (w: VueWrapper, name: string) => w.find(`[data-rp="${name}"]`).exists()
const textOf = (w: VueWrapper, name: string) => squash(hook(w, name).text())

const stats = (over: { people?: typeof PEOPLE; sms?: ReturnType<typeof smsRun>; email?: ReturnType<typeof emailRun> } = {}) =>
  runStats(over.sms ?? smsRun({ languages: SMS_LANGUAGES }), over.email ?? emailRun({ languages: EMAIL_LANGUAGES }), '2026-11-27T14:02:21Z', over.people ?? PEOPLE)

describe('people and messages', () => {
  it('the people row counts customers once, each number the server\'s, and says it is not the messages', async () => {
    const { w } = await open({ stats: stats() })
    expect(textOf(w, 'people-head')).toBe('People · each customer counted once')
    expect(textOf(w, 'people-targeted')).toBe('1,284 targeted')
    expect(textOf(w, 'people-sent')).toBe('1,247 sent')
    expect(textOf(w, 'people-delivered')).toBe('1,201 delivered')
    expect(textOf(w, 'people-note')).toContain('One person with an SMS and an email is one person here and two messages in the numbers above.')
    expect(textOf(w, 'messages-head')).toBe('Messages · every SMS and email counted on its own')
  })

  it('while the campaign is still sending the people are partial, and say so', async () => {
    const { w } = await open({ campaign: sendingCampaign(), stats: stats() })
    expect(textOf(w, 'people-head')).toBe('People · each customer counted once · so far')
  })

  it('zero is a number the server gave (a campaign that queued nobody has nothing to report instead)', async () => {
    const { w } = await open({ stats: stats({ people: { targeted: 5, sent: 0, delivered: 0 } }) })
    expect(textOf(w, 'people-sent')).toBe('0 sent')
  })
})

describe('the language split', () => {
  it('lists each channel\'s languages with the messages, the sent and the delivered, and what was lost', async () => {
    const { w } = await open({ stats: stats() })
    const rows = (channel: string) => w.findAll(`[data-rp="languages-${channel}"] [data-rp="language-row"]`).map((r) => squash(r.text()))
    expect(rows('sms')).toEqual(['Turkish 1,000 messages · 990 sent · 978 delivered · 7 failed · 3 skipped', 'English 102 messages · 100 sent · 98 delivered · 2 failed'])
    expect(rows('email')).toEqual(['Turkish 868 messages · 866 sent · 861 delivered · 2 failed', 'English 100 messages · 98 sent · 96 delivered · 2 failed'])
  })

  it('a message with no recorded language is its own line, not folded into Turkish', async () => {
    const sms = smsRun({ languages: [...SMS_LANGUAGES, { language: null, total: 3, states: { skipped: 3 } }] })
    const { w } = await open({ stats: stats({ sms }) })
    expect(w.findAll('[data-rp="languages-sms"] [data-rp="language-row"]').map((r) => squash(r.text())).at(-1)).toBe('No language recorded 3 messages · 0 sent · 0 delivered · 3 skipped')
  })

  it('no card when the server sent no split (nothing is invented from the totals)', async () => {
    const { w } = await open({ stats: stats({ sms: smsRun({ languages: [] }), email: emailRun({ languages: [] }) }) })
    expect(has(w, 'languages')).toBe(false)
  })

  it('a channel without messages has no block, and the split of the other is still there', async () => {
    const { w } = await open({ stats: runStats(smsRun({ languages: SMS_LANGUAGES }), null, '2026-11-27T14:02:21Z', PEOPLE) })
    expect(has(w, 'languages-sms')).toBe(true)
    expect(has(w, 'languages-email')).toBe(false)
  })
})

describe('a campaign that was scheduled', () => {
  const scheduledEstimate = audienceOf({ total: 1300, sms: 1150, email: 1000 })
  const counted = audienceOf({ total: 1284, sms: 1102, email: 968 })

  it('shows what was estimated when it was scheduled beside what was counted when it started', async () => {
    const { w } = await open({ campaign: completedCampaign({ scheduled_audience: scheduledEstimate, audience: counted }), stats: stats() })
    expect(textOf(w, 'estimate')).toContain('Estimated at scheduling: 1,300 · Counted at start: 1,284')
    expect(textOf(w, 'estimate-channels')).toBe('SMS 1,150 → 1,102 · Email 1,000 → 968')
  })

  it('says nothing of an estimate for a campaign that was sent at once', async () => {
    const { w } = await open({ campaign: completedCampaign({ scheduled_audience: null, audience: counted }), stats: stats() })
    expect(has(w, 'estimate')).toBe(false)
  })

  it('when the start count was not kept, it says so instead of a number', async () => {
    const { w } = await open({ campaign: completedCampaign({ scheduled_audience: scheduledEstimate, audience: null }), stats: stats() })
    expect(textOf(w, 'estimate')).toContain('Estimated at scheduling: 1,300 · Counted at start: not recorded')
    expect(has(w, 'estimate-channels')).toBe(false)
  })
})
