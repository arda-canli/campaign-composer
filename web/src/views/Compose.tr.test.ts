import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { AppInfo, ComposeEvent } from '@/api'
import { setLocale } from '@/i18n'
import { useSessionStore } from '@/stores/session'
import { BRIEF, campaignOf, CART_DESCRIPTION, checkOf, CID, ev, funnelOf, happyRun, sampleOf, savedCampaign } from '@/test/composeFixtures'
import { composeResponse, liveCompose } from '@/test/composeStream'
import { appInfo, service, system } from '@/test/fixtures'
import { englishLeftovers } from '@/test/i18n'
import { CanvasRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { serve, type Handler } from '@/test/serve'
import { useVisibility } from '@/test/visibility'
import Compose from './Compose.vue'

const env = useFrameClock()
useVisibility()

const COMPOSE = `POST /v1/campaigns/${CID}/compose`
let mounted: VueWrapper | undefined

beforeEach(() => {
  CanvasRecorder.install()
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-27T12:00:00Z'))
  setReduced(true)
  setLocale('tr')
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.restoreAllMocks()
})

async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}

async function open(path: string, backend: Record<string, Handler> = {}, app: Partial<AppInfo> = {}) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSessionStore(pinia).user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }
  serve({
    '/v1/app': () => appInfo({ llm: { mode: 'anthropic', model: 'claude-opus-5-5' }, ...app }),
    '/v1/system': () => system(),
    'POST /v1/campaigns': () => campaignOf(),
    [`/v1/campaigns/${CID}`]: () => campaignOf(),
    [`/v1/campaigns/${CID}/funnel`]: () => funnelOf(),
    [`/v1/campaigns/${CID}/sample`]: () => sampleOf(),
    [`POST /v1/campaigns/${CID}/check`]: () => checkOf(),
    ...backend,
  })
  const Page = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Page },
      { path: '/app/new', name: 'new', component: Compose },
      { path: '/app/c/:id/compose', name: 'compose', component: Compose },
      { path: '/app/c/:id/review', name: 'review', component: Page },
      { path: '/app/system', name: 'system', component: Page },
    ],
  })
  void router.push(path)
  await router.isReady()
  const w = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  mounted = w
  await settle()
  return w
}

const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const press = async (w: VueWrapper, label: string) => {
  const b = w.findAll('button, a.dp-btn').find((x) => squash(x.text()) === label)
  if (!b) throw new Error(`no button "${label}"`)
  await b.trigger('click')
  await settle()
}
const hook = (w: VueWrapper, name: string) => w.find(`[data-cp="${name}"]`)
// The fixture's rule data stays as it is: the brief the marketer wrote and the Turkish copy are data.
const clean = (w: VueWrapper, allow: string[] = []) => expect(englishLeftovers(w.text(), allow)).toEqual([])

describe('Compose in Turkish: the empty brief', () => {
  it('writes every word of the brief screen in Turkish', async () => {
    const w = await open('/app/new')
    expect(w.get('h1').text()).toBe('Ne göndermek istiyorsunuz?')
    expect(w.get('.dp-eyebrow').text()).toBe('Yeni kampanya · taslak')
    expect(w.get('.cp-steps').attributes('aria-label')).toBe('Kampanya adımları')
    expect(w.findAll('.cp-steps li').map((l) => l.text())).toEqual(['1 Oluştur', '2 İncele', '3 Onayla', '4 Gönder'])
    expect(w.get('section.cp-brief').attributes('aria-label')).toBe('Brief\'iniz')
    expect(w.text()).toContain('Taslağı hazırla')
    expect(w.text()).toContain('Örnekle başlayın')
    expect(w.findAll('.cp-starter__k').map((k) => k.text())).toEqual(['Sepet hatırlatma · vaka brief\'i', 'Sadık müşterilere teşekkür', 'Doğum günü hediye çeki'])
    expect(squash(hook(w, 'brief-count').text())).toBe('0 / 1.000')
    clean(w, ["Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."])
  })

  it('says what is wrong with the brief, in Turkish', async () => {
    const w = await open('/app/new')
    await press(w, 'Taslağı hazırla')
    expect(w.get('#brief-err').text()).toBe('Kime ve neden ulaşmak istediğinizi tek cümleyle yazın.')
    await w.get('#brief').setValue('a'.repeat(1001))
    await press(w, 'Taslağı hazırla')
    expect(w.get('#brief-err').text()).toBe('Brief 1.001 karakter; sınır 1.000.')
  })

  it('switches to English without a remount', async () => {
    const w = await open('/app/new')
    setLocale('en')
    await settle()
    expect(w.get('h1').text()).toBe('What do you want to send?')
    expect(w.text()).toContain('Draft it')
    expect(w.findAll('.cp-starter__k')[0]!.text()).toBe('Cart reminder · the example brief')
  })
})

