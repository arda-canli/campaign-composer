import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { MessageDetail } from '@/api'
import { setLocale } from '@/i18n'
import { problemResponse } from '@/test/helpers'
import { englishLeftovers } from '@/test/i18n'
import { attempt, CID, messageDetail, MID, NAME, PATH, sendingCampaign } from '@/test/liveFixtures'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { serve } from '@/test/serve'
import MessageInspector from './MessageInspector.vue'

// The message inspector in Turkish (I18N-5): the page, the paper, the timeline and the consent sentences.
const env = useFrameClock()
let mounted: VueWrapper | undefined
beforeEach(() => {
  setActivePinia(createPinia())
  setReduced(true)
  setLocale('tr')
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.unstubAllGlobals()
})
const MSG = `${PATH}/messages/${MID}`

async function open(detail: MessageDetail | Response = messageDetail(), extra: Parameters<typeof serve>[0] = {}) {
  serve({ [MSG]: () => detail, [PATH]: () => sendingCampaign({ status: 'completed' }), ...extra })
  const Stub = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app/c/:id/live', name: 'live', component: Stub },
      { path: '/app/c/:id/report', name: 'report', component: Stub },
      { path: '/app/c/:id/m/:mid', name: 'message', component: MessageInspector },
    ],
  })
  void router.push(`/app/c/${CID}/m/${MID}`)
  await router.isReady()
  const pinia = createPinia()
  setActivePinia(pinia)
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
  return mounted
}
const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const rows = (w: VueWrapper) => w.findAll('[data-lv="receipt-row"]').map((r) => squash(r.get('[data-lv="row-text"]').text()))
const DATA = [NAME, 'Selam Elif, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.']

