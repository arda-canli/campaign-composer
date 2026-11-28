import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { Snapshot } from '@/api'
import { setLocale } from '@/i18n'
import { campaignOf } from '@/test/composeFixtures'
import { scheduledCampaign } from '@/test/draftFixtures'
import { useDialogStub } from '@/test/dialog'
import { channelCounts } from '@/test/fixtures'
import { FakeEventSource, installFakeEventSource, problemResponse } from '@/test/helpers'
import { englishLeftovers } from '@/test/i18n'
import { channelRun, channelStats, CID, completedCampaign, failedCampaign, LIVE, liveBackend, liveSnapshot, MESSAGES, messageRow, paused, PATH, provider, reasonOf, running, runStats, sendingCampaign, type LiveBackend } from '@/test/liveFixtures'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useVisibility } from '@/test/visibility'
import Live from './Live.vue'

// The live screen in Turkish (I18N-5): every state the English tests cover, with no English left over.
const env = useFrameClock()
useDialogStub()
useVisibility()
const NOW = new Date('2026-11-27T14:02:20Z')
let mounted: VueWrapper | undefined
const Root = defineComponent({ render: () => h(RouterView) })
let sources: typeof FakeEventSource
// Data that is not chrome: the campaign's name, a person's name and a phone number.
const DATA = ['Sepet hatırlatma · %30', 'Health and metrics'] // the second is the services strip's link, which the campaigns task translates

beforeEach(() => {
  setActivePinia(createPinia())
  sources = installFakeEventSource()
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

function makeRouter(initial: string) {
  const Stub = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Stub },
      { path: '/app/new', name: 'new', component: Stub },
      { path: '/app/system', name: 'system', component: Stub },
      { path: '/app/c/:id/review', name: 'review', component: Stub },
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
async function open(over: Partial<LiveBackend['server']> = {}, extra: Parameters<typeof liveBackend>[1] = {}) {
  const be = liveBackend(over, extra)
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = makeRouter(`/app/c/${CID}/live`)
  await router.isReady()
  mounted = mount(Root, { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { ...be, w: mounted }
}
const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const push = async (s: Snapshot) => {
  sources.instances.find((i) => i.url === LIVE)!.emit('status', JSON.stringify(s))
  await settle()
}
const SMS = { queued: 600, sending: 2, accepted: 10, delivered: 480, undelivered: 4, failed: 3, skipped: 3 }
const text = (w: VueWrapper) => squash(w.text())

describe('Live in Turkish: the running press', () => {
  it('writes the header, the signal, the tallies, the press and the state cards in Turkish', async () => {
    const be = await open()
    const t = text(be.w)
    expect(t).toContain('Canlı gönderim')
    expect(t).toContain('Onaylayan: Elif K.')
    expect(t).toContain('2.062 mesaj kuyruğa alındı')
    expect(t).toContain('Gönderiliyor.')
    expect(t).toContain('SMS en fazla 100/s')
    expect(t).toContain('İzin, her gönderimden hemen önce yeniden kontrol edilir.')
    expect(t).toContain('Sağlayıcılara gönderilen')
    expect(t).toContain('Teslim edilen')
    expect(t).toContain('Yeniden deneme')
    expect(t).toContain('Mükerrer')
    expect(t).toContain('Baskı makinesi')
    expect(t).toContain('480 teslim edildi')
    expect(t).toContain('Mesajlar, duruma göre')
    expect(t).toContain('kuyrukta → gönderiliyor → kabul edildi → tek bir son durum')
    expect(t).toContain('Olay günlüğü')
    expect(t).toContain('Gönderim hızı · saniyede mesaj')
    expect(be.w.get('[data-lv="log"]').attributes('aria-label')).toBe('Olay günlüğü, en yeni önce')
    expect(be.w.get('[data-lv="log-filter"]').attributes('aria-label')).toBe('Olayları süz')
    expect(be.w.get('[data-lv="cell-sms-queued"]').attributes('aria-label')).toBe('Durumu kuyrukta olan SMS mesajlarını göster')
    expect(be.w.get('[data-lv="bar-sms"]').attributes('aria-label')).toContain('480 teslim edildi, 12 yolda')
    expect(be.w.get('[data-lv="log-filter"]').text()).toBe('TümüSMSE-postaSorunlar')
  })

  it('leaves no English word on the page', async () => {
    const be = await open()
    expect(englishLeftovers(text(be.w), DATA)).toEqual([])
  })

  it('words a pause, the log and the signal from the throttle', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS, queued: 500, delivered: 580 }, { queued: 500, accepted: 20, delivered: 440 }), { pacing: { sms: paused('2026-11-27T14:02:21.120Z'), email: running } }))
    const signal = squash(be.w.get('[data-lv="signal-text"]').text())
    expect(signal).toContain('SMS duraklatıldı · sağlayıcı yavaşlamamızı istedi (429).')
    expect(signal).toContain('SMS kanalının tamamı bekliyor')
    expect(signal).toContain('E-posta devam ediyor.')
    expect(be.w.get('[data-lv="rate-sms"]').text()).toBe('duraklatıldı')
    expect(squash(be.w.get('.dp-conveyor[data-channel="sms"] .dp-conveyor__jam').text())).toContain('DURAKLATILDI · bitiş')
    expect(text(be.w)).toContain('SMS · duraklatıldı · sağlayıcı yavaşlamamızı istedi (429)')
    await push(liveSnapshot(channelCounts({ ...SMS, queued: 400, delivered: 680 }, { queued: 500, accepted: 20, delivered: 440 })))
    expect(text(be.w)).toContain('SMS · devam etti')
    expect(englishLeftovers(text(be.w), DATA)).toEqual([])
  })

  it('words a skip and the retries it saw, with the causes', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ ...SMS, skipped: 5 }, { queued: 500, accepted: 20, delivered: 440 })))
    expect(text(be.w)).toContain('SMS · +2 atlandı · onaydan sonra izin geri çekildi')
  })

  it('words the tallies with no stats read yet and with an unreported provider', async () => {
    const be = await open({ campaign: completedCampaign(), provider: provider({ sms: null, email: channelStats() }) })
    expect(text(be.w)).toContain('SMS: bildirilmedi')
  })

  it('switches to English without a remount', async () => {
    const be = await open()
    expect(text(be.w)).toContain('Canlı gönderim')
    setLocale('en')
    await settle()
    expect(text(be.w)).toContain('Live send')
    expect(text(be.w)).toContain('Approved by Elif K.')
    expect(text(be.w)).not.toContain('Canlı gönderim')
  })
})