describe('Compose in Turkish: a finished proposal', () => {
  const saved = () => ({ [`/v1/campaigns/${CID}`]: () => savedCampaign() })

  it('shows the conversation, the audience, the messages and the checks in Turkish', async () => {
    const w = await open('/app/new', { [COMPOSE]: () => composeResponse(happyRun()) })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Taslağı hazırla')
    const t = w.text()
    for (const s of ['Konuşma', 'araç döngüsü', 'Hedef kitle', 'Mesajlar', 'Kitleyi say · 1.284 kişi', 'Kitle nerede daralıyor', 'En dar adım:', 'Kanala göre ulaşılabilir', 'Kural kontrol edildi', 'En kötü durum', 'Kodlama', 'Değişkenler', 'Öneriyi incele', 'Şema geçerli']) {
      expect(t).toContain(s)
    }
    expect(hook(w, 'rule-words').text()).toContain('şehir: İstanbul')
    expect(hook(w, 'funnel').findAll('li span:first-child').map((s) => s.text())).toEqual(['Tüm müşteriler', 'Şehir: İstanbul', 'Son 30 günde sepete ekledi', 'Son 30 günde satın alma yok'])
    expect(hook(w, 'funnel-consent').text()).toBe('İzinle erişim yeniden daralır: SMS 1.102 · E-posta 968 · eşleşen 1.284 kişi içinde.')
    expect(hook(w, 'sms-meta').text()).toContain('121 / 160 · en uzun ilk ad (9 harf)')
    expect(hook(w, 'sms-meta').text()).toContain('UCS-2 (ü ı) · 2 SMS parçası')
    expect(hook(w, 'sample').text()).toContain('Örnek · 2 / 1.284 · maskeli')
    expect(w.get('.cp-actionbar').attributes('aria-label')).toBe('Öneri kontrolleri')
    expect(hook(w, 'queue-hint').text()).toBe('En fazla 2.070 mesaj')
    expect(w.get('.dp-sr[role="status"]').text()).toBe('Öneri hazır ve doğrulandı. 1.284 kişi eşleşiyor.')
    clean(w, ['sepete', 'Merhaba', 'Selam', 'sepetin'])
  })

  it('a populated screen follows the language switch without a remount', async () => {
    const w = await open('/app/new', { [COMPOSE]: () => composeResponse(happyRun()) })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Taslağı hazırla')
    expect(w.text()).toContain('Öneriyi incele')
    setLocale('en')
    await settle()
    expect(w.text()).toContain('Review proposal')
    expect(w.text()).toContain('Where the audience narrows')
    expect(hook(w, 'funnel').findAll('li span:first-child')[1]!.text()).toBe('City is İstanbul')
    expect(w.get('.dp-sr[role="status"]').text()).toBe('Proposal ready and validated. 1,284 people match.')
    expect(w.get('.cp-actionbar').attributes('aria-label')).toBe('Proposal checks')
  })

  it('a reload shows the saved draft in Turkish', async () => {
    const w = await open(`/app/c/${CID}/compose`, saved())
    expect(hook(w, 'messages-for').text()).toContain('kayıtlı taslak · Mert için'.slice(0, 14))
    expect(w.text()).toContain('kayıtlı v2')
    clean(w, ['Sepet hatırlatma', 'sepetine', 'Merhaba', 'Selam', 'sepetin', 'Mert'])
  })

  it('the refinement box is Turkish, and a warning is told by its code', async () => {
    const w = await open(`/app/c/${CID}/compose`, {
      ...saved(),
      [`POST /v1/campaigns/${CID}/check`]: () => checkOf({ warnings: [{ code: 'tiny_audience', message: 'Only 12 people can be reached on the selected channels.' }] }),
    })
    expect(hook(w, 'warning').text()).toContain('Çok küçük bir kitle')
    expect(hook(w, 'warning').text()).toContain('Seçili kanallarda ulaşılabilecek kişi sayısı yalnızca 12.')
    const box = w.get('[data-cp="refine"]')
    expect(box.text()).toContain('Değişiklik isteyin · Claude')
    expect(box.get('textarea').attributes('placeholder')).toBe('Örneğin: SMS\'i kısalt')
    expect(box.text()).toContain('Değişiklik istekleri ilk taslakla aynı araç döngüsü ve kontrollerden geçer.')
  })

  it('a question: the box and the lost-question help', async () => {
    const w = await open('/app/new', {
      [COMPOSE]: () => composeResponse([ev.run(), ev.step(1, 'ask_marketer', 'start'), ev.step(1, 'ask_marketer', 'done'), ev.question('Hangi şehir?'), ev.done('question')]),
    })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Taslağı hazırla')
    const q = hook(w, 'question')
    expect(q.text()).toContain('soruyor')
    expect(q.text()).toContain('Hangi şehir?')
    const form = hook(w, 'answer')
    expect(form.text()).toContain('Yanıtınız')
    expect(form.text()).toContain('Yanıtı gönder')
  })
})

