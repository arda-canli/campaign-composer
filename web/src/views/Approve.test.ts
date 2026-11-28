import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { AppInfo, Campaign, Snapshot } from '@/api'
import DpConveyor from '@/components/ds/DpConveyor.vue'
import { useApprovalStore } from '@/stores/approval'
import { useSessionStore } from '@/stores/session'
import { campaignOf, checkOf, savedCampaign } from '@/test/composeFixtures'
import {
  APPROVE,
  approveBackend,
  approvedCampaign,
  CID,
  conflict,
  issue,
  notApprovable,
  PATH,
  scheduledCampaign,
  TOO_LONG_SMS,
  UNSCHEDULE,
  warning,
  type DraftBackend,
} from '@/test/draftFixtures'
import { appInfo, channelCounts, snapshot } from '@/test/fixtures'
import { FakeEventSource, installFakeEventSource, jsonResponse, problemResponse } from '@/test/helpers'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { bodyOf } from '@/test/serve'
import { inputValue } from '@/utils/schedule'
import { clockMinutes } from '@/utils/time'
import Approve from './Approve.vue'

// FE5 rows 8 to 10 on the screen: the approved app-approve.html on the real draft API. The sheet is
// made of the API's numbers, the signature is a versioned POST, the press is fed by the campaign's own
// live stream, and every refusal is said in words. Fetch and EventSource are in-memory, the clock is the
// test's.

const env = useFrameClock()
const CHECK = `POST ${PATH}/check`
const NOW = new Date('2026-11-27T12:00:00Z')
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
  vi.restoreAllMocks()
})

function makeRouter(initial: string) {
  const Page = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Page },
      { path: '/app/c/:id/compose', name: 'compose', component: Page },
      { path: '/app/c/:id/review', name: 'review', component: Page },
      { path: '/app/c/:id/approve', name: 'approve', component: Approve },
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
  store: ReturnType<typeof useApprovalStore>
}

async function open(o: { backend?: Parameters<typeof approveBackend>[0]; campaign?: Campaign; app?: AppInfo } = {}): Promise<Opened> {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSessionStore(pinia).user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }
  const be = approveBackend(o.backend, o.campaign, o.app ?? appInfo({ llm: { mode: 'anthropic', model: 'claude-opus-5-5' } }))
  const router = makeRouter(`/app/c/${CID}/approve`)
  await router.isReady()
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { ...be, w: mounted, router, store: useApprovalStore(pinia) }
}

async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}

const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
/** Looking for something that must be there is an assertion, so a screen that is missing it fails on the assertion. */
function find(w: VueWrapper, selector: string) {
  const found = w.find(selector)
  expect(found.exists(), `a ${selector} on the screen`).toBe(true)
  return found
}
const hook = (w: VueWrapper, name: string) => find(w, `[data-ap="${name}"]`)
const has = (w: VueWrapper, name: string) => w.find(`[data-ap="${name}"]`).exists()
const textOf = (w: VueWrapper, name: string) => squash(hook(w, name).text())
const asked = (be: Pick<DraftBackend, 'served'>, key: string) => be.served.asked.filter((a) => a.split('?')[0] === key).length
/** The row's two lines: what it says and the small print under it. */
const row = (w: VueWrapper, key: string) => {
  const dd = hook(w, `row-${key}`).get('dd')
  const small = dd.find('small').exists() ? squash(dd.get('small').text()) : ''
  const all = squash(dd.text())
  return { main: small ? squash(all.replace(small, '')) : all, small }
}
const sign = async (w: VueWrapper) => {
  await hook(w, 'sign').trigger('click')
  await settle()
}
const liveSource = () => sources.instances.find((s) => s.url === `/v1/campaigns/${CID}/live`)
const push = async (s: Snapshot) => {
  const source = liveSource()
  expect(source, 'a live stream of this campaign').toBeDefined()
  source!.emit('status', JSON.stringify(s))
  await settle()
}
const belts = (w: VueWrapper) => w.findAllComponents(DpConveyor)
const SIGNED_AT = clockMinutes('2026-11-27T12:00:05Z')

