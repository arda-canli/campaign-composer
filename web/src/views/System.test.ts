import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { appInfo, demoQueues, demoServices, pacer, queue, system } from '@/test/fixtures'
import { problemResponse } from '@/test/helpers'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { testRouter } from '@/test/router'
import { serve, type Served } from '@/test/serve'
import { useVisibility } from '@/test/visibility'
import { clockTime, clockTimeMs } from '@/utils/time'
import System from './System.vue'

useFrameClock()
const page = useVisibility()

const NOW = new Date('2026-11-27T12:00:00Z')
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
  vi.restoreAllMocks()
  Reflect.deleteProperty(HTMLElement.prototype, 'clientWidth')
})

function backend(over: { app?: Parameters<typeof appInfo>[0] | Response; system?: ReturnType<typeof system> | Response | (() => ReturnType<typeof system> | Response) } = {}): Served {
  return serve({
    '/v1/app': () => (over.app instanceof Response ? over.app : appInfo(over.app)),
    '/v1/system': () => (typeof over.system === 'function' ? over.system() : (over.system ?? system())),
  })
}

async function open() {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = testRouter('/app/system')
  await router.isReady()
  const w = mount(System, { global: { plugins: [pinia, router] }, attachTo: document.body })
  mounted = w
  await flushPromises()
  return w
}

const station = (w: VueWrapper, node: string) => w.get(`article[data-node="${node}"]`)
const pills = (w: VueWrapper, node: string) => station(w, node).findAll('.sy-st__head .dp-health').map((p) => p.text())
/** The facts of a station as { label: value }; a flap's tiles are aria-hidden copies of its screen-reader text, so they are left out. */
function facts(w: VueWrapper, node: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const row of station(w, node).findAll('.sy-kv > div')) {
    const dd = row.get('dd').element.cloneNode(true) as HTMLElement
    dd.querySelectorAll('[aria-hidden="true"]').forEach((n) => n.remove())
    out[row.get('dt').text()] = dd.textContent!.replace(/\s+/g, ' ').trim()
  }
  return out
}

describe('the page is called Health (FE9, D-026)', () => {
  it('its eyebrow says Health, as the navigation and the tab do', async () => {
    const w = await open()
    expect(w.get('.dp-pagehead .dp-eyebrow').text()).toBe('Health')
    expect(w.text()).not.toMatch(/\bSystem\b/)
  })
})