describe('the inspector in Turkish', () => {
  it('writes the header, the cards and the paper in Turkish, with no English left', async () => {
    const w = await open()
    const t = squash(w.text())
    expect(t).toContain('Mesaj denetimi')
    expect(squash(w.get('[data-lv="title"]').text())).toBe('Mesaj #9b2e6c1d')
    expect(t).toContain('Canlı gönderim')
    expect(t).toContain('Kampanya raporu')
    expect(t).toContain('Elif için kişiselleştirilmiş metin')
    expect(t).toMatch(/\/ 160 · \S+ · \d+ SMS parçası/)
    expect(t).toContain('Anahtar')
    expect(t).toContain('aynı zamanda mesaj kimliği')
    expect(t).toContain('Gönderim anındaki izin')
    expect(t).toContain('Verildi.')
    expect(t).toContain('Bekleme ve jitter')
    expect(t).toContain('Teslim raporu')
    expect(t).toContain('Zaman çizelgesi')
    expect(t).toContain('Mesaj #9b2e6c1d · SMS')
    expect(t).toContain('kampanya')
    expect(t).toContain('alıcı')
    expect(englishLeftovers(t, [...DATA, 'Idempotency-Key = mesaj kimliği = uuid5'])).toEqual([])
    expect(w.findAll('.dp-receipt__head,.dp-receipt__lab').every((e) => e.attributes('lang') === 'tr')).toBe(true)
  })

  it('words the timeline from the outcome and the code, the way English reads the server', async () => {
    const w = await open()
    expect(rows(w)).toEqual([
      'kuyruğa alındı',
      'gönderiliyor · deneme 1',
      'Servis kullanılamıyordu (HTTP 503)',
      'HTTP 503 · 86 ms',
      'sonraki deneme 800 ms sonra başladı',
      'gönderiliyor · deneme 2 · aynı Idempotency-Key',
      'Kabul edildi',
      'HTTP 202 · 84 ms',
      'kabul edildi · sağlayıcı kimliği sms_01JD7QK4X',
      'teslim edildi · olay evt_01JD7R2M',
      'imza doğrulandı · bir kez uygulandı',
    ])
    expect(w.findAll('[data-lv="receipt-total"]').map((r) => squash(r.text()))).toEqual(['sağlayıcı gönderimi 1', 'deneme 2', 'tekrar yanıt 0'])
  })

  it.each([
    [attempt(1, { outcome: 'rate_limited', http_status: 429, label: 'x' }), 'Hız sınırı (429): kanal duraklatıldı'],
    [attempt(1, { outcome: 'replayed', label: 'x' }), 'Tekrar yanıtlandı: servis bu anahtarı zaten kabul etmişti'],
    [attempt(1, { outcome: 'unavailable', http_status: 200, error_code: 'bad_response', label: 'x' }), 'Servisin yanıtı okunamadı (HTTP 200)'],
    [attempt(1, { outcome: 'timeout', http_status: null, label: 'x' }), 'Zaman aşımı: zamanında yanıt gelmedi'],
    [attempt(1, { outcome: 'network', http_status: null, error_code: 'not_sent', label: 'x' }), 'Gönderilmedi: servise ulaşılamadı'],
    [attempt(1, { outcome: 'network', http_status: null, error_code: 'canceled', label: 'x' }), 'Yarıda kesildi: gönderici duruyordu'],
    [attempt(1, { outcome: 'network', http_status: null, error_code: 'unexpected', label: 'x' }), 'Yanıttan önce başarısız oldu (beklenmeyen hata)'],
    [attempt(1, { outcome: 'network', http_status: null, error_code: null, label: 'x' }), 'Servise bağlantı yok'],
    [attempt(1, { outcome: 'rejected', http_status: 422, error_code: 'invalid_recipient', label: 'x' }), 'Reddedildi: Geçersiz telefon numarası veya e-posta adresi'],
    [attempt(1, { outcome: 'rejected', http_status: 422, error_code: 'brand_new', label: 'x' }), 'Reddedildi: brand_new'],
    [attempt(1, { outcome: 'rejected', http_status: 400, error_code: null, label: 'x' }), 'Servis tarafından reddedildi (HTTP 400)'],
  ])('words an attempt that ended %#', async (a, want) => {
    const w = await open(messageDetail({ attempts: 1, attempt_log: [a] }))
    expect(rows(w)).toContain(want)
  })

  it('says consent in Turkish for a withdrawal, a check that failed and a message not reached yet', async () => {
    const skipped = await open(messageDetail({ state: 'skipped', error_code: 'consent_revoked', attempts: 0, attempt_log: [], accepted_at: null, events: [] }))
    expect(squash(skipped.get('[data-lv="consent"]').text())).toContain('Geri çekildi. CRM, bu kişinin artık SMS için izin vermediğini bildirdi')
    expect(rows(skipped)).toContain('hiç gönderilmeden atlandı: izin geri çekildi')
    skipped.unmount()
    const unavailable = await open(messageDetail({ state: 'failed', error_code: 'consent_unavailable', attempts: 0, attempt_log: [], accepted_at: null, events: [] }))
    expect(squash(unavailable.get('[data-lv="consent"]').text())).toContain('Kontrol edilemedi.')
    unavailable.unmount()
    const queued = await open(messageDetail({ state: 'queued', error_code: null, attempts: 0, attempt_log: [], accepted_at: null, finished_at: null, events: [] }))
    expect(squash(queued.get('[data-lv="consent"]').text())).toContain('Henüz sorulmadı.')
    expect(squash(queued.text())).toContain('Henüz teslim raporu gelmedi.')
  })

  it('shows an email message in Turkish and a message with no attempt record', async () => {
    const w = await open(messageDetail({ channel: 'email', rendered: { email_subject: 'Merhaba Elif', email_body: 'Sepetin seni bekliyor.' }, attempts: 3, attempt_log: [] }))
    const t = squash(w.text())
    expect(t).toContain('konu 12 / 80 · alıcı +90555*****67')
    expect(t).toContain('Bu mesaj için deneme kaydı tutulmadı')
    expect(t).toContain('3 deneme yapıldığını söylüyor')
    expect(squash(w.get('[data-lv="who"]').text())).toContain('E-posta · Elif')
  })

  it('has its error states in Turkish', async () => {
    const missing = await open(problemResponse(404, { code: 'not_found', detail: 'no such message' }))
    expect(squash(missing.text())).toContain('Bu mesaj bu kampanyada yok')
    expect(squash(missing.text())).toContain('Canlı gönderime dön')
    missing.unmount()
    const broken = await open(problemResponse(503, { code: 'unavailable', detail: 'down' }))
    expect(squash(broken.text())).toContain('Bu makbuz açılamadı')
    expect(squash(broken.text())).toContain('Tekrar dene')
  })

  it('switches to English without a remount', async () => {
    const w = await open()
    setLocale('en')
    await flushPromises()
    expect(squash(w.get('[data-lv="title"]').text())).toBe('Message #9b2e6c1d')
    expect(rows(w)[1]).toBe('sending · attempt 1')
    expect(squash(w.text())).toContain('Consent at send time')
  })
})