// ================================================================== row 8
describe('Approve: the sign-off sheet (FE5 row 8)', () => {
  it('opens on the draft with the server\'s own check of it, and asks nothing else of the backend before the signature', async () => {
    const be = await open()
    expect(find(be.w, 'h1').text()).toContain('Sign off')
    expect(hook(be.w, 'pill').text()).toBe('draft')
    expect(asked(be, CHECK)).toBe(1)
    expect(asked(be, APPROVE)).toBe(0)
    expect(sources.instances).toHaveLength(0) // the press waits for the signature
    expect(textOf(be.w, 'sheet-state')).toBe('awaiting signature')
  })

  it('every value on the sheet is the API\'s: the audience out of the crm\'s customers, in the server\'s words', async () => {
    const be = await open()
    expect(row(be.w, 'audience')).toEqual({ main: '1,284 people of 5,000', small: `${checkOf().rule_description} · Rule checked, compiled to parameterised SQL.` })
  })

  it('the SMS and the email are the server\'s reach and worst cases, with how the SMS goes out', async () => {
    const be = await open()
    expect(row(be.w, 'sms')).toEqual({ main: '1,102 recipients · worst case 121 / 160', small: 'UCS-2 · 2 parts · the longest first name has 9 letters' })
    expect(row(be.w, 'email')).toEqual({ main: '968 recipients · subject worst case 53 / 80', small: 'the longest first name has 9 letters' })
  })

  it('the variables are drawn as tokens, the allow-list says so', async () => {
    const be = await open()
    const dd = hook(be.w, 'row-variables').get('dd')
    expect(dd.findAll('.dp-var').map((v) => v.text())).toEqual(['{{first_name}}'])
    expect(squash(dd.text())).toContain('only')
    expect(squash(dd.get('small').text())).toBe('Allow-listed. Limits were checked after personalisation, for the longest first name.')
  })

  it('consent and delivery are the promises of the system', async () => {
    const be = await open()
    expect(row(be.w, 'consent')).toEqual({ main: 'Re-checked right before each send', small: 'Anyone who withdraws after you sign is skipped, never sent.' })
    expect(row(be.w, 'delivery').main).toBe('One message per person per channel')
    expect(row(be.w, 'when').main).toBe('Right after you sign')
  })

  it('the pacing estimate is the reach divided by the target rate of /v1/app, per channel, and labelled an estimate', async () => {
    const pacing = { sms_per_sec: 100, email_per_sec: 50, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 45 }
    const be = await open({ app: appInfo({ pacing }) })
    expect(row(be.w, 'pacing')).toEqual({
      main: 'SMS 1,102 at 90/s ≈ 13 s · Email 968 at 45/s ≈ 22 s',
      small: 'Capped at 100/s for SMS and 50/s for email. An estimate: a 429 pauses that channel until Retry-After, then it resumes, so it can take longer.',
    })
  })

  it('the mode is the server\'s: demo says the providers are mocked and the banner beside the press agrees', async () => {
    const be = await open()
    expect(row(be.w, 'mode')).toEqual({ main: 'Demo · providers mocked', small: 'sms-service and email-service run in mock mode. Recipients are seeded at example.com; nothing reaches a real person.' })
    expect(squash(hook(be.w, 'mode-banner').text())).toContain('Demo mode')
    expect(squash(hook(be.w, 'mode-banner').text())).toContain('Nothing reaches a real person.')
  })

  it('UAT says the email is real and goes to the allowlist only', async () => {
    const be = await open({ app: appInfo({ environment: 'uat' }) })
    expect(row(be.w, 'mode').main).toBe('UAT · real email to the allowlisted inbox')
    expect(squash(hook(be.w, 'mode-banner').text())).toContain('UAT mode')
  })

  it('a campaign with only one channel says the other is not in it', async () => {
    const be = await open({ campaign: savedCampaign({ email_subject: '', email_body: '', channels: ['sms'] }), backend: { [CHECK]: () => checkOf({ worst_case: { sms_body: 121 } }) } })
    expect(row(be.w, 'email').main).toBe('Not in this campaign')
    expect(row(be.w, 'pacing').main).toBe('SMS 1,102 at 90/s ≈ 13 s')
  })

  it('without /v1/app the sheet claims no mode and no estimate, and can still be signed', async () => {
    const be = await open({ backend: { '/v1/app': () => problemResponse(503, { code: 'unavailable', detail: 'try again' }) } })
    expect(row(be.w, 'mode').main).toBe('—')
    expect(row(be.w, 'pacing').main).toBe('SMS 1,102 · Email 968')
    expect(row(be.w, 'pacing').small).toBe('The send rate was not available, so there is no time estimate.')
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBeUndefined()
  })

  it('the head says whose campaign this is, who signs and the next step', async () => {
    const be = await open()
    expect(textOf(be.w, 'eyebrow')).toContain('1,284 people')
    expect(hook(be.w, 'sign-help').text()).toBe('Draw on the line, or press Sign and approve to sign as Elif K.')
    expect(hook(be.w, 'signer').text()).toBe('Elif K.')
    expect(find(be.w, '.ap-steps [aria-current="step"]').text()).toBe('3 Approve')
  })

  it('the press waits, in words, for the signature, with the reach the server counted', async () => {
    const be = await open()
    expect(textOf(be.w, 'press-state')).toBe('waiting for your signature')
    expect(textOf(be.w, 'press-lede')).toBe('Your signature queues up to 2,070 messages, each with its own idempotency key. Each channel feeds through a 100/s gate.')
    expect(belts(be.w).map((b) => [b.props('channel'), b.props('total'), b.props('sent')])).toEqual([['sms', 1102, 0], ['email', 968, 0]])
  })
})

