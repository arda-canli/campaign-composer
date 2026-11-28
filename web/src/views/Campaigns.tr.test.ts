import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CampaignSummary } from '@/api'
import { setLocale } from '@/i18n'
import { audience, providerStats, channelStats, queue, service, stateCounts, summary, system } from '@/test/fixtures'
import { installFakeEventSource, problemResponse } from '@/test/helpers'
import { englishLeftovers } from '@/test/i18n'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { testRouter } from '@/test/router'
import { serve } from '@/test/serve'
import Campaigns from './Campaigns.vue'

useFrameClock()

const NOW = new Date('2026-11-27T12:00:00Z')
const ago = (days: number) => new Date(NOW.getTime() - days * 86_400_000).toISOString()
const id = (n: number) => `0190e000-0000-7000-8000-${String(n).padStart(12, '0')}`
const camp = (n: number, over: Partial<CampaignSummary> = {}): CampaignSummary =>
  summary({ id: id(n), name: `Kampanya ${n}`, created_at: ago(1), updated_at: ago(0.01), ...over })

let mounted: VueWrapper | undefined
beforeEach(() => {
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(NOW)
  setReduced(true)
  installFakeEventSource()
  setLocale('tr')
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
})

function backend(campaigns: CampaignSummary[], extra: Parameters<typeof serve>[0] = {}) {
  return serve({ '/v1/campaigns': () => ({ campaigns, next: null }), '/v1/system': () => system(), ...extra })
}
async function open() {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = testRouter('/app')
  await router.isReady()
  const w = mount(Campaigns, { global: { plugins: [pinia, router] }, attachTo: document.body })
  mounted = w
  await flushPromises()
  return w
}
// The campaign names above are fixture data.
const clean = (w: VueWrapper) => expect(englishLeftovers(w.text())).toEqual([])

describe('Campaigns in Turkish', () => {
  it('the first-run empty state', async () => {
    backend([])
    const w = await open()
    expect(w.get('h1').text()).toBe('Kampanyalar')
    expect(w.text()).toContain('Henüz kampanya yok')
    expect(w.text()).toContain('Yeni kampanya')
    expect(w.text()).toContain('Ya da bir örnekle başlayın')
    expect(w.text()).toContain('Henüz gönderim yok. Servisler çalışıyor.')
    expect(w.get('section.pg-empty').attributes('aria-label')).toBe('İlk kampanya')
    clean(w) // the example briefs are Turkish already
  })

  it('a service that is down is said in the lede', async () => {
    backend([], { '/v1/system': () => system({ services: [service('crm', { status: 'down' })] }) })
    const w = await open()
    expect(w.text()).toContain('Bir servis çalışmıyor: ilk gönderimden önce Sistem durumu sayfasına bakın.')
  })

  it('the populated list: tiles, strip, filters, table, row sentences, cells', async () => {
    const rows = [
      camp(5, { status: 'sending', audience: audience(1284), totals: stateCounts({ queued: 400, delivered: 100 }) }),
      camp(4, { status: 'draft', audience: audience(612) }),
      camp(3, { status: 'scheduled', audience: audience(10), send_at: new Date(NOW.getTime() + 2 * 3_600_000).toISOString() }),
      camp(2, { status: 'completed', audience: audience(4210), totals: stateCounts({ delivered: 4117, undelivered: 93, skipped: 3 }) }),
      camp(1, { status: 'failed', totals: stateCounts({ failed: 12 }) }),
    ]
    backend(rows, {
      [`/v1/campaigns/${id(2)}/provider-stats`]: () => providerStats({ sms: channelStats({ duplicate_recipients: 0 }), email: null }),
    })
    const w = await open()
    const text = w.text()
    for (const s of ['Şu anda gönderilen', 'Sizi bekleyen', 'Gönderilen, son 7 gün', 'Mükerrer', 'incelenmeye hazır', 'Servisler', 'Sistem durumu ve metrikler']) expect(text).toContain(s)
    expect(text).toContain('Bir kampanya şu anda gönderiliyor. Satırı canlı güncellenir.')
    expect(text).toContain('e-posta bildirilmedi')
    expect(text).toContain('1.284 kişi · şimdi gönderiliyor')
    expect(text).toContain('Zamanlandı')
    expect(text).toContain('Zamanlamayı iptal et')
    expect(text).toContain('canlı')
    expect(text).toContain('4.213 mesaj · 3 atlandı')
    expect(w.findAll('.pg-filter button').map((b) => b.text())).toEqual(['Tümü5', 'Gönderiliyor1', 'Zamanlandı1', 'Sizi bekleyen1', 'Tamamlandı1', 'Başarısız1'])
    expect(w.findAll('thead th').map((th) => th.text())).toEqual(['Kampanya', 'Durum', 'Kanal başına ilerleme', 'Gönderilen', 'Teslim edilen', 'Güncellenme'])
    expect(w.get('tr[data-id] td[data-label="Durum"]').text()).toBe('gönderiliyor')
    expect(w.get('.pg-filter').attributes('aria-label')).toBe('Kampanyaları göster')
    expect(w.get('input[type="search"]').attributes('placeholder')).toBe('Kampanya ara')
    expect(w.get('.pg-services').attributes('aria-label')).toBe('Servis durumu')
    expect(w.get('.pg-services').text()).toContain('crm çalışıyor')
    expect(w.get('section.pg-tally').attributes('aria-label')).toBe('Bir bakışta')
    expect(w.get('p[role="status"].dp-sr').text()).toBe('5 kampanyadan 5 tanesi gösteriliyor.')
    // A relative time and the channel names.
    expect(w.text()).toMatch(/\d+ dk önce|az önce|bugün/)
    clean(w)
  })

  it('no match: the empty table says so and offers every campaign', async () => {
    backend([camp(1, { status: 'completed' })])
    const w = await open()
    await w.get('input[type="search"]').setValue('zzz')
    await flushPromises()
    expect(w.get('tr.pg-none').text()).toContain('Eşleşen kampanya yok.')
    expect(w.get('tr.pg-none').text()).toContain('Tümünü göster')
    clean(w)
  })

  it('a list that could not load', async () => {
    serve({ '/v1/campaigns': () => problemResponse(503, { code: 'unavailable' }), '/v1/system': () => system() })
    const w = await open()
    expect(w.get('[role="alert"]').text()).toContain('Kampanyalarınız yüklenemedi')
    expect(w.get('[role="alert"]').text()).toContain('Hizmet şimdilik yanıt vermiyor')
    expect(w.get('[role="alert"] button').text()).toContain('Tekrar dene')
    clean(w)
  })

  it('the queue pill and a service that did not report', async () => {
    backend([camp(1, { status: 'completed' })], { '/v1/system': () => system({ services: [service('crm')], queues: [queue('send_sms', { available: 2 })] }) })
    const w = await open()
    expect(w.get('.pg-services').text()).toContain('sms-service bildirilmedi')
    expect(w.get('.pg-services').text()).toContain('queue 2 iş')
  })

  it('switching to English changes the words without a remount', async () => {
    backend([camp(1, { status: 'completed', audience: audience(3) })])
    const w = await open()
    expect(w.get('h1').text()).toBe('Kampanyalar')
    setLocale('en')
    await flushPromises()
    expect(w.get('h1').text()).toBe('Campaigns')
    expect(w.text()).toContain('3 people · finished')
    expect(w.get('thead').text()).toContain('Progress per channel')
  })
})