describe('the stations (FE3b row 6)', () => {
  it('web is "you\'re here" with the version /v1/app gave', async () => {
    backend({ app: { version: '0.4.2' } })
    const w = await open()
    expect(pills(w, 'web')).toEqual(["you're here"])
    expect(facts(w, 'web')).toEqual({ version: '0.4.2' })
  })

  it('api shows its health and its mode, which is the environment', async () => {
    backend()
    const w = await open()
    expect(pills(w, 'api')).toEqual(['health up'])
    expect(facts(w, 'api')).toEqual({ mode: 'demo' })
  })

  it('postgres and crm show health and the latency the API measured; crm says it is a mock', async () => {
    backend()
    const w = await open()
    expect(pills(w, 'postgres')).toEqual(['health up'])
    expect(facts(w, 'postgres')).toMatchObject({ latency: '2 ms' })
    expect(pills(w, 'crm')).toEqual(['health up'])
    expect(facts(w, 'crm')).toEqual({ mode: 'mock', latency: '7 ms' })
  })

  it('postgres also says how many jobs are available and retrying, summed over the queues', async () => {
    backend({ system: system({ queues: [queue('send_sms', { available: 40, retryable: 2 }), queue('send_email', { available: 2, retryable: 1 }), queue('default')] }) })
    const w = await open()
    expect(facts(w, 'postgres')).toEqual({ latency: '2 ms', 'jobs available': '42', 'jobs retrying': '3' })
  })

  it('worker shows health and latency, and says "not reported" when the deployment has no separate worker to ask', async () => {
    backend()
    const w = await open()
    expect(pills(w, 'worker')).toEqual(['health up'])
    expect(facts(w, 'worker')).toEqual({ latency: '5 ms' })
    mounted?.unmount()

    backend({ system: system({ services: demoServices().filter((s) => s.name !== 'worker') }) })
    setActivePinia(createPinia())
    const absent = await open()
    expect(pills(absent, 'worker')).toEqual(['health not reported'])
    expect(facts(absent, 'worker')).toEqual({})
  })

  it('the two messaging services show health, mode and latency, and the pacer: target rate under the cap, and what is booked ahead', async () => {
    backend({ system: system({ pacer: [pacer('sms', { target_per_sec: 90, reserved_ahead_ms: 412 }), pacer('email', { target_per_sec: 45 })] }) })
    const w = await open()
    expect(pills(w, 'sms')).toEqual(['health up', 'mode mock'])
    expect(pills(w, 'email')).toEqual(['health up', 'mode mock'])
    expect(facts(w, 'sms')).toEqual({ latency: '9 ms', 'target rate': '90/s', cap: '100/s', 'booked ahead': '412 ms' })
    expect(facts(w, 'email')).toMatchObject({ latency: '11 ms', 'target rate': '45/s' })
    expect(w.find('.sy-jam').exists()).toBe(false)
  })

  it('a paused pacer shows the PAUSED tag with the moment it ends, to the millisecond, and lights its station', async () => {
    const until = '2026-11-27T12:00:03.412Z'
    backend({ system: system({ pacer: [pacer('sms', { paused: true, paused_until: until }), pacer('email')] }) })
    const w = await open()
    const jam = station(w, 'sms').get('.sy-jam')
    expect(jam.text()).toBe(`PAUSED until ${clockTimeMs(until)}`)
    expect(station(w, 'sms').attributes('data-hot')).toBe('true')
    expect(station(w, 'email').find('.sy-jam').exists()).toBe(false)
    expect(station(w, 'email').attributes('data-hot')).not.toBe('true')
  })

  it('says the send rate is not reported when the API could not read the pacer, and shows no rate at all', async () => {
    backend({ system: system({ pacer: null }) })
    const w = await open()
    expect(facts(w, 'sms')).toEqual({ latency: '9 ms', 'target rate': 'not reported' })
  })

  it('a service that is down says so, in the alarm tone, and the page head counts it', async () => {
    backend({ system: system({ services: demoServices().map((s) => (s.name === 'crm' ? { ...s, status: 'down' as const } : s)) }) })
    const w = await open()
    expect(pills(w, 'crm')).toEqual(['health down'])
    expect(station(w, 'crm').get('.dp-health').classes()).toContain('dp-health--down')
    expect(w.get('.dp-pagehead__actions .dp-health').text()).toBe('1 service down')
    expect(w.get('.dp-pagehead__actions .dp-health').classes()).toContain('dp-health--down')
  })

  it('the page head says all services up when they are', async () => {
    backend()
    const w = await open()
    expect(w.get('.dp-pagehead__actions .dp-health').text()).toBe('all services up')
  })

  it('Claude: the demo LLM is scripted and nothing leaves the machine', async () => {
    backend({ app: { llm: { mode: 'demo', model: 'claude-opus-5-5' } } })
    const w = await open()
    const claude = station(w, 'claude')
    expect(claude.get('.sy-st__role').text()).toBe('Demo LLM (scripted); nothing leaves the machine')
    expect(claude.attributes('data-llm')).toBe('mock')
    expect(pills(w, 'claude')).toEqual(['mode demo'])
    expect(claude.text()).not.toContain('claude-opus-5-5') // a model name a scripted stand-in never calls
  })

  it('Claude: the real one names the model and says it is the only call that leaves the machine', async () => {
    backend({ app: { llm: { mode: 'anthropic', model: 'claude-opus-5-5' } } })
    const w = await open()
    const claude = station(w, 'claude')
    expect(claude.get('.sy-st__role').text()).toContain('claude-opus-5-5')
    expect(claude.get('.sy-st__role').text()).toContain('the only call that leaves the machine')
    expect(claude.attributes('data-llm')).toBe('real')
    expect(pills(w, 'claude')).toEqual(['mode anthropic'])
  })

  it('Twilio and Resend are "not used: mock mode" while their service is in mock mode', async () => {
    backend()
    const w = await open()
    for (const node of ['twilio', 'resend']) {
      expect(station(w, node).get('.sy-st__role').text()).toBe('not used: mock mode')
      expect(station(w, node).attributes('data-active')).toBe('false')
    }
  })

  it('a service in prod mode calls its provider: Resend in UAT, with the allowlist said', async () => {
    backend({
      app: { environment: 'uat' },
      system: system({ services: demoServices().map((s) => (s.name === 'email-service' ? { ...s, mode: 'prod' } : s)) }),
    })
    const w = await open()
    expect(pills(w, 'email')).toEqual(['health up', 'mode prod'])
    expect(station(w, 'resend').attributes('data-active')).toBe('true')
    expect(station(w, 'resend').get('.sy-st__role').text()).toBe('Called in prod mode. Allowlisted inbox only.')
    expect(station(w, 'twilio').get('.sy-st__role').text()).toBe('not used: mock mode')
  })

  it('shows no figure the API did not provide: none of the mock\'s example throughput, percentiles or counters, and no replay of a scene', async () => {
    backend()
    const w = await open()
    expect(w.text()).not.toMatch(/p95|keys stored|2,067|1,099|replayed by key|reports verified|Replay/i)
  })
})