// ================================================================== row 9
describe('Approve: the signature (FE5 row 9)', () => {
  it('Sign and approve sends the version it read and nothing else, and the stamp is the server\'s: who approved and when', async () => {
    const be = await open({ backend: { [APPROVE]: () => jsonResponse(approvedCampaign({ approved_by: 'Elif K.', approved_at: '2026-11-27T12:00:05Z' }), 202) } })
    expect(find(be.w, '[data-ap="stamp"]').classes()).toContain('is-pending')
    await sign(be.w)
    expect(bodyOf(be.served, APPROVE)).toEqual({ version: 2 })
    const stamp = hook(be.w, 'stamp')
    expect(stamp.classes()).not.toContain('is-pending')
    expect(stamp.find('.dp-stamp__big').text()).toBe('Approved')
    expect(stamp.find('.dp-stamp__small').text()).toBe(`Elif K. · ${SIGNED_AT}`)
    expect(stamp.attributes('aria-label')).toBe(`Approved by Elif K. at ${SIGNED_AT}`)
    expect(hook(be.w, 'pill').text()).toBe('approving')
    expect(textOf(be.w, 'sheet-state')).toBe(`approved ${SIGNED_AT}`)
    expect(hook(be.w, 'sign').text()).toBe('Approved')
  })

  it('the name on the stamp is the server\'s, even when it is not the one the page thought it was', async () => {
    const be = await open({ backend: { [APPROVE]: () => jsonResponse(approvedCampaign({ approved_by: 'Demo User', approved_at: '2026-11-27T12:00:05Z' }), 202) } })
    await sign(be.w)
    expect(hook(be.w, 'stamp').find('.dp-stamp__small').text()).toBe(`Demo User · ${SIGNED_AT}`)
    expect(hook(be.w, 'stamp').attributes('aria-label')).toBe(`Approved by Demo User at ${SIGNED_AT}`)
  })

  it('the stamp waits for the signature to finish drawing, even when the server has answered at once', async () => {
    setReduced(false)
    // jsdom has no path geometry; give the signature a length so that it takes its 1.5 seconds.
    Object.defineProperty(SVGElement.prototype, 'getTotalLength', { value: () => 100, configurable: true })
    try {
      const be = await open()
      await hook(be.w, 'sign').trigger('click')
      await flushPromises()
      await env.clock.advance(500)
      expect(asked(be, APPROVE)).toBe(1)
      expect(find(be.w, '[data-ap="stamp"]').classes()).toContain('is-pending') // the pen is still on the line
      await env.clock.drain()
      await flushPromises()
      expect(find(be.w, '[data-ap="stamp"]').classes()).not.toContain('is-pending')
      expect(hook(be.w, 'stamp').find('.dp-stamp__small').text()).toContain('Elif K.')
    } finally {
      Reflect.deleteProperty(SVGElement.prototype, 'getTotalLength')
    }
  })

  it('never says who signs: the body of the request is the version alone', async () => {
    const be = await open()
    await sign(be.w)
    expect(Object.keys(bodyOf(be.served, APPROVE) ?? {})).toEqual(['version'])
  })

  it('draws the signature by itself when nothing was drawn', async () => {
    const be = await open()
    expect(find(be.w, '[data-ap="sig"]').attributes('hidden')).toBeDefined()
    await sign(be.w)
    expect(find(be.w, '[data-ap="sig"]').attributes('hidden')).toBeUndefined()
  })

  it('the press starts on the signature: the campaign\'s own live stream opens, and not before', async () => {
    const be = await open()
    expect(liveSource()).toBeUndefined()
    await sign(be.w)
    expect(sources.instances.map((s) => s.url)).toEqual([`/v1/campaigns/${CID}/live`])
    expect(textOf(be.w, 'press-state')).toBe('running · 90/s per channel')
  })

  it('the two meters follow the live stream: what its snapshots count as handled, per channel, never more', async () => {
    const be = await open()
    await sign(be.w)
    liveSource()!.open()
    await push(snapshot(CID, { counts: channelCounts({ queued: 1000, sending: 10, accepted: 80, delivered: 12 }, { queued: 965, skipped: 3 }) }))
    expect(belts(be.w).map((b) => [b.props('channel'), b.props('total'), b.props('sent')])).toEqual([['sms', 1102, 92], ['email', 968, 3]])
    expect(textOf(be.w, 'rate-sms')).toBe('sending')
    await push(snapshot(CID, { status: 'completed', counts: channelCounts({ delivered: 1100, failed: 2 }, { delivered: 968 }) }))
    expect(belts(be.w).map((b) => [b.props('sent'), b.props('done')])).toEqual([[1102, true], [968, true]])
    expect(textOf(be.w, 'rate-sms')).toBe('done')
    expect(hook(be.w, 'pill').text()).toBe('completed')
  })

  it('the log is what the server said happened, newest first', async () => {
    const be = await open()
    await sign(be.w)
    liveSource()!.open()
    await push(snapshot(CID, { counts: channelCounts({ queued: 1102 }, { queued: 968 }), materialized_at: '2026-11-27T12:00:06Z' }))
    const lines = hook(be.w, 'log').findAll('li').map((l) => squash(l.text()))
    expect(lines).toEqual([expect.stringContaining('2,070 messages queued, each with its own idempotency key'), expect.stringContaining('campaign approved by Elif K.')])
    expect(textOf(be.w, 'sheet-state')).toBe(`approved ${SIGNED_AT} · 2,070 messages queued`)
  })

  it('a 429 jam on a channel is the conveyor\'s jam, and ends with it', async () => {
    const be = await open()
    await sign(be.w)
    liveSource()!.open()
    await push(snapshot(CID, { counts: channelCounts({ queued: 1000, accepted: 102 }, { queued: 968 }), pacing: { sms: { paused: true, paused_until: '2026-11-27T12:00:09Z' }, email: { paused: false, paused_until: null } } }))
    expect(belts(be.w).map((b) => b.props('paused'))).toEqual([true, false])
    expect(textOf(be.w, 'rate-sms')).toBe('paused')
  })

  it('"Opening live send in 3 s" counts down, then goes to the live view', async () => {
    setReduced(false)
    const be = await open()
    await sign(be.w)
    expect(textOf(be.w, 'go-text')).toBe('Press started. Opening live send in 3 s')
    await vi.advanceTimersByTimeAsync(1000)
    expect(textOf(be.w, 'countdown')).toBe('2')
    await vi.advanceTimersByTimeAsync(1000)
    expect(textOf(be.w, 'countdown')).toBe('1')
    expect(be.router.currentRoute.value.name).toBe('approve')
    await vi.advanceTimersByTimeAsync(1000)
    await settle()
    expect(be.router.currentRoute.value.name).toBe('live')
    expect(be.router.currentRoute.value.params.id).toBe(CID)
  })

  it('"Stay here" stops the countdown and the page stays', async () => {
    setReduced(false)
    const be = await open()
    await sign(be.w)
    await hook(be.w, 'stay').trigger('click')
    expect(textOf(be.w, 'go-text')).toBe('Staying here. The send keeps running; open it whenever you like.')
    expect(has(be.w, 'stay')).toBe(false)
    await vi.advanceTimersByTimeAsync(10_000)
    await settle()
    expect(be.router.currentRoute.value.name).toBe('approve')
  })

  it('"Go to live send" is a link to the live view of this campaign', async () => {
    setReduced(false)
    const be = await open()
    await sign(be.w)
    expect(hook(be.w, 'to-live').attributes('href')).toBe(`/app/c/${CID}/live`)
    await hook(be.w, 'to-live').trigger('click')
    await settle()
    expect(be.router.currentRoute.value.name).toBe('live')
  })

  it('with reduced motion there is no countdown and no automatic move: the button is focused, and the page stays', async () => {
    setReduced(true)
    const be = await open()
    await sign(be.w)
    expect(has(be.w, 'countdown')).toBe(false)
    expect(textOf(be.w, 'go-text')).toBe('Press started. Open the live send when you are ready.')
    expect(document.activeElement).toBe(hook(be.w, 'to-live').element)
    await vi.advanceTimersByTimeAsync(10_000)
    await settle()
    expect(be.router.currentRoute.value.name).toBe('approve')
  })

  it('leaving the page ends the countdown and the stream', async () => {
    setReduced(false)
    const be = await open()
    const push = vi.spyOn(be.router, 'push')
    await sign(be.w)
    be.w.unmount()
    mounted = undefined
    expect(liveSource()?.closed).toBe(true)
    await vi.advanceTimersByTimeAsync(10_000)
    expect(push).not.toHaveBeenCalled() // the countdown did not outlive the page
  })

  describe('by hand', () => {
    const stroke = async (w: VueWrapper) => {
      const pad = hook(w, 'pad')
      await pad.trigger('pointerdown', { clientX: 10, clientY: 40, pointerId: 1 })
      await pad.trigger('pointermove', { clientX: 30, clientY: 20, pointerId: 1 })
      await pad.trigger('pointermove', { clientX: 60, clientY: 50, pointerId: 1 })
      await pad.trigger('pointerup', { clientX: 60, clientY: 50, pointerId: 1 })
    }

    it('a drawn signature is the one that is stamped: the button says so, and the automatic one is not drawn', async () => {
      const be = await open()
      await stroke(be.w)
      expect(be.w.findAll('.ap-ink path')).toHaveLength(1)
      expect(hook(be.w, 'sign').text()).toBe('Approve with my signature')
      expect(hook(be.w, 'sign-help').text()).toBe('Signed by hand. Press Approve to stamp it, or clear and sign again.')
      await sign(be.w)
      expect(bodyOf(be.served, APPROVE)).toEqual({ version: 2 })
      expect(find(be.w, '[data-ap="sig"]').attributes('hidden')).toBeDefined()
      expect(be.w.findAll('.ap-ink path')).toHaveLength(1)
    })

    it('Clear signature takes the ink off the line', async () => {
      const be = await open()
      await stroke(be.w)
      await hook(be.w, 'clear').trigger('click')
      expect(be.w.findAll('.ap-ink path')).toHaveLength(0)
      expect(has(be.w, 'clear')).toBe(false)
      expect(hook(be.w, 'sign').text()).toBe('Sign and approve')
    })

    it('the line is locked once the signature is given', async () => {
      const be = await open()
      await sign(be.w)
      await stroke(be.w)
      expect(be.w.findAll('.ap-ink path')).toHaveLength(0)
    })
  })

  it('a second press while the first is in flight sends no second request', async () => {
    let release!: (r: Response) => void
    const be = await open({ backend: { [APPROVE]: () => new Promise<Response>((resolve) => (release = resolve)) } })
    await hook(be.w, 'sign').trigger('click')
    expect(hook(be.w, 'sign').attributes('aria-busy')).toBe('true')
    await hook(be.w, 'sign').trigger('click')
    release(jsonResponse(approvedCampaign(), 202))
    await settle()
    expect(asked(be, APPROVE)).toBe(1)
  })
})

