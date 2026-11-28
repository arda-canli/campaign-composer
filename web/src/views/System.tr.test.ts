import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLocale } from '@/i18n'
import { appInfo, demoServices, pacer, queue, system } from '@/test/fixtures'
import { problemResponse } from '@/test/helpers'
import { englishLeftovers } from '@/test/i18n'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { testRouter } from '@/test/router'
import { serve } from '@/test/serve'
import { useVisibility } from '@/test/visibility'
import { clockTimeMs } from '@/utils/time'
import System from './System.vue'

useFrameClock()
useVisibility()

const NOW = new Date('2026-11-27T12:00:00Z')
let mounted: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(NOW)
  setReduced(true)
  setLocale('tr')
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.restoreAllMocks()
  Reflect.deleteProperty(HTMLElement.prototype, 'clientWidth')
})

function backend(over: { app?: Parameters<typeof appInfo>[0]; system?: ReturnType<typeof system> | Response } = {}) {
  return serve({ '/v1/app': () => appInfo(over.app), '/v1/system': () => over.system ?? system() })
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
// Service names, protocol words and code are technical identifiers kept as they are; every
// sentence around them must be Turkish.
const clean = (w: VueWrapper) => expect(englishLeftovers(w.text())).toEqual([])

describe('Health in Turkish', () => {
  it('the page head, the stack legend, the flows and the cards', async () => {
    backend()
    const w = await open()
    expect(w.get('.dp-pagehead .dp-eyebrow').text()).toBe('Sistem durumu')
    expect(w.get('h1').text()).toBe('Her servis, durumu ve modu')
    expect(w.get('.dp-pagehead__actions .dp-health').text()).toBe('tüm servisler çalışıyor')
    expect(w.get('#sy-map-note').text()).toMatch(/^Düz çizgi: istekler\. Yeşil kesik çizgi: imzalı teslim raporları\. Kontrol: \d\d:\d\d:\d\d\.$/)
    expect(w.get('ol.sy-flows').attributes('aria-label')).toBe('Servisler arası akışlar')
    const flows = w.findAll('ol.sy-flows li').map((li) => li.text())
    expect(flows).toHaveLength(12)
    expect(flows[0]).toContain('web → api · nginx üzerinden')
    expect(flows[6]).toContain('bearer token, Idempotency-Key, üst sınır 100/s')
    expect(flows[7]).toContain('aynı sözleşme, kendi üst sınırı 100/s')
    expect(w.text()).toContain('Uygulama servisleriyle nasıl konuşur')
    expect(w.text()).toContain('İç ağ. Yalnızca web bir port yayınlar')
    expect(w.text()).toContain('Sağlık ve metrik uç noktaları')
    expect(w.text()).toContain('Günlükler JSON biçimindedir')
    clean(w)
  })

  it('the stations: pills, facts and roles', async () => {
    backend({ system: system({ pacer: [pacer('sms', { reserved_ahead_ms: 412 }), pacer('email')] }) })
    const w = await open()
    expect(w.get('article[data-node="web"] .sy-st__head .dp-health').text()).toBe('buradasınız')
    expect(station(w, 'api').get('.sy-st__head .dp-health').text()).toBe('durum çalışıyor')
    expect(station(w, 'sms').findAll('.sy-st__head .dp-health').map((p) => p.text())).toEqual(['durum çalışıyor', 'mod mock'])
    const labels = station(w, 'sms').findAll('.sy-kv dt').map((d) => d.text())
    expect(labels).toEqual(['gecikme', 'hedef hız', 'üst sınır', 'önceden ayrılan'])
    expect(station(w, 'postgres').findAll('.sy-kv dt').map((d) => d.text())).toEqual(['gecikme', 'hazır iş', 'yeniden denenen iş'])
    expect(station(w, 'claude').get('.sy-st__role').text()).toBe('Demo LLM (senaryolu); makineden hiçbir şey çıkmaz')
    expect(station(w, 'twilio').get('.sy-st__role').text()).toBe('kullanılmıyor: mock modu')
    expect(station(w, 'sms').get('.sy-st__role').text()).toContain('Twilio’yu taklit eder')
  })

  it('a service that is down, one that did not report, and a paused channel', async () => {
    const until = '2026-11-27T12:00:03.412Z'
    backend({
      system: system({
        services: demoServices().filter((s) => s.name !== 'worker').map((s) => (s.name === 'crm' ? { ...s, status: 'down' as const } : s)),
        pacer: [pacer('sms', { paused: true, paused_until: until }), pacer('email')],
      }),
    })
    const w = await open()
    expect(w.get('.dp-pagehead__actions .dp-health').text()).toBe('1 servis çalışmıyor')
    expect(station(w, 'worker').get('.sy-st__head .dp-health').text()).toBe('durum bildirilmedi')
    expect(station(w, 'sms').get('.sy-jam').text()).toBe(`DURAKLATILDI, bitiş ${clockTimeMs(until)}`)
    clean(w)
  })

  it('the pacer that could not be read', async () => {
    backend({ system: system({ pacer: null }) })
    const w = await open()
    expect(station(w, 'sms').text()).toContain('hedef hız')
    expect(station(w, 'sms').text()).toContain('bildirilmedi')
  })

  it('the queues panel, and the same panel when the queues could not be read', async () => {
    backend({ system: system({ queues: [queue('send_sms', { available: 3 })] }) })
    const w = await open()
    const panel = w.get('section.sy-queues')
    expect(panel.get('h2').text()).toBe('İş kuyrukları')
    expect(panel.findAll('thead th').map((t) => t.text())).toEqual(['Kuyruk', 'Hazır', 'Çalışıyor', 'Yeniden denenecek', 'Zamanlanmış'])
    expect(panel.get('caption').text()).toBe('Kuyruk başına işler')
    expect(panel.text()).toContain('send_sms ve send_email gönderim kuyruklarıdır')
    mounted?.unmount()
    backend({ system: system({ queues: null }) })
    const w2 = await open()
    expect(w2.get('section.sy-queues').text()).toContain('Kuyruk derinlikleri şimdi okunamadı.')
    clean(w2)
  })

  it('the environment card, for demo and for UAT, and a mode that does not match', async () => {
    backend()
    const w = await open()
    const env = w.get('section.sy-envcard')
    expect(env.get('h2').text()).toBe('Ortamlar: neler mock, neler gerçek')
    expect(env.get('h3').text()).toBe('Her şey mock. Kimseye ulaşmaz.')
    expect(env.text()).toContain('Öneriler mock LLM ile hazırlanır')
    expect(env.findAll('thead th').map((t) => t.text())).toEqual(['Kurulum', 'sms-service', 'email-service', 'Kimler alabilir'])
    expect(env.get('tr[data-env="demo"]').text()).toContain('Hiç kimse.')
    expect(env.get('tr[data-env="uat"]').text()).toContain('UAT compose dosyası')
    expect(env.get('caption').text()).toContain('aynı sözleşmeyi görür')
    mounted?.unmount()

    backend({ app: { environment: 'uat', llm: { mode: 'anthropic', model: 'claude-opus-5-5' } }, system: system({ services: demoServices().map((s) => (s.name === 'sms-service' ? { ...s, mode: 'prod' } : s)) }) })
    const w2 = await open()
    const uat = w2.get('section.sy-envcard')
    expect(uat.get('h3').text()).toBe('Gerçek e-posta, izin listesindeki tek bir gelen kutusuna.')
    expect(uat.text()).toContain('Claude, önerileri Messages API ile hazırlar')
    expect(uat.get('[role="alert"]').text()).toBe('sms-service: mod prod, oysa UAT ortamında beklenen mod mock. Bir şey göndermeden önce kontrol edin.')
  })

  it('a status that could not be read, with a retry; and the loading line', async () => {
    serve({ '/v1/app': () => appInfo(), '/v1/system': () => problemResponse(503, { code: 'unavailable' }) })
    const w = await open()
    const alert = w.get('[role="alert"]')
    expect(alert.text()).toContain('Sistem durumu okunamadı')
    expect(alert.text()).toContain('Hizmet şimdilik yanıt vermiyor')
    expect(alert.get('button').text()).toContain('Tekrar dene')
    clean(w)
  })

  it('a stale poll says so', async () => {
    let calls = 0
    serve({ '/v1/app': () => appInfo(), '/v1/system': () => (++calls === 1 ? system() : problemResponse(503, { code: 'unavailable' })) })
    const w = await open()
    await vi.advanceTimersByTimeAsync(3100)
    await flushPromises()
    expect(w.get('.sy-stale').text()).toMatch(/^Şimdi yenilenemedi · son kontrol \d\d:\d\d:\d\d; son değerler gösteriliyor\.$/)
  })

  it('switching to English changes the words without a remount', async () => {
    backend()
    const w = await open()
    setLocale('en')
    await flushPromises()
    expect(w.get('h1').text()).toBe('Every service, its health and its mode')
    expect(w.get('section.sy-queues h2').text()).toBe('Job queues')
    expect(station(w, 'sms').get('.sy-st__head .dp-health').text()).toBe('health up')
  })

  it('the diagram: the fence, the outside mark and the labels of the flows', async () => {
    // jsdom has no layout, so the boxes the page would measure are given: the mock's grid at 1200 px.
    const rect = (l: number, t: number, w: number, h: number) => ({ left: l, top: t, width: w, height: h, right: l + w, bottom: t + h, x: l, y: t, toJSON: () => ({}) }) as DOMRect
    const GRID: Record<string, DOMRect> = {
      web: rect(0, 0, 200, 120), api: rect(220, 0, 200, 120), claude: rect(660, 0, 200, 120),
      crm: rect(0, 160, 200, 120), postgres: rect(220, 160, 200, 120), worker: rect(440, 160, 200, 120),
      sms: rect(660, 160, 200, 120), email: rect(660, 320, 200, 120), twilio: rect(900, 180, 100, 60), resend: rect(900, 340, 100, 60),
    }
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const node = this.dataset.node
      if (node && GRID[node]) return GRID[node]!
      return this.classList.contains('sy-map') ? rect(0, 0, 1200, 480) : rect(0, 0, 0, 0)
    })
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function (this: HTMLElement) { return this.classList.contains('sy-map') ? 1200 : 0 } })
    backend({ system: system({ pacer: [pacer('sms', { paused: true, paused_until: '2026-11-27T12:00:03Z' }), pacer('email')] }) })
    const w = await open()
    expect(w.get('svg.sy-svg .zone-lab').text()).toBe('iç ağ · yayınlanan port yok')
    expect(w.get('p.sy-ext1').text()).toBe('dışarısı →')
    const labels = w.findAll('svg.sy-svg text.lab').map((t) => t.text())
    expect(labels).toContain('Messages API · araç kullanımı')
    expect(labels).toContain('izin kontrolü')
    expect(labels).toContain('imzalı teslim raporları')
    expect(labels).toContain('429 · kanal duraklatıldı')
  })
})