describe('the queues (FE3b row 6)', () => {
  const queuesTable = (w: VueWrapper) => w.get('section[aria-labelledby="sy-queues-h"]')

  it('lists every queue with available, running, retryable and scheduled', async () => {
    backend({
      system: system({
        queues: [queue('send_sms', { available: 5, running: 4, retryable: 3, scheduled: 2 }), queue('send_email', { available: 0, running: 1, retryable: 0, scheduled: 9 }), queue('default')],
      }),
    })
    const w = await open()
    const table = queuesTable(w)
    expect(table.findAll('thead th').map((th) => th.text())).toEqual(['Queue', 'Available', 'Running', 'Retryable', 'Scheduled'])
    const rows = table.findAll('tbody tr').map((tr) => [tr.get('th').text(), ...tr.findAll('td').map((td) => td.text())])
    expect(rows).toEqual([
      ['send_sms', '5', '4', '3', '2'],
      ['send_email', '0', '1', '0', '9'],
      ['default', '0', '0', '0', '0'],
    ])
  })

  it('says the queues could not be read, instead of showing zeros, when the API had no answer for them', async () => {
    backend({ system: system({ queues: null }) })
    const w = await open()
    expect(queuesTable(w).find('table').exists()).toBe(false)
    expect(queuesTable(w).text()).toContain('could not be read')
  })
})

