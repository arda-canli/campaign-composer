import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { setLocale } from '@/i18n'
import { campaignOf } from '@/test/composeFixtures'
import { useDialogStub } from '@/test/dialog'
import { channelCounts, channelStats } from '@/test/fixtures'
import { problemResponse } from '@/test/helpers'
import { englishLeftovers } from '@/test/i18n'
import { CID, failedCampaign, MESSAGES, messageRow, PATH, provider, reasonOf, runStats, sendingCampaign, STATS, type LiveBackend } from '@/test/liveFixtures'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { composeRun, emailRun, reportBackend, smsRun } from '@/test/reportFixtures'
import Report from './Report.vue'

// The campaign report in Turkish (I18N-5): every state the English tests cover, with no English left over.
const env = useFrameClock()
useDialogStub()
const NOW = new Date('2026-11-27T14:03:00Z')
let mounted: VueWrapper | undefined
// Fixture data, not chrome: the campaign's name, a server sentence for a code the report has no Turkish for.
const DATA = ['Sepet hatırlatma · %30', 'Health and metrics']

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
  vi.unstubAllGlobals()
})

async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}
async function open(over: Parameters<typeof reportBackend>[0] = {}, extra: Parameters<typeof reportBackend>[1] = {}): Promise<LiveBackend & { w: VueWrapper }> {
  const be = reportBackend(over, extra)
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
  const pinia = createPinia()
  setActivePinia(pinia)
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { ...be, w: mounted }
}
const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const text = (w: VueWrapper) => squash(w.text())
const rp = (w: VueWrapper, name: string) => squash(w.get(`[data-rp="${name}"]`).text())
const printed = (w: VueWrapper, channel: string) => w.findAll(`[data-rp="receipt-${channel}"] .dp-receipt__row`).map((r) => squash(r.text()))