// ================================================================== row 10
describe('Approve: when it is refused (FE5 row 10)', () => {
  it('a check that finds problems says so before anyone signs: the server\'s reasons, a way back, and a lock', async () => {
    const other = issue('email_subject', 'too_long_worst_case', 'email subject could reach 91 characters, over the limit of 80')
    const be = await open({ backend: { [CHECK]: () => checkOf({ ok: false, issues: [TOO_LONG_SMS, other] }) } })
    const banner = hook(be.w, 'blocked')
    expect(squash(banner.text())).toContain('The copy has a problem')
    expect(banner.findAll('li').map((l) => squash(l.text()))).toEqual([TOO_LONG_SMS.message, other.message])
    expect(banner.get('a').attributes('href')).toBe(`/app/c/${CID}/review`)
    expect(banner.get('a').text()).toBe('Back to review')
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBe('true')
    expect(hook(be.w, 'sign-help').text()).toBe('Signing is locked until every check in Review passes.')
    await hook(be.w, 'sign').trigger('click')
    expect(asked(be, APPROVE)).toBe(0)
  })

  it('a campaign with no audience yet is locked with the server\'s own warning', async () => {
    const be = await open({ backend: { [CHECK]: () => checkOf({ warnings: [warning('no_rule', 'No audience yet: describe who should receive this campaign.')] }) } })
    expect(squash(hook(be.w, 'blocked').text())).toContain('No audience yet: describe who should receive this campaign.')
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBe('true')
  })

  it('422: the copy has a problem, each reason listed, a way back to Review, and the signature taken off the line', async () => {
    const be = await open({
      backend: { [APPROVE]: () => notApprovable([TOO_LONG_SMS], [issue('rule.conditions[0].values', 'unknown_value', 'city is not one of the known cities')], 'the audience is empty') },
    })
    await sign(be.w)
    const banner = hook(be.w, 'blocked')
    expect(squash(banner.text())).toContain('The copy has a problem')
    expect(banner.findAll('li').map((l) => squash(l.text()))).toEqual([TOO_LONG_SMS.message, 'city is not one of the known cities', 'the audience is empty'])
    expect(banner.get('a').attributes('href')).toBe(`/app/c/${CID}/review`)
    expect(find(be.w, '[data-ap="stamp"]').classes()).toContain('is-pending')
    expect(find(be.w, '[data-ap="sig"]').attributes('hidden')).toBeDefined()
    expect(sources.instances).toHaveLength(0) // nothing was approved, so there is no press
    expect(hook(be.w, 'pill').text()).toBe('draft')
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBe('true')
  })

  it('409, the draft changed: says so in words, and Reload takes the latest and lets it be signed again', async () => {
    let n = 0
    const be = await open({ backend: { [APPROVE]: () => (n++ === 0 ? conflict() : jsonResponse(approvedCampaign({ version: 4 }), 202)) } })
    be.server.campaign = savedCampaign({ version: 3 })
    await sign(be.w)
    const banner = hook(be.w, 'problem')
    expect(squash(banner.text())).toContain('This draft changed since you opened it')
    expect(squash(banner.text())).toContain('Reload to see the latest version, then sign again.')
    expect(find(be.w, '[data-ap="stamp"]').classes()).toContain('is-pending')

    await hook(be.w, 'problem-action').trigger('click')
    await settle()
    expect(has(be.w, 'problem')).toBe(false)
    expect(asked(be, CHECK)).toBe(2)
    await sign(be.w)
    expect(bodyOf(be.served, APPROVE, 1)).toEqual({ version: 3 })
  })

  it('409 while Claude holds the draft: says so, and looks again every 3 seconds until it lets go', async () => {
    const be = await open({ backend: { [APPROVE]: () => conflict() } })
    be.server.campaign = savedCampaign({ composing: true })
    await sign(be.w)
    expect(squash(hook(be.w, 'problem').text())).toContain('Claude is drafting this campaign right now')
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBe('true')
    const before = asked(be, `GET ${PATH}`)
    await vi.advanceTimersByTimeAsync(3000)
    await settle()
    expect(asked(be, `GET ${PATH}`)).toBe(before + 1)

    be.server.campaign = savedCampaign({ composing: false, version: 3 })
    await vi.advanceTimersByTimeAsync(3000)
    await settle()
    expect(has(be.w, 'problem')).toBe(false)
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBeUndefined()
  })

  it('a draft Claude is writing when the page opens: locked, in words, and the sheet fills in when it is done', async () => {
    const be = await open({ campaign: savedCampaign({ composing: true }) })
    expect(squash(hook(be.w, 'problem').text())).toContain('Claude is drafting this campaign right now')
    expect(hook(be.w, 'sign-help').text()).toBe('Signing is locked while Claude is drafting this campaign.')
    expect(asked(be, CHECK)).toBe(0)
    be.server.campaign = savedCampaign({ composing: false, version: 3 })
    await vi.advanceTimersByTimeAsync(3000)
    await settle()
    expect(asked(be, CHECK)).toBe(1)
    expect(has(be.w, 'problem')).toBe(false)
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBeUndefined()
  })

  it('the mock LLM is called by its own name', async () => {
    const be = await open({ campaign: savedCampaign({ composing: true }), app: appInfo({ llm: { mode: 'demo', model: 'scripted' } }) })
    expect(squash(hook(be.w, 'problem').text())).toContain('Mock LLM is drafting this campaign right now')
    expect(hook(be.w, 'problem').text()).not.toContain('Claude')
  })

  it('a campaign that is already approved goes to its send, or to its report once it has ended', async () => {
    for (const [status, name] of [['approving', 'live'], ['sending', 'live'], ['completed', 'report'], ['failed', 'report']] as const) {
      setActivePinia(createPinia())
      mounted?.unmount()
      const be = await open({ campaign: savedCampaign({ status }) })
      expect(be.router.currentRoute.value.name).toBe(name)
      expect(be.router.currentRoute.value.params.id).toBe(CID)
    }
  })

  it('a signature that was accepted while the answer was lost: the next press finds the campaign approved and goes to its send', async () => {
    let n = 0
    const be = await open({
      backend: {
        [APPROVE]: () => {
          if (n++ === 0) throw new TypeError('network down')
          return conflict()
        },
      },
    })
    await sign(be.w)
    expect(squash(hook(be.w, 'problem').text())).toContain('Nothing was approved')
    be.server.campaign = approvedCampaign()
    await sign(be.w)
    expect(be.router.currentRoute.value.name).toBe('live')
  })

  it('503: nothing was approved, in the server\'s words, and the signature can be given again', async () => {
    let fail = true
    const be = await open({
      backend: { [APPROVE]: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) : jsonResponse(approvedCampaign(), 202)) },
    })
    await sign(be.w)
    const banner = hook(be.w, 'problem')
    expect(squash(banner.text())).toContain('Nothing was approved')
    expect(squash(banner.text())).toContain('the audience service could not answer; try again in a moment')
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBeUndefined()
    fail = false
    await sign(be.w)
    expect(has(be.w, 'problem')).toBe(false)
    expect(hook(be.w, 'pill').text()).toBe('approving')
  })

  it('a campaign deleted meanwhile is said, with the way back to the list', async () => {
    const be = await open({ backend: { [APPROVE]: () => problemResponse(404, { code: 'not_found', detail: 'no such campaign' }) } })
    await sign(be.w)
    expect(squash(hook(be.w, 'problem').text())).toContain('This campaign no longer exists')
  })

  it('a check that could not run says so, with Try again, and nothing can be signed meanwhile', async () => {
    let fail = true
    const be = await open({ backend: { [CHECK]: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) : checkOf()) } })
    expect(squash(hook(be.w, 'check-error').text())).toContain('The sheet could not be filled in')
    expect(squash(hook(be.w, 'check-error').text())).toContain('the audience service could not answer; try again in a moment')
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBe('true')
    fail = false
    await hook(be.w, 'check-retry').trigger('click')
    await settle()
    expect(has(be.w, 'check-error')).toBe(false)
    expect(hook(be.w, 'sign').attributes('aria-disabled')).toBeUndefined()
  })

  it('a campaign that cannot be opened says so with the server\'s words, and Try again asks again', async () => {
    let n = 0
    const be = await open({ backend: { [PATH]: () => (n++ === 0 ? problemResponse(503, { code: 'unavailable', detail: 'the service could not answer; try again in a moment' }) : savedCampaign()) } })
    expect(squash(hook(be.w, 'load-error').text())).toContain('This campaign could not be opened')
    await hook(be.w, 'load-retry').trigger('click')
    await settle()
    expect(has(be.w, 'sheet')).toBe(true)
  })

  it('a draft that was never composed can still be asked: the server decides what is approvable', async () => {
    const be = await open({ campaign: campaignOf(), backend: { [CHECK]: () => checkOf({ audience: null, worst_case: {}, sms: null }) } })
    expect(row(be.w, 'audience').main).toBe('No audience counted yet')
  })
})