describe('the flow diagram (FE3b "Flow diagram")', () => {
  // jsdom has no layout, so the boxes the page would measure are given: the mock's grid at 1200 px.
  const rect = (l: number, t: number, w: number, h: number) => ({ left: l, top: t, width: w, height: h, right: l + w, bottom: t + h, x: l, y: t, toJSON: () => ({}) }) as DOMRect
  const GRID: Record<string, DOMRect> = {
    web: rect(0, 0, 200, 120), api: rect(220, 0, 200, 120), claude: rect(660, 0, 200, 120),
    crm: rect(0, 160, 200, 120), postgres: rect(220, 160, 200, 120), worker: rect(440, 160, 200, 120),
    sms: rect(660, 160, 200, 120), email: rect(660, 320, 200, 120), twilio: rect(900, 180, 100, 60), resend: rect(900, 340, 100, 60),
  }
  function stubLayout() {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const node = this.dataset.node
      if (node && GRID[node]) return GRID[node]!
      return this.classList.contains('sy-map') ? rect(0, 0, 1200, 480) : rect(0, 0, 0, 0)
    })
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function (this: HTMLElement) { return this.classList.contains('sy-map') ? 1200 : 0 } })
  }
  const edge = (w: VueWrapper, id: string) => w.get(`svg.sy-svg path#sy-e-${id}`)

  it('draws nothing where there is no room for it: the stations and the list of flows say it all on a narrow screen', async () => {
    backend()
    const w = await open()
    expect(w.findAll('svg.sy-svg path')).toHaveLength(0)
    expect(w.findAll('.sy-flows li')).toHaveLength(12)
  })

  it('draws the twelve flows of the mock, with the numbered badges and the fence around the internal network', async () => {
    stubLayout()
    backend()
    const w = await open()
    expect(w.findAll('svg.sy-svg path.e').map((p) => p.attributes('id'))).toEqual(
      ['web-api', 'api-claude', 'api-crm', 'api-pg', 'pg-worker', 'worker-crm', 'worker-sms', 'worker-email', 'sms-api', 'email-api', 'sms-twilio', 'email-resend'].map((id) => `sy-e-${id}`),
    )
    expect(w.findAll('svg.sy-svg .bd text').map((t) => t.text())).toEqual(Array.from({ length: 12 }, (_, i) => String(i + 1)))
    expect(w.find('svg.sy-svg rect.zone').exists()).toBe(true)
    expect(w.get('svg.sy-svg .zone-lab').text()).toBe('internal network · no published ports')
    expect(w.get('svg.sy-svg').attributes('aria-hidden')).toBe('true')
  })

  it('draws the flows to a provider this deployment does not call, and the call to Claude under the mock LLM, as off', async () => {
    stubLayout()
    backend()
    const w = await open()
    for (const id of ['sms-twilio', 'email-resend', 'api-claude']) expect(edge(w, id).classes()).toContain('e--off')
    for (const id of ['web-api', 'worker-sms', 'sms-api']) expect(edge(w, id).classes()).not.toContain('e--off')
  })

  it('lights the flows of a provider in prod mode and of the real Claude', async () => {
    stubLayout()
    backend({
      app: { environment: 'uat', llm: { mode: 'anthropic', model: 'claude-opus-5-5' } },
      system: system({ services: demoServices().map((s) => (s.name === 'email-service' ? { ...s, mode: 'prod' } : s)) }),
    })
    const w = await open()
    expect(edge(w, 'email-resend').classes()).not.toContain('e--off')
    expect(edge(w, 'sms-twilio').classes()).toContain('e--off')
    expect(edge(w, 'api-claude').classes()).not.toContain('e--off')
  })

  it('colours the flows of a station that is down, and only those', async () => {
    stubLayout()
    backend({ system: system({ services: demoServices().map((s) => (s.name === 'crm' ? { ...s, status: 'down' as const } : s)) }) })
    const w = await open()
    const down = w.findAll('svg.sy-svg path.e--down').map((p) => p.attributes('id'))
    expect(down).toEqual(['sy-e-api-crm', 'sy-e-worker-crm'])
  })

  it('shows a paused channel as hot on the map, with its label', async () => {
    stubLayout()
    backend({ system: system({ pacer: [pacer('sms', { paused: true, paused_until: '2026-11-27T12:00:03Z' }), pacer('email')] }) })
    const w = await open()
    expect(edge(w, 'worker-sms').classes()).toContain('e--hot')
    expect(edge(w, 'worker-email').classes()).not.toContain('e--hot')
    expect(w.get('svg.sy-svg .lab--hot').text()).toBe('429 · channel paused')
  })

  it('animates the flows only while a send queue has running jobs', async () => {
    setReduced(false)
    backend({ system: system({ queues: [queue('send_sms', { running: 3 }), queue('send_email'), queue('default')] }) })
    const w = await open()
    expect(w.get('.sy-map').classes()).toContain('is-flowing')
    mounted?.unmount()

    setActivePinia(createPinia())
    backend({ system: system({ queues: [queue('send_sms', { available: 900 }), queue('send_email'), queue('default', { running: 2 })] }) })
    const idle = await open()
    expect(idle.get('.sy-map').classes()).not.toContain('is-flowing')
  })

  it('never animates under reduced motion, whatever is running', async () => {
    setReduced(true)
    backend({ system: system({ queues: [queue('send_sms', { running: 3 }), queue('send_email', { running: 1 }), queue('default')] }) })
    const w = await open()
    expect(w.get('.sy-map').classes()).not.toContain('is-flowing')
  })

  it('writes the flows of the mock as a list under the map, with the real rate cap', async () => {
    backend({ app: { pacing: { sms_per_sec: 80, email_per_sec: 60, headroom: 0.1, target_sms_per_sec: 72, target_email_per_sec: 54 } } })
    const w = await open()
    const items = w.findAll('.sy-flows li').map((li) => li.text())
    expect(items[6]).toContain('worker → sms-service')
    expect(items[6]).toContain('80/s')
    expect(items[7]).toContain('60/s')
    expect(items[8]).toContain('HMAC-signed delivery reports')
  })
})