describe('Live in Turkish: the other states', () => {
  it('a completed campaign: the report link, the finish line and the log entry', async () => {
    const be = await open()
    await push(liveSnapshot(channelCounts({ delivered: 10 }, { delivered: 5 }), { status: 'completed', completed_at: '2026-11-27T14:02:20Z' }))
    expect(text(be.w)).toContain('Raporu aç')
    expect(text(be.w)).toContain('Her mesajın tek bir son durumu var.')
    expect(text(be.w)).toContain('kampanya tamamlandı · 15 mesaj gönderildi, 15 teslim edildi')
    expect(englishLeftovers(text(be.w), DATA)).toEqual([])
  })

  it('a failed campaign says why in the server\'s words and the rest in Turkish', async () => {
    const be = await open({ campaign: failedCampaign('boom') })
    const t = text(be.w)
    expect(t).toContain('Baskı makinesi durdu')
    expect(t).toContain('Neden: boom.')
    expect(t).toContain('Kuyrukta kalan mesajlar başarısız sayıldı')
    expect(t).toContain('Yeni kampanya')
    expect(englishLeftovers(t, [...DATA, 'boom'])).toEqual([])
    const none = await open({ campaign: failedCampaign('') })
    expect(text(none.w)).toContain('Sunucu nedenini belirtmedi.')
  })

  it('a draft, a scheduled campaign and a campaign being queued', async () => {
    const draft = await open({ campaign: campaignOf({ status: 'draft', name: 'Taslak' }) })
    expect(text(draft.w)).toContain('Bu kampanya gönderilmedi')
    expect(text(draft.w)).toContain('Taslağa dön')
    expect(englishLeftovers(text(draft.w), ['Taslak'])).toEqual([])
    draft.w.unmount()
    const waiting = await open({ campaign: scheduledCampaign({ send_at: '2026-11-28T09:05:00Z', counts: channelCounts() }) })
    const t = text(waiting.w)
    expect(t).toContain('Başlangıç:')
    expect(t).toContain('Zamanlamayı iptal et')
    expect(t).toContain('Henüz hiçbir şey kuyruğa alınmadı.')
    expect(englishLeftovers(t, DATA)).toEqual([])
    waiting.w.unmount()
    const queueing = await open({ campaign: sendingCampaign({ status: 'approving', materialized_at: null, counts: channelCounts() }) })
    expect(text(queueing.w)).toContain('mesajlar kuyruğa alınıyor')
    expect(text(queueing.w)).toContain('Onaylandı.')
  })

  it('opens with a loading line and a load error in Turkish', async () => {
    const be = await open({}, { [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'campaign not found' }) })
    const t = text(be.w)
    expect(t).toContain('Bu kampanya açılamadı')
    expect(t).toContain('Aradığınız kayıt bulunamadı.')
    expect(t).toContain('Kampanyalar')
    expect(t).toContain('Tekrar dene')
  })

  it('shows the loading line before the campaign is read', async () => {
    liveBackend({}, { [PATH]: () => new Promise<Response>(() => {}) })
    const pinia = createPinia()
    setActivePinia(pinia)
    const router = makeRouter(`/app/c/${CID}/live`)
    await router.isReady()
    mounted = mount(Root, { global: { plugins: [pinia, router] }, attachTo: document.body })
    await flushPromises()
    expect(text(mounted)).toBe('Baskı makinesi açılıyor…')
  })
})