// ================================================================== FE9: scheduled sending (D-023)
describe('Approve: send now or schedule (FE9)', () => {
  const at = (ms: number) => new Date(NOW.getTime() + ms)
  const MIN = 60_000
  const DAY = 86_400_000
  const choose = async (w: VueWrapper, mode: 'now' | 'later') => {
    await hook(w, `when-${mode}`).setValue(true)
    await settle()
  }
  const typeTime = async (w: VueWrapper, d: Date) => {
    await hook(w, 'send-at').setValue(inputValue(d))
    await settle()
  }

  it('offers Send now and Schedule, Send now is the default, and the sheet is as it always was: no date field, "Sign and approve"', async () => {
    const be = await open()
    expect((hook(be.w, 'when-now').element as HTMLInputElement).checked).toBe(true)
    expect(has(be.w, 'send-at')).toBe(false)
    expect(textOf(be.w, 'sign')).toBe('Sign and approve')
    expect(row(be.w, 'when').main).toBe('Right after you sign')
  })

  it('Send now still posts the version alone', async () => {
    const be = await open()
    await sign(be.w)
    expect(bodyOf(be.served, APPROVE)).toEqual({ version: 2 })
    expect(has(be.w, 'scheduled-card')).toBe(false)
  })

  it('Schedule shows a date-time field with the zone named, and first holds an hour from now on a quarter hour', async () => {
    const be = await open()
    await choose(be.w, 'later')
    const input = hook(be.w, 'send-at').element as HTMLInputElement
    expect(input.value).toBe(inputValue(at(60 * MIN)))
    expect(squash(hook(be.w, 'when-pick').text())).toContain("Times are in your browser's time zone:")
    expect(textOf(be.w, 'sign')).toBe('Sign and schedule')
  })

  it('Schedule labels the numbers on the sheet an estimate, and the When row says when', async () => {
    const be = await open()
    await choose(be.w, 'later')
    expect(row(be.w, 'audience').main).toContain('· estimate')
    expect(row(be.w, 'sms').main).toContain('(estimate)')
    expect(row(be.w, 'when').main).toMatch(/^Scheduled for .* \(in 1 h\)$/)
    await choose(be.w, 'now')
    expect(row(be.w, 'audience').main).not.toContain('estimate')
    expect(row(be.w, 'when').main).toBe('Right after you sign')
  })

  it.each([
    // The field holds whole minutes (a person cannot type seconds into it); the second-level edges are pinned in utils/schedule.test.ts.
    ['the same minute as now', 0, 'Pick a time at least 1 minute from now.', false],
    ['1 minute ahead', MIN, null, true],
    ['30 days ahead', 30 * DAY, null, true],
    ['30 days and 1 minute ahead', 30 * DAY + MIN, 'Pick a time within 30 days from now.', false],
  ])('%s: the field %s, and the signature is %s', async (_n, ms, message, signable) => {
    const be = await open()
    await choose(be.w, 'later')
    await typeTime(be.w, at(ms))
    if (message) expect(textOf(be.w, 'send-at-error')).toBe(message)
    else expect(has(be.w, 'send-at-error')).toBe(false)
    expect(hook(be.w, 'sign').attributes('disabled') !== undefined || hook(be.w, 'sign').attributes('aria-disabled') === 'true').toBe(!signable)
  })

  it('a time that is not yet a time (the field cleared) asks for one, and nothing can be signed', async () => {
    const be = await open()
    await choose(be.w, 'later')
    await hook(be.w, 'send-at').setValue('')
    await settle()
    expect(textOf(be.w, 'send-at-error')).toBe('Choose a date and time.')
    await sign(be.w)
    expect(asked(be, APPROVE)).toBe(0)
  })

  it('a valid time previews when it starts and how far off that is', async () => {
    const be = await open()
    await choose(be.w, 'later')
    await typeTime(be.w, at(3 * 3_600_000))
    expect(textOf(be.w, 'send-at-preview')).toMatch(/^Starts .* \(in 3 h\)$/)
  })

  it('signing a schedule posts the version and the time as an instant, and ends in "Scheduled for X", not in the press', async () => {
    const when = at(2 * 3_600_000)
    const be = await open({ backend: { [APPROVE]: () => jsonResponse(scheduledCampaign({ send_at: when.toISOString() }), 202) } })
    await choose(be.w, 'later')
    await typeTime(be.w, when)
    await sign(be.w)
    expect(bodyOf(be.served, APPROVE)).toEqual({ version: 2, send_at: when.toISOString() })
    expect(textOf(be.w, 'scheduled-card')).toContain('Scheduled for')
    expect(textOf(be.w, 'scheduled-card')).toContain('(in 2 h)')
    expect(has(be.w, 'to-live')).toBe(false)
    expect(be.w.findComponent(DpConveyor).exists()).toBe(false)
    expect(sources.instances).toHaveLength(0)
    // No countdown to the live view: nothing is running.
    await vi.advanceTimersByTimeAsync(10_000)
    expect(be.router.currentRoute.value.name).toBe('approve')
  })

  it('the confirmation links to Campaigns and to the campaign', async () => {
    const be = await open({ backend: { [APPROVE]: () => jsonResponse(scheduledCampaign(), 202) } })
    await choose(be.w, 'later')
    await sign(be.w)
    expect(hook(be.w, 'to-campaign').attributes('href')).toBe(`/app/c/${CID}/live`)
    await hook(be.w, 'to-campaigns').trigger('click')
    await settle()
    expect(be.router.currentRoute.value.name).toBe('campaigns')
  })

  it('the server\'s 422 on the time is shown beside the field, in its own words, and the signature can be tried again', async () => {
    const be = await open({
      backend: { [APPROVE]: () => problemResponse(422, { code: 'send_at_out_of_range', detail: 'the send time must be from 1m0s to 720h0m0s from now' }) },
    })
    await choose(be.w, 'later')
    await sign(be.w)
    expect(textOf(be.w, 'send-at-error')).toBe('the send time must be from 1m0s to 720h0m0s from now')
    expect(has(be.w, 'scheduled-card')).toBe(false)
    expect(hook(be.w, 'sign').attributes('disabled')).toBeUndefined()
  })

  it('the time is judged when the button is pressed, not when it was typed: a time that has slipped under a minute is refused before any request', async () => {
    const be = await open()
    await choose(be.w, 'later')
    await typeTime(be.w, at(MIN))
    vi.setSystemTime(at(5_000))
    await sign(be.w)
    expect(asked(be, APPROVE)).toBe(0)
    expect(textOf(be.w, 'send-at-error')).toBe('Pick a time at least 1 minute from now.')
  })

  it('a campaign that is already scheduled shows the banner with its time and a cancel, and cannot be signed again', async () => {
    const be = await open({ campaign: scheduledCampaign({ send_at: at(2 * 3_600_000).toISOString() }) })
    expect(squash(be.w.get('[data-sched="banner"]').text())).toContain('Cancel the schedule to edit.')
    expect(squash(be.w.get('[data-sched="banner"]').text())).toContain('(in 2 h)')
    expect(textOf(be.w, 'sign-help')).toBe('Cancel the schedule to sign again.')
    expect(hook(be.w, 'sign').attributes('disabled') !== undefined || hook(be.w, 'sign').attributes('aria-disabled') === 'true').toBe(true)
    expect(has(be.w, 'when')).toBe(false)
    expect(be.router.currentRoute.value.name).toBe('approve')
  })

  it('cancelling from the banner returns the draft, checked again, signable, with the choice back', async () => {
    const be = await open({ campaign: scheduledCampaign(), backend: { [UNSCHEDULE]: () => savedCampaign({ version: 4, status: 'draft', send_at: null }) } })
    await be.w.get('[data-sched="cancel"]').trigger('click')
    await settle()
    expect(bodyOf(be.served, UNSCHEDULE)).toEqual({ version: 3 })
    expect(be.w.find('[data-sched="banner"]').exists()).toBe(false)
    expect(has(be.w, 'when')).toBe(true)
    expect(hook(be.w, 'sign').attributes('disabled')).toBeUndefined()
  })

  it('a cancel that lost to the start goes to the live send', async () => {
    const be = await open({ campaign: scheduledCampaign(), backend: { [UNSCHEDULE]: () => problemResponse(409, { code: 'conflict' }) } })
    be.server.campaign = approvedCampaign()
    await be.w.get('[data-sched="cancel"]').trigger('click')
    await settle()
    expect(be.router.currentRoute.value.name).toBe('live')
  })

  it('a 409 `scheduled` from the signature shows the same banner, not a generic error', async () => {
    const be = await open({ backend: { [APPROVE]: () => problemResponse(409, { code: 'scheduled', detail: 'the campaign is scheduled; unschedule it to change it' }) } })
    be.server.campaign = scheduledCampaign()
    await sign(be.w)
    expect(has(be.w, 'problem')).toBe(false)
    expect(be.w.find('[data-sched="banner"]').exists()).toBe(true)
  })
})