describe('the report in Turkish: a finished campaign', () => {
  it('words the header, the claims and the tiles', async () => {
    const { w } = await open()
    expect(rp(w, 'sub')).toContain('Onaylayan: Elif K.')
    expect(w.get('[data-rp="claims"]').attributes('aria-label')).toBe('Bu gönderimin kanıtladıkları')
    expect(rp(w, 'claim-cap-sms')).toContain('SMS hiçbir zaman 100/s üstüne çıkmadı · en yoğun saniye 100/s')
    expect(rp(w, 'claim-cap-sms')).toContain('sağlayıcıda ölçüldü · kayan 1 sn penceresi')
    expect(rp(w, 'claim-cap-sms')).toContain('Kanıtlandı:')
    expect(rp(w, 'claim-final')).toContain('Her mesajın tek bir son durumu var · 2.070 / 2.070')
    expect(rp(w, 'claim-duplicates')).toContain('49 yeniden deneme boyunca 0 mükerrer')
    expect(rp(w, 'claim-consent')).toContain('İzin gönderim anında yeniden kontrol edildi · 3 atlandı · Gönderimden önce izin geri çekildi')
    expect(rp(w, 'claim-reports')).toContain('2.054 teslim raporu uygulandı: imzalı geri çağrılar, kaybolanlar için ayrıca uzlaştırıcı · 0 geç geldi')
    expect(rp(w, 'messages-head')).toBe('Mesajlar · her SMS ve e-posta ayrı sayılır')
    expect(w.get('[data-rp="tiles"]').attributes('aria-label')).toBe('Gönderim sayılarla')
    const tiles = squash(w.get('[data-rp="tiles"]').text())
    for (const word of ['Teslim edilen', 'Gönderim süresi', 'Hız', 'Yeniden deneme', 'Mükerrer', 'sağlayıcıda ölçüldü']) expect(tiles).toContain(word)
    expect(tiles).toContain('/s en yüksek (sağlayıcıda)')
    expect(tiles).toContain('Hiç kimse aynı mesajı iki kez almadı.')
    expect(tiles).toContain('SMS %98,7')
  })

  it('words the print run, the funnel, the reasons, the retries, the languages and the drafting record', async () => {
    const { w } = await open()
    const sms = printed(w, 'sms')
    expect(sms[0]).toBe('SMS · baskı 01')
    for (const line of ['Huni F5', 'Başarısızlıklar, nedene göre 26', 'Yeniden denemeler, nedene göre 37', 'Hız ayarı S1', 'Gecikme T1']) expect(sms).toContain(line)
    expect(sms.some((l) => l.startsWith('onayda kuyruğa alınan'))).toBe(true)
    expect(sms.some((l) => l.startsWith('teslim oranı') && l.includes('%98,7'))).toBe(true)
    expect(sms.some((l) => l.includes('gönderimde başarısız · invalid_recipient'))).toBe(true)
    expect(sms.some((l) => l.includes('başarısız · Geçersiz telefon numarası veya e-posta adresi'))).toBe(true)
    expect(sms.some((l) => l.startsWith('gönderim süresi') && l.includes('12,0 sn'))).toBe(true)
    expect(sms.some((l) => l.startsWith('ortalama hız') && l.includes('90,8/s'))).toBe(true)
    expect(sms.some((l) => l.startsWith('kuyruk → kabul') && l.includes('140 ms / 620 ms / 1,8 sn'))).toBe(true)
    expect(rp(w, 'funnel-sms')).toContain('onayda kuyruğa alınan')
    expect(rp(w, 'funnel-sms')).toContain('3 atlandı · Gönderimden önce izin geri çekildi')
    expect(rp(w, 'funnel-email')).toContain('atlanan yok')
    expect(rp(w, 'reasons')).toContain('Teslim edilmeyenler, nedene göre')
    expect(rp(w, 'reasons-count')).toBe('37 / 2.070')
    expect(rp(w, 'reasons')).toContain('Telefona ulaşılamadı (kapalı veya kapsama alanı dışında)')
    expect(rp(w, 'reasons')).toContain('Sağlayıcının kalıcı olarak reddettiği (422) mesaj asla yeniden denenmez')
    expect(rp(w, 'reasons')).toContain('izinleri Elif K. onayladıktan sonra geri çekildi')
    expect(rp(w, 'retries')).toContain('Yeniden denemeler, nedene göre')
    expect(rp(w, 'retries')).toContain('49 yeniden deneme · sağlayıcıda 0 mükerrer')
    expect(rp(w, 'retries')).toContain('1 tekrar yanıt olarak döndü')
    expect(w.get('[data-rp="reason-row"]').attributes('aria-label')).toMatch(/mesajını göster: teslim edilemedi, /)
    expect(rp(w, 'drafting')).toContain('Bu kampanya nasıl hazırlandı')
    expect(rp(w, 'drafting')).toContain('Her öneri kaydedilmeden önce sunucu tarafından doğrulandı; 1 düzeltme gerekti.')
    expect(rp(w, 'drafting')).toContain('İyileştirme · Elif K.')
    expect(rp(w, 'drafting')).toContain('soru sordu')
    expect(rp(w, 'draft-totals')).toContain('3 çalıştırma · 7 tur')
    expect(rp(w, 'people-head')).toContain('Kişiler · her müşteri bir kez sayılır')
    expect(rp(w, 'people-note')).toContain('SMS ve e-posta alan bir kişi')
  })

  it('leaves no English word on the page', async () => {
    const { w } = await open()
    const data = [...DATA, 'Idempotency-Key', 'p50 / p95 / max', 'uuid5']
    expect(englishLeftovers(text(w), data)).toEqual([])
  })

  it('writes the language split in Turkish', async () => {
    const run = smsRun({ languages: [{ language: 'tr', total: 1000, states: { delivered: 950, failed: 9, skipped: 3 } as never }, { language: 'en', total: 102, states: { delivered: 100 } as never }, { language: null, total: 0, states: {} as never }] })
    const { w } = await open({ stats: runStats(run, emailRun()) })
    expect(rp(w, 'languages')).toContain('Diller')
    expect(rp(w, 'languages-sms')).toContain('Türkçe 1.000 mesaj · 950 gönderildi · 950 teslim edildi · 9 başarısız · 3 atlandı')
    expect(rp(w, 'languages-sms')).toContain('İngilizce 102 mesaj')
    expect(rp(w, 'languages-sms')).toContain('Dil kaydı yok')
  })

  it('opens a reason in the drawer with Turkish words, and a code with no Turkish keeps the server\'s sentence', async () => {
    const stats = runStats(smsRun({ reasons: [reasonOf('failed', 'brand_new', 'Only the server words this', 2)] }), emailRun())
    const rows = [messageRow({ state: 'failed', error_code: 'brand_new', first_name: 'Can' })]
    const { w } = await open({ stats }, { [MESSAGES]: () => ({ messages: rows, next: null }) })
    await w.get('[data-key="sms:failed:brand_new"]').trigger('click')
    await settle()
    const drawer = squash(w.get('dialog').text())
    expect(drawer).toContain('SMS · başarısız · Only the server words this')
    expect(drawer).toContain('2 mesaj başarısız durumunda bitti, kod: brand_new')
    expect(drawer).toContain('Durumu başarısız olan tüm mesajlar')
    expect(englishLeftovers(drawer, ['Only the server words this', 'Can'])).toEqual([])
  })

  it('switches to English without a remount', async () => {
    const { w } = await open()
    setLocale('en')
    await settle()
    expect(rp(w, 'claim-final')).toContain('Every message has one final state · 2,070 of 2,070')
    expect(printed(w, 'sms')[0]).toBe('SMS · print run 01')
    expect(rp(w, 'reasons-count')).toBe('37 of 2,070')
  })
})