describe('Compose in Turkish: a run in flight and the ways it ends', () => {
  it('names what it is doing, with Stop and the mock note', async () => {
    const live = liveCompose()
    const w = await open('/app/new', { [COMPOSE]: (_u, init) => live.bind(init?.signal) }, { llm: { mode: 'demo', model: '' } })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Taslağı hazırla')
    live.push([ev.run(), ev.step(1, 'count_audience', 'start')] as ComposeEvent[])
    await settle()
    expect(hook(w, 'status').text()).toBe('Kitle sayılıyor.')
    expect(w.text()).toContain('Durdur')
    expect(hook(w, 'mock-note').text()).toBe('Taslağı senaryolu bir yedek yazıyor; araçlar, kitle sayımı ve doğrulama gerçektir.')
    expect(w.text()).toContain('Mock LLM · yönlendirme fişi')
    expect(w.text()).toContain('her çağrı doğrulanır ve kaydedilir · araçları sunucu çalıştırır')
    expect(hook(w, 'audience-wait').exists() || w.text().includes('tek kelime')).toBe(true)
    clean(w, ['Mock LLM', BRIEF])
    live.push([ev.done('canceled')])
    live.close()
    await settle()
  })

  it('a refusal, with the notice in Turkish', async () => {
    const w = await open('/app/new', { [COMPOSE]: () => composeResponse([ev.run(), ev.error('declined', 'Claude declined this request.'), ev.done('failed')]) })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Taslağı hazırla')
    const n = hook(w, 'notice')
    expect(n.text()).toContain('Claude bu brief\'i reddetti')
    expect(n.text()).toContain('Claude bu isteği reddetti.')
    expect(n.text()).toContain('Brief\'i düzenle')
    clean(w, [BRIEF])
  })

  it('the repair ladder is Turkish', async () => {
    const issues = [{ field: 'sms_body', code: 'too_long_worst_case', message: 'sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160' }]
    const w = await open('/app/new', {
      [COMPOSE]: () => composeResponse([ev.run(), ev.audience(), ev.validation(false, 1, issues), ev.validation(false, 2, issues), ev.error('invalid_after_repairs', 'x'), ev.done('failed')]),
    })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Taslağı hazırla')
    expect(hook(w, 'ladder').text()).toContain('taslak 1')
    expect(hook(w, 'ladder').text()).toContain('sınır 160 · en kötü durum, en uzun ilk ad · en fazla 2 onarım yapılır')
    expect(w.text()).toContain('1. taslak geçmedi: SMS 171/160 (en uzun ilk ad: 9 harf). Claude onarıyor (1 / 2).')
    clean(w, [BRIEF, CART_DESCRIPTION])
  })

  it('crm down is watched, and every line of it is Turkish', async () => {
    const down = system({ services: [service('crm', { status: 'down' })] })
    const w = await open('/app/new', { [COMPOSE]: () => composeResponse([ev.run(), ev.error('crm_unavailable', 'x'), ev.done('failed')]), '/v1/system': () => down })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Taslağı hazırla')
    expect(hook(w, 'notice').text()).toContain('crm yanıt vermiyor')
    expect(hook(w, 'audience-wait').text()).toContain('şu anda sayılamıyor')
    clean(w, [BRIEF, 'crm'])
  })

  it('a refused compose before any stream', async () => {
    const w = await open('/app/new', { [COMPOSE]: () => new Response(JSON.stringify({ status: 503, code: 'busy', detail: 'x' }), { status: 503, headers: { 'content-type': 'application/problem+json', 'retry-after': '4' } }) })
    await w.get('#brief').setValue(BRIEF)
    await press(w, 'Taslağı hazırla')
    expect(hook(w, 'notice').text()).toContain('Sunucu başkaları için taslak hazırlamakla meşgul')
    expect(hook(w, 'notice').text()).toContain('4 sn sonra tekrar deneyin.')
  })

  it('the loading line, and a campaign that cannot be read', async () => {
    const w = await open(`/app/c/${CID}/compose`, { [`/v1/campaigns/${CID}`]: () => new Promise(() => {}) })
    expect(w.get('[role="status"].cp-quiet').text()).toBe('Kampanya yükleniyor…')
    w.unmount()
    mounted = undefined
    const gone = await open(`/app/c/${CID}/compose`, { [`/v1/campaigns/${CID}`]: () => new Response(JSON.stringify({ status: 404, code: 'not_found', detail: 'x' }), { status: 404, headers: { 'content-type': 'application/problem+json' } }) })
    expect(hook(gone, 'notice').text()).toContain('Bu kampanya artık yok')
    expect(hook(gone, 'notice').text()).toContain('Yeni kampanya')
  })
})
