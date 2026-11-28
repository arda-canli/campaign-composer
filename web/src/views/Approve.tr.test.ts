import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { AppInfo, Campaign, Snapshot } from '@/api'
import { setLocale } from '@/i18n'
import { useApprovalStore } from '@/stores/approval'
import { useSessionStore } from '@/stores/session'
import { checkOf, savedCampaign } from '@/test/composeFixtures'
import { APPROVE, approveBackend, CID, issue, notApprovable, PATH, scheduledCampaign, TOO_LONG_SMS, UNSCHEDULE, type DraftBackend } from '@/test/draftFixtures'
import { appInfo, channelCounts, snapshot } from '@/test/fixtures'
import { FakeEventSource, installFakeEventSource, jsonResponse, problemResponse } from '@/test/helpers'
import { englishLeftovers } from '@/test/i18n'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { inputValue } from '@/utils/schedule'
import Approve from './Approve.vue'

// The sign-off screen in Turkish, in each of its main states, and back to English on a switch.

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
  setLocale('tr')
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.restoreAllMocks()
})

async function open(o: { backend?: Parameters<typeof approveBackend>[0]; campaign?: Campaign; app?: AppInfo } = {}): Promise<{ w: VueWrapper; store: ReturnType<typeof useApprovalStore> } & DraftBackend> {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSessionStore(pinia).user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }
  const be = approveBackend(o.backend, o.campaign, o.app ?? appInfo({ llm: { mode: 'anthropic', model: 'claude-opus-5-5' } }))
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
  void router.push(`/app/c/${CID}/approve`)
  await router.isReady()
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { ...be, w: mounted, store: useApprovalStore(pinia) }
}
async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}
const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const text = (w: VueWrapper) => squash(w.text())
const hook = (w: VueWrapper, name: string) => {
  const found = w.find(`[data-ap="${name}"]`)
  expect(found.exists(), `a [data-ap=${name}] on the screen`).toBe(true)
  return found
}
const sign = async (w: VueWrapper) => {
  await hook(w, 'sign').trigger('click')
  await settle()
}
// Copy shown on the sheet that is data (the campaign's name) or a technical token is allowed by name.
const noEnglish = (w: VueWrapper, allow: string[] = []) => expect(englishLeftovers(text(w), allow)).toEqual([])