describe('the report in Turkish: the other states', () => {
  it('a campaign still sending is partial, and says so', async () => {
    const sms = smsRun({ states: { queued: 351, sending: 5, accepted: 20, delivered: 700, undelivered: 14, failed: 9, skipped: 3 }, reports: { applied: 714, stale: 0 }, timing: { first_queued: '2026-11-27T14:02:06Z', first_accepted: '2026-11-27T14:02:06.2Z', last_accepted: '2026-11-27T14:02:12.2Z', last_finished: null } })
    const { w } = await open({ campaign: sendingCampaign(), stats: runStats(sms, emailRun()) })
    expect(rp(w, 'sending')).toContain('Bu kampanya hâlâ gönderiliyor')
    expect(rp(w, 'sending')).toContain('kısmidir ve son teslim raporu gelene kadar değişmeye devam eder')
    expect(rp(w, 'sub')).toContain('itibarıyla gönderiliyor · hâlâ sürüyor')
    expect(printed(w, 'sms')[0]).toBe('SMS · baskı 01 · kısmi')
    expect(rp(w, 'claim-duplicates')).toContain('(şimdiye kadar)')
    expect(rp(w, 'claim-final')).toContain('Son durumu olan mesaj:')
    expect(rp(w, 'claim-final')).toContain('351 kuyrukta')
    expect(rp(w, 'claim-final')).toContain('20 teslim raporu bekliyor')
    expect(englishLeftovers(text(w), [...DATA, 'Idempotency-Key', 'p50 / p95 / max'])).toEqual([])
  })

  it('a campaign being queued, a draft, a failed one and an empty one', async () => {
    const queued = await open({ campaign: sendingCampaign({ status: 'approving', materialized_at: null, counts: channelCounts() }), stats: runStats(null, null) })
    expect(rp(queued.w, 'sending')).toContain('Sayılar, ilk mesaj kuyruğa alınır alınmaz görünür.')
    queued.w.unmount()
    const draft = await open({ campaign: campaignOf({ status: 'draft', name: 'Taslak' }) })
    expect(rp(draft.w, 'draft')).toContain('Bu kampanya gönderilmedi')
    expect(rp(draft.w, 'draft')).toContain('Taslağa dön')
    draft.w.unmount()
    const failed = await open({ campaign: failedCampaign('boom') })
    expect(rp(failed.w, 'failed')).toContain('Baskı makinesi durdu')
    expect(rp(failed.w, 'failed')).toContain('Neden: boom.')
    failed.w.unmount()
    const empty = await open({ campaign: failedCampaign('x', { status: 'completed', counts: channelCounts() }), stats: runStats(null, null) })
    expect(rp(empty.w, 'nothing')).toContain('Hiçbir şey kuyruğa alınmadı')
  })

  it('the loading line, a load error and unreadable statistics', async () => {
    const missing = await open({}, { [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'campaign not found' }) })
    expect(rp(missing.w, 'load-error')).toContain('Bu kampanya açılamadı')
    expect(rp(missing.w, 'load-error')).toContain('Aradığınız kayıt bulunamadı.')
    expect(rp(missing.w, 'to-campaigns')).toBe('Kampanyalar')
    missing.w.unmount()
    const broken = await open({}, { [STATS]: () => problemResponse(503, { code: 'unavailable', detail: 'try again' }) })
    expect(rp(broken.w, 'stats-error')).toContain('Bu gönderimin sayıları okunamadı')
    expect(rp(broken.w, 'stats-retry')).toBe('Tekrar dene')
  })

  it('a provider that did not report makes the claims and tiles say so in Turkish', async () => {
    const { w } = await open({ provider: provider({ sms: null, email: channelStats({ max_in_any_second: 90 }) }) })
    expect(rp(w, 'claim-cap-sms')).toContain('SMS: sağlayıcı en yoğun saniyeyi bildirmedi')
    expect(rp(w, 'claim-duplicates')).toContain('Mükerrer ölçülemedi: SMS bildirmedi')
    expect(rp(w, 'tile-duplicates')).toContain('SMS: bildirilmedi')
    expect(rp(w, 'tile-duplicates')).toContain('Gönderimin bir kısmı ölçülemedi')
  })

  it('the drafting record has its states in Turkish', async () => {
    const empty = await open({ runs: { runs: [] } })
    expect(rp(empty.w, 'draft-empty')).toBe('Elle hazırlandı: bu kampanya için kayıtlı bir oluşturma çalıştırması yok.')
    empty.w.unmount()
    const failed = await open({ runs: { runs: [composeRun({ end: 'failed', failure_code: 'refusal' }), composeRun({ end: 'canceled' })] } })
    expect(rp(failed.w, 'drafting')).toContain('başarısız · refusal')
    expect(rp(failed.w, 'drafting')).toContain('pazarlamacı durdurdu')
    expect(rp(failed.w, 'drafting')).toContain('hiç düzeltme gerekmedi')
    failed.w.unmount()
    const broken = await open({}, { [`${PATH}/runs`]: () => problemResponse(503, { code: 'unavailable', detail: 'x' }) })
    expect(rp(broken.w, 'draft-error')).toContain('Oluşturma kayıtları okunamadı.')
  })
})