describe('Live in Turkish: the drawer', () => {
  const list = (rows: ReturnType<typeof messageRow>[]) => ({ messages: rows, next: null })
  const stats = () => runStats(channelRun({ reasons: [reasonOf('failed', 'invalid_recipient', 'Invalid phone number or email address', 2), reasonOf('failed', 'something_new', 'Something only the server knows', 1)] }), channelRun({ total: 968 }))

  it('lists messages with Turkish headings, states and reasons; an unknown code keeps the server\'s sentence', async () => {
    const rows = [messageRow({ state: 'failed', error_code: 'invalid_recipient', first_name: 'Can' }), messageRow({ id: '2', state: 'failed', error_code: 'something_new', first_name: 'Ece' }), messageRow({ id: '3', state: 'failed', error_code: 'http_503', first_name: 'Ali' })]
    const be = await open({ stats: stats() }, { [MESSAGES]: () => list(rows) })
    await be.w.get('[data-lv="cell-sms-failed"]').trigger('click')
    await settle()
    const drawer = squash(be.w.get('dialog').text())
    expect(drawer).toContain('SMS · başarısız')
    expect(drawer).toContain('Alıcı')
    expect(drawer).toContain('Deneme')
    expect(drawer).toContain('Neden')
    expect(drawer).toContain('Geçersiz telefon numarası veya e-posta adresi')
    expect(drawer).toContain('Something only the server knows')
    expect(drawer).toContain('Mesajlaşma servisi isteği reddetti (HTTP 503)')
    expect(be.w.get('[data-lv="msg-row"] button').attributes('aria-label')).toBe('Can için makbuzu aç, +90555*****67')
    expect(englishLeftovers(drawer, ['Something only the server knows', 'Can', 'Ece', 'Ali'])).toEqual([])
  })

  it('says so for an empty state', async () => {
    const be = await open({}, { [MESSAGES]: () => list([]) })
    await be.w.get('[data-lv="cell-email-skipped"]').trigger('click')
    await settle()
    expect(squash(be.w.get('[data-lv="none"]').text())).toBe('Şu anda durumu atlandı olan E-posta mesajı yok.')
  })
})