describe('polling (FE3b row 7)', () => {
  it('reads /v1/system at once and then every 3 s while the page is visible', async () => {
    const s = backend()
    await open()
    expect(s.to('/v1/system')).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(2999)
    expect(s.to('/v1/system')).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(s.to('/v1/system')).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(3000)
    expect(s.to('/v1/system')).toHaveLength(3)
  })

  it('stops while the page is hidden, and reads again the moment it is visible', async () => {
    const s = backend()
    await open()
    page.set('hidden')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(s.to('/v1/system')).toHaveLength(1)
    page.set('visible')
    await vi.advanceTimersByTimeAsync(0)
    await flushPromises()
    expect(s.to('/v1/system')).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(3000)
    expect(s.to('/v1/system')).toHaveLength(3)
  })

  it('stops when the page is left: no more requests and no timer left running', async () => {
    const s = backend()
    const w = await open()
    w.unmount()
    mounted = undefined
    await vi.advanceTimersByTimeAsync(60_000)
    expect(s.to('/v1/system')).toHaveLength(1)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('shows what the last poll saw, and updates when the next one differs', async () => {
    let queues = demoQueues()
    backend({ system: () => system({ queues }) })
    const w = await open()
    expect(facts(w, 'postgres')['jobs available']).toBe('0')
    queues = [queue('send_sms', { available: 77 }), queue('send_email'), queue('default')]
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(facts(w, 'postgres')['jobs available']).toBe('77')
  })

  it('a failed poll keeps the last values and says when they were last checked', async () => {
    let fail = false
    backend({
      system: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'the status could not be read' }) : system({ checked_at: '2026-11-27T12:00:00Z' })),
    })
    const w = await open()
    expect(w.find('.sy-stale').exists()).toBe(false)
    fail = true
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(w.get('.sy-stale').text()).toContain(`last checked ${clockTime('2026-11-27T12:00:00Z')}`)
    expect(pills(w, 'crm')).toEqual(['health up'])
    expect(w.find('.dp-banner--error').exists()).toBe(false)
    fail = false
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(w.find('.sy-stale').exists()).toBe(false)
  })
})