describe('Approve in Turkish', () => {
  it('is Turkish before the signature: the head, the sheet, the when-choice, the press', async () => {
    const { w } = await open()
    expect(w.get('h1').text()).toContain('Onay')
    expect(text(w)).toContain('İmzalayana kadar hiçbir şey kuyruğa alınmaz')
    expect(w.findAll('ol.ap-steps li').map((li) => li.text())).toEqual(['1 Oluştur ✓', '2 İncele ✓', '3 Onayla', '4 Gönder'])
    expect(w.get('ol.ap-steps').attributes('aria-label')).toBe('Kampanya adımları')
    expect(hook(w, 'sheet-state').text()).toBe('imza bekleniyor')
    expect(hook(w, 'row-audience').text()).toContain('1.284 kişi (toplam 5.000 müşteri)')
    expect(hook(w, 'row-pacing').text()).toContain('SMS 1.102 · 90/s ≈ 13 sn')
    expect(hook(w, 'row-variables').text()).toContain('Yalnızca')
    expect(hook(w, 'sign').text()).toBe('İmzala ve onayla')
    // The stamp slot's caption is drawn by CSS from data-label, so the text checks cannot see it.
    expect(w.get('.dp-signoff__slot').attributes('data-label')).toBe('mühür')
    expect(hook(w, 'sign-help').text()).toBe('Çizgiye çizin ya da Elif K. olarak imzalamak için İmzala ve onayla düğmesine basın')
    expect(hook(w, 'when').text()).toContain('Şimdi gönder')
    expect(hook(w, 'when').text()).toContain('Sonrası için zamanla')
    expect(hook(w, 'pad').attributes('aria-label')).toContain('İmza çizgisi.')
    expect(hook(w, 'pad').text()).toContain('Burada imzalayın')
    expect(hook(w, 'mode-banner').text()).toContain('Demo modu')
    expect(hook(w, 'press-state').text()).toBe('imzanız bekleniyor')
    expect(hook(w, 'press-lede').text()).toBe('İmzanız en fazla 2.070 mesajı kuyruğa alır; her mesajın kendi idempotency anahtarı var. Her kanal bir kapıdan geçer: 100/s.')
    expect(hook(w, 'rate-sms').text()).toBe('bekliyor')
    expect(w.find('[data-ap="row-audience"] [role="img"]').attributes('aria-label')).toBe('denetlendi')
    noEnglish(w, ['sms-service', 'email-service', 'SQL'])
  })

  it('says the schedule choice, its preview and its refusal in Turkish', async () => {
    const { w } = await open()
    await hook(w, 'when-later').setValue(true)
    await settle()
    expect(hook(w, 'sign').text()).toBe('İmzala ve zamanla')
    expect(hook(w, 'when-pick').text()).toContain('Tarih ve saat')
    expect(hook(w, 'when-pick').text()).toContain('Saatler tarayıcınızın saat dilimindedir')
    expect(hook(w, 'send-at-preview').text()).toMatch(/^Başlangıç: .+\(.+\)$/)
    expect(hook(w, 'row-when').text()).toContain('Zamanlandı: ')
    await hook(w, 'send-at').setValue('')
    await settle()
    expect(hook(w, 'sign-help').text()).toBe('Sunucunun kabul edeceği bir zaman seçilene kadar imza kilitli.')
    noEnglish(w, ['sms-service', 'email-service', 'SQL'])
  })

  it('says the signature, the stamp and the press once signed', async () => {
    const { w } = await open()
    await sign(w)
    expect(hook(w, 'sign').text()).toBe('Onaylandı')
    expect(hook(w, 'sheet-state').text()).toMatch(/^onaylandı /)
    expect(hook(w, 'sign-help').text()).toBe('Onaylandı. Gönderim sürüyor.')
    expect(hook(w, 'press-state').text()).toBe('çalışıyor · kanal başına 90/s')
    expect(hook(w, 'log').text()).toContain('kampanya onaylandı, onaylayan: Elif K.')
    expect(hook(w, 'stamp').attributes('aria-label')).toMatch(/^Onaylayan: Elif K\., /)
    expect(hook(w, 'go-text').text()).toBe('Gönderim başladı. Hazır olduğunuzda canlı gönderimi açın.')
    expect(hook(w, 'to-live').text()).toBe('Canlı gönderime git')

    const source = sources.instances.find((s) => s.url === `/v1/campaigns/${CID}/live`)!
    const push = async (s: Snapshot) => {
      source.emit('status', JSON.stringify(s))
      await settle()
    }
    await push(snapshot(CID, { counts: channelCounts({ queued: 1102 }, { queued: 968 }), materialized_at: '2026-11-27T12:00:06Z' }))
    expect(hook(w, 'log').text()).toContain('2.070 mesaj kuyruğa alındı')
    await push(snapshot(CID, { counts: channelCounts({ queued: 1000, accepted: 102 }, { queued: 968 }), pacing: { sms: { paused: true, paused_until: '2026-11-27T12:00:09Z' }, email: { paused: false, paused_until: null } } }))
    expect(hook(w, 'log').text()).toContain('SMS duraklatıldı: sağlayıcı yavaşlamamızı istedi (429)')
    expect(hook(w, 'rate-sms').text()).toBe('duraklatıldı')
    expect(w.text()).toContain('DURAKLATILDI · 429')
    await push(snapshot(CID, { status: 'completed', counts: channelCounts({ delivered: 1100, failed: 2 }, { delivered: 968 }) }))
    expect(hook(w, 'log').text()).toContain('2.070 mesajın hepsi işlendi')
    expect(hook(w, 'rate-sms').text()).toBe('bitti')
    noEnglish(w, ['sms-service', 'email-service', 'SQL'])
  })

  it('says the log in English again after a switch, lines already written included', async () => {
    const { w } = await open()
    await sign(w)
    expect(hook(w, 'log').text()).toContain('kampanya onaylandı')
    setLocale('en')
    await settle()
    expect(hook(w, 'log').text()).toContain('campaign approved by Elif K.')
  })

  it('says a refusal in Turkish: the copy has a problem, by the server\'s codes', async () => {
    const { w } = await open({ backend: { [CHECK]: () => checkOf({ ok: false, issues: [TOO_LONG_SMS, issue('rule.x', 'unknown_field', 'unknown field "zip"')] }) } })
    expect(hook(w, 'blocked').text()).toContain('Metinde bir sorun var')
    expect(hook(w, 'blocked').text()).toContain('İmzalamadan önce İncele adımında düzeltin.')
    expect(hook(w, 'blocked-list').text()).toContain('SMS metni, en uzun değerlere sahip alıcılar için 163 karaktere ulaşabilir; sınır 160.')
    expect(hook(w, 'blocked-list').text()).toContain('unknown field "zip"')
    expect(hook(w, 'sign-help').text()).toBe('İncele adımındaki tüm denetimler geçene kadar imza kilitli.')
    expect(w.text()).toContain('İncelemeye dön')
    noEnglish(w, ['unknown field "zip"', 'sms-service', 'email-service', 'SQL'])
  })

  it('says a refused signature (422), an unreachable server and an unreadable sheet', async () => {
    const refused = await open({ backend: { [APPROVE]: () => notApprovable([TOO_LONG_SMS]) } })
    await sign(refused.w)
    expect(hook(refused.w, 'blocked-list').text()).toContain('SMS metni, en uzun değerlere sahip')
    mounted?.unmount()

    const down = await open({ backend: { [APPROVE]: () => problemResponse(503, { code: 'unavailable', detail: 'x' }) } })
    await sign(down.w)
    expect(hook(down.w, 'problem').text()).toContain('Hiçbir şey onaylanmadı')
    expect(hook(down.w, 'problem').text()).toContain('Hizmet şimdilik yanıt vermiyor.')
    expect(hook(down.w, 'problem').text()).toContain('Hiçbir şey kuyruğa alınmadı, bu yüzden yeniden imzalayabilirsiniz.')
    noEnglish(down.w, ['sms-service', 'email-service', 'SQL'])
    mounted?.unmount()

    const broken = await open({ backend: { [CHECK]: () => problemResponse(503, { code: 'unavailable', detail: 'x' }) } })
    expect(hook(broken.w, 'check-error').text()).toContain('Onay formu doldurulamadı')
    expect(hook(broken.w, 'check-error').text()).toContain('Bu çözülene kadar hiçbir şey imzalanamaz.')
    expect(hook(broken.w, 'check-retry').text()).toBe('Tekrar dene')
    expect(hook(broken.w, 'sign-help').text()).toContain('Onay formu doldurulana kadar imza kilitli.')
  })

  it('says Claude drafting, a missing campaign and a load failure', async () => {
    const drafting = await open({ campaign: savedCampaign({ composing: true }) })
    expect(hook(drafting.w, 'problem').text()).toContain('Claude bu kampanyanın taslağını şimdi hazırlıyor')
    expect(hook(drafting.w, 'sign-help').text()).toBe('Claude bu kampanyayı hazırlarken imza kilitli.')
    mounted?.unmount()

    const gone = await open({ backend: { [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'x' }) } })
    expect(hook(gone.w, 'load-error').text()).toContain('Bu kampanya açılamadı')
    expect(hook(gone.w, 'load-retry').text()).toBe('Tekrar dene')
    noEnglish(gone.w)
  })

  it('says a scheduled campaign and its card', async () => {
    const { w } = await open({ campaign: scheduledCampaign({ send_at: new Date(NOW.getTime() + 2 * 3_600_000).toISOString() }), backend: { [UNSCHEDULE]: () => savedCampaign() } })
    expect(w.text()).toContain('için zamanlandı')
    expect(hook(w, 'sign-help').text()).toBe('Yeniden imzalamak için zamanlamayı iptal edin.')
    noEnglish(w, ['sms-service', 'email-service', 'SQL'])
  })

  it('says the card of a schedule signed here', async () => {
    const when = new Date(NOW.getTime() + 2 * 3_600_000)
    const { w } = await open({ backend: { [APPROVE]: () => jsonResponse(scheduledCampaign({ send_at: when.toISOString() }), 202) } })
    await hook(w, 'when-later').setValue(true)
    await settle()
    await hook(w, 'send-at').setValue(inputValue(when))
    await settle()
    await sign(w)
    const card = hook(w, 'scheduled-card').text()
    expect(card).toContain('Zamanlandı: ')
    expect(card).toContain('Hiçbir şey kuyruğa alınmadı.')
    expect(hook(w, 'to-campaigns').text()).toBe('Kampanyalar')
    expect(hook(w, 'to-campaign').text()).toBe('Kampanyayı aç')
    expect(hook(w, 'cancel-schedule').text()).toBe('Zamanlamayı iptal et')
    expect(hook(w, 'sheet-state').text()).toMatch(/^onaylandı .* · zamanlandı: /)
    expect(hook(w, 'sign').text()).toBe('Zamanlandı')
    expect(hook(w, 'sign-help').text()).toBe('Zamanlandı. Zamanı gelene kadar hiçbir şey kuyruğa alınmaz.')
  })

  it('shows the UAT banner in Turkish', async () => {
    const { w } = await open({ app: appInfo({ environment: 'uat', llm: { mode: 'anthropic', model: 'x' } }) })
    expect(hook(w, 'mode-banner').text()).toContain('UAT modu')
    expect(hook(w, 'row-mode').text()).toContain('UAT · izin listesindeki gelen kutusuna gerçek e-posta')
  })

  it('follows a switch of language without a remount', async () => {
    const { w } = await open()
    expect(hook(w, 'sign').text()).toBe('İmzala ve onayla')
    setLocale('en')
    await settle()
    expect(hook(w, 'sign').text()).toBe('Sign and approve')
    expect(w.get('h1').text()).toContain('Sign off')
    expect(hook(w, 'press-state').text()).toBe('waiting for your signature')
    expect(hook(w, 'row-when').text()).toContain('Right after you sign')
    expect(hook(w, 'row-audience').text()).toContain('1,284 people of 5,000')
    expect(w.findAll('ol.ap-steps li').map((li) => li.text())).toEqual(['1 Draft ✓', '2 Review ✓', '3 Approve', '4 Send'])
  })
})