describe('the environment (FE3b row 8)', () => {
  const card = (w: VueWrapper) => w.get('section[aria-labelledby="sy-env-h"]')
  const row = (w: VueWrapper, env: string) => card(w).get(`tr[data-env="${env}"]`)

  it('says which environment this is, from /v1/app, with the shell\'s badge', async () => {
    backend()
    const w = await open()
    expect(card(w).get('.dp-env').text()).toContain('DEMO')
    expect(card(w).get('.dp-env').classes()).not.toContain('dp-env--uat')
    expect(card(w).get('h3').text()).toBe('Everything mocked. Nothing reaches a person.')
    expect(row(w, 'demo').attributes('aria-current')).toBe('true')
    expect(row(w, 'uat').attributes('aria-current')).toBeUndefined()
    expect(row(w, 'prod').attributes('aria-current')).toBeUndefined()
  })

  it('in UAT it says so, and the UAT row is the current one', async () => {
    backend({
      app: { environment: 'uat' },
      system: system({ services: demoServices().map((s) => (s.name === 'email-service' ? { ...s, mode: 'prod' } : s)) }),
    })
    const w = await open()
    expect(card(w).get('.dp-env').text()).toContain('UAT')
    expect(card(w).get('.dp-env').classes()).toContain('dp-env--uat')
    expect(card(w).get('h3').text()).toBe('Real email, to one allowlisted inbox.')
    expect(row(w, 'uat').attributes('aria-current')).toBe('true')
    expect(row(w, 'demo').attributes('aria-current')).toBeUndefined()
  })

  it('shows the other environments dimmed, each with how it is started', async () => {
    backend()
    const w = await open()
    expect(row(w, 'demo').text()).toContain('docker compose up')
    expect(row(w, 'uat').text()).toContain('the UAT compose file')
    expect(row(w, 'prod').text()).toContain('not set up')
    expect(row(w, 'demo').classes()).not.toContain('sy-env__dim')
    expect(row(w, 'uat').classes()).toContain('sy-env__dim')
    expect(row(w, 'prod').classes()).toContain('sy-env__dim')
  })

  it('is read-only: no switch, no button, no control, and a click on another environment changes nothing', async () => {
    const s = backend()
    const w = await open()
    expect(card(w).findAll('button, input, select, textarea, [role="group"], [aria-pressed]')).toHaveLength(0)
    const asked = s.asked.length
    await row(w, 'uat').trigger('click')
    await flushPromises()
    expect(row(w, 'demo').attributes('aria-current')).toBe('true')
    expect(row(w, 'uat').attributes('aria-current')).toBeUndefined()
    expect(card(w).get('.dp-env').text()).toContain('DEMO')
    expect(s.asked).toHaveLength(asked)
  })

  it('says what the LLM is, from /v1/app: the mock one keeps everything on the machine, the real one is the one call that leaves it', async () => {
    backend({ app: { llm: { mode: 'demo', model: 'claude-opus-5-5' } } })
    const w = await open()
    expect(card(w).text()).toContain('mock LLM drafts the proposals')
    mounted?.unmount()
    setActivePinia(createPinia())
    backend({ app: { llm: { mode: 'anthropic', model: 'claude-opus-5-5' } } })
    const real = await open()
    expect(card(real).text()).toContain('only the calls to Claude leave the machine')
  })

  it('warns when a service reports a mode this environment should not have: a demo with a real email service', async () => {
    backend({ system: system({ services: demoServices().map((s) => (s.name === 'email-service' ? { ...s, mode: 'prod' } : s)) }) })
    const w = await open()
    const alert = card(w).get('[role="alert"]')
    expect(alert.text()).toContain('email-service is in prod mode')
    expect(alert.text()).toContain('demo')
  })

  it('does not warn when the modes match the environment', async () => {
    backend()
    const w = await open()
    expect(card(w).find('[role="alert"]').exists()).toBe(false)
  })
})

describe('errors (FE3b row 9)', () => {
  it('shows the problem\'s own sentence with Retry when the status cannot be read at all, and Retry reads it again', async () => {
    let fail = true
    const s = backend({ system: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'the status page could not reach its database; try again in a moment' }) : system()) })
    const w = await open()
    const banner = w.get('.dp-banner--error')
    expect(banner.attributes('role')).toBe('alert')
    expect(banner.text()).toContain('We could not read the system status')
    expect(banner.text()).toContain('the status page could not reach its database; try again in a moment')
    expect(banner.text()).not.toMatch(/503|Service Unavailable/)
    expect(w.find('.sy-map').exists()).toBe(false)

    fail = false
    const before = s.to('/v1/system').length
    await banner.get('button').trigger('click')
    await flushPromises()
    expect(s.to('/v1/system').length).toBe(before + 1)
    expect(w.find('.dp-banner--error').exists()).toBe(false)
    expect(w.find('.sy-map').exists()).toBe(true)
  })

  it('a proxy\'s HTML error page reads as a sentence, never "Bad Gateway"', async () => {
    backend({ system: new Response('<html>Bad Gateway</html>', { status: 502, statusText: 'Bad Gateway', headers: { 'Content-Type': 'text/html' } }) })
    const w = await open()
    expect(w.get('.dp-banner--error').text()).not.toMatch(/Bad Gateway|502/)
    expect(w.get('.dp-banner--error').text()).toMatch(/could not read/i)
  })

  it('/v1/app failing does not hide the stack: the environment says it is not reported', async () => {
    backend({ app: problemResponse(503, { code: 'unavailable', detail: 'busy' }) })
    const w = await open()
    expect(w.find('.sy-map').exists()).toBe(true)
    expect(w.get('section[aria-labelledby="sy-env-h"]').text()).toContain('could not read the environment')
  })
})

