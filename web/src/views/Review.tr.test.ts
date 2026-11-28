import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { Campaign } from '@/api'
import { setLocale } from '@/i18n'
import { useSessionStore } from '@/stores/session'
import { checkOf, customer, sampleOf, savedCampaign } from '@/test/composeFixtures'
import { CID, draftBackend, failingCheck, issue, NO_PROPOSAL, PATH, proposalAnswer, scheduledCampaign, warning, conflict, type DraftBackend } from '@/test/draftFixtures'
import { appInfo } from '@/test/fixtures'
import { problemResponse } from '@/test/helpers'
import { altOf, audienceOf, bilingual, bilingualProposal, EN, monolingual } from '@/test/languageFixtures'
import { englishLeftovers } from '@/test/i18n'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import Review from './Review.vue'

// The review screen in Turkish, in each of its main states, and back to English on a switch. The data
// on the screen (the campaign's name, Claude's copy, the customers) is Turkish already; the English
// "mock" strings of the fixtures are named where they are allowed.

const env = useFrameClock()
const CHECK = `POST ${PATH}/check`
const PATCH = `PATCH ${PATH}`
let mounted: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-28T12:00:00Z'))
  setReduced(true)
  setLocale('tr')
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.restoreAllMocks()
})

async function open(o: { campaign?: Campaign; backend?: Parameters<typeof draftBackend>[0]; mode?: 'anthropic' | 'demo' } = {}): Promise<{ w: VueWrapper } & DraftBackend> {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSessionStore(pinia).user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-29T09:00:00Z' }
  const be = draftBackend(
    {
      '/v1/app': () => appInfo({ llm: { mode: o.mode ?? 'anthropic', model: 'claude-opus-5-5' } }),
      [`${PATH}/proposal`]: () => proposalAnswer(),
      ...o.backend,
    },
    o.campaign,
  )
  const Page = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/app', name: 'campaigns', component: Page },
      { path: '/app/c/:id/compose', name: 'compose', component: Page },
      { path: '/app/c/:id/review', name: 'review', component: Review },
      { path: '/app/c/:id/approve', name: 'approve', component: Page },
      { path: '/app/c/:id/live', name: 'live', component: Page },
      { path: '/app/c/:id/report', name: 'report', component: Page },
    ],
  })
  void router.push(`/app/c/${CID}/review`)
  await router.isReady()
  mounted = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [pinia, router] }, attachTo: document.body })
  await settle()
  return { ...be, w: mounted }
}
async function settle() {
  await flushPromises()
  await env.clock.drain()
  await flushPromises()
}
const squash = (s: string) => s.replace(/\s+/g, ' ').trim()
const text = (w: VueWrapper) => squash(w.text())
const hook = (w: VueWrapper, name: string) => {
  const found = w.find(`[data-rv="${name}"]`)
  expect(found.exists(), `a [data-rv=${name}] on the screen`).toBe(true)
  return found
}
// The server's check carries English in the fixtures it is given: where a test says so, those sentences
// are the "unknown code" case and are allowed as data.
const noEnglish = (w: VueWrapper, allow: string[] = []) => expect(englishLeftovers(text(w), allow)).toEqual([])

describe('Review in Turkish', () => {
  it('is Turkish when everything is fine: the head, the steps, the cards, the checks', async () => {
    const { w } = await open()
    expect(w.get('h1').text()).toBe('İncele ve düzenle')
    expect(text(w)).toContain('Her kişinin alacağı mesaj, kendi adıyla gösterilir.')
    expect(text(w)).toContain('· taslak · 1.284 kişi')
    expect(w.get('ol.rv-steps').attributes('aria-label')).toBe('Kampanya adımları')
    expect(w.findAll('ol.rv-steps li').map((li) => li.text())).toEqual(['1 Oluştur ✓', '2 İncele', '3 Onayla', '4 Gönder'])
    expect(text(w)).toContain('Taslağa dön')
    expect(text(w)).toContain('Hedef kitle')
    expect(text(w)).toContain('Sözle: şehir: İstanbul ve son 30 günde sepete ekledi')
    expect(text(w)).toContain('izin: SMS / e-posta')
    expect(text(w)).toContain('1.102 alıcının SMS izni var')
    expect(text(w)).toContain('968 alıcının e-posta izni var')
    expect(text(w)).toContain('Önizlenen kişi')
    expect(text(w)).toContain('Alıcı: Elif')
    expect(text(w)).toContain('Ana metin')
    expect(text(w)).toContain('En kötü durum')
    expect(text(w)).toContain('Tüm denetimler geçti')
    expect(w.get('[data-rv="checks"]').attributes('aria-label')).toBe('Kişiselleştirmeden sonraki denetimler')
    expect(hook(w, 'save').text()).toBe('Değişiklikleri kaydet')
    expect(hook(w, 'continue').text()).toBe('Onaya geç')
    expect(hook(w, 'saved').text()).toBe('Kaydedildi · sürüm 2')
    noEnglish(w)
  })

  it('translates the labels and the controls of the editors', async () => {
    const { w } = await open()
    expect(w.get('label[for="sms-body"]').text()).toBe('SMS metni')
    expect(w.get('label[for="email-subject"]').text()).toBe('Konu')
    expect(w.get('label[for="email-body"]').text()).toBe('Gövde')
    expect(w.get('label[for="campaign-name"]').text()).toBe('Kampanya adı')
    expect(w.get('[data-rv="sms-insert"]').attributes('aria-label')).toBe('Değişken ekle: SMS metni')
    expect(w.get('[data-rv="body-insert"]').text()).toContain('Değişkenler yazarken denetlenir. Ekle')
    expect(w.get('[data-rv="body-insert"]').text()).toContain('· bilinen tek değişken')
    expect(w.find('[aria-label="SMS önizlemesi"]').exists()).toBe(true)
    expect(w.find('[aria-label="E-posta önizlemesi"]').exists()).toBe(true)
    expect(w.get('[data-rv="preview-as"]').attributes('aria-label')).toBe('Önizlenen kişi')
    expect(text(w)).toContain('Önizleme · adresler maskeli')
  })

  it('counts the SMS in Turkish', async () => {
    const { w } = await open()
    expect(hook(w, 'chars-for').text()).toBe('karakter · Elif')
    expect(text(w)).toContain('Kodlama')
    expect(text(w)).toContain('Parça sayısı')
    expect(text(w)).toContain('Gönderilecek toplam parça')
    expect(hook(w, 'segments').text()).toContain('tahmin: daha kısa adlar daha az parça gerektirebilir')
    expect(hook(w, 'worst').text()).toBe('121 / 160 · en uzun ad (9 harf)')
  })

  it('says what is wrong in Turkish by the server\'s codes, and keeps the server\'s text for a code it does not know', async () => {
    const unknown = issue('rule.conditions[0]', 'unknown_field', 'unknown field "zip"')
    const { w } = await open({ backend: { [CHECK]: () => failingCheck([issue('sms_body', 'too_long_worst_case', 'sms body could reach 163 characters for the recipients with the longest values, over the limit of 160'), unknown]) } })
    await vi.advanceTimersByTimeAsync(300)
    await settle()
    expect(hook(w, 'sms-body-err').text()).toBe('SMS metni, en uzun değerlere sahip alıcılar için 163 karaktere ulaşabilir; sınır 160.')
    expect(hook(w, 'rule-errors').text()).toBe('unknown field "zip"')
    expect(hook(w, 'verdict').text()).toBe('Devam etmek için 2 sorunu düzeltin')
    expect(text(w)).toContain('SMS: en uzun ad için 163 · 160 sınırını aşıyor')
    expect(hook(w, 'parts').text()).toBe('3 · her biri 67')
    noEnglish(w, ['unknown field "zip"'])
  })

  it('says the check\'s warnings in Turkish by their code', async () => {
    const { w } = await open({
      backend: { [CHECK]: () => checkOf({ warnings: [warning('no_sms_audience', 'Nobody in this audience has consented to SMS, so the SMS would reach no one.'), warning('brand_new', 'A new thing.')] }) },
    })
    await vi.advanceTimersByTimeAsync(300)
    await settle()
    const notes = hook(w, 'notes').text()
    expect(notes).toContain('Bu kitlede kimse SMS iznini vermedi, bu yüzden SMS kimseye ulaşmaz.')
    expect(notes).toContain('A new thing.')
  })

  it('says a person who did not consent, in Turkish', async () => {
    const { w } = await open()
    await w.get('[data-rv="preview-as"]').findAll('button')[1]!.trigger('click')
    await settle()
    expect(hook(w, 'consent-off').text()).toContain('Mert A. e-posta iznini vermedi, bu yüzden yalnızca SMS alır. İzin filtresi onu e-posta gönderiminin dışında tutar')
    expect(hook(w, 'consent-off').text()).toContain('e-posta izni yok')
    noEnglish(w)
  })

  it('says the notices: Claude drafting, a conflict, a refused save, an unreachable save', async () => {
    const drafting = await open({ campaign: savedCampaign({ composing: true }) })
    expect(hook(drafting.w, 'notice').text()).toContain('Claude bu kampanyanın taslağını şimdi hazırlıyor')
    expect(hook(drafting.w, 'notice').text()).toContain('O bitirene kadar düzenleme duraklatıldı.')
    expect(hook(drafting.w, 'verdict').text()).toBe('Taslak yazılırken düzenleme duraklatıldı')
    noEnglish(drafting.w)
    mounted?.unmount()

    const stale = await open({ backend: { [PATCH]: () => conflict() } })
    await stale.w.get('#sms-body').setValue('Yeni metin {{first_name}}')
    await vi.advanceTimersByTimeAsync(300)
    await settle()
    stale.server.campaign = savedCampaign({ version: 3, sms_body: 'başkasının metni' })
    await hook(stale.w, 'save').trigger('click')
    await settle()
    expect(hook(stale.w, 'notice').text()).toContain('Taslak, siz açtıktan sonra değişti')
    expect(hook(stale.w, 'notice-reload').text()).toBe('Yenile')
    noEnglish(stale.w)
    mounted?.unmount()

    const down = await open({ backend: { [PATCH]: () => problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) } })
    await down.w.get('#sms-body').setValue('Yeni metin {{first_name}}')
    await vi.advanceTimersByTimeAsync(300)
    await settle()
    await hook(down.w, 'save').trigger('click')
    await settle()
    expect(hook(down.w, 'notice').text()).toContain('Kayıt tamamlanamadı')
    expect(hook(down.w, 'notice').text()).toContain('Hizmet şimdilik yanıt vermiyor.')
    expect(hook(down.w, 'notice').text()).toContain('"Değişiklikleri kaydet" düğmesine basın')
    noEnglish(down.w)
  })

  it('says a campaign that is gone and one that cannot be opened', async () => {
    const gone = await open({ backend: { [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'campaign not found' }) } })
    expect(hook(gone.w, 'load-error').text()).toContain('Bu kampanya açılamadı')
    expect(hook(gone.w, 'load-error').text()).toContain('Aradığınız kayıt bulunamadı.')
    expect(hook(gone.w, 'load-retry').text()).toBe('Tekrar dene')
    noEnglish(gone.w)
  })

  it('says the loading state', async () => {
    const { w } = await open({ backend: { [PATH]: () => new Promise<Response>(() => undefined) } })
    expect(w.get('[role="status"]').text()).toBe('Taslak yükleniyor…')
  })

  it('says a sample that could not be drawn', async () => {
    const { w } = await open({ backend: { [`${PATH}/sample`]: () => problemResponse(503, { code: 'unavailable', detail: 'x' }) } })
    expect(hook(w, 'sample-error').text()).toContain('Kitleden örnek alınamadı; bu yüzden metin değişkenleriyle gösteriliyor.')
    expect(hook(w, 'sample-retry').text()).toBe('Tekrar dene')
  })

  it('says the empty channels', async () => {
    const { w } = await open({ campaign: savedCampaign({ sms_body: '', email_subject: '', email_body: '' }) })
    expect(hook(w, 'phone-none').text()).toBe('Bu kampanyada SMS yok. Önizlemek için düzenleyicide bir tane yazın.')
    expect(hook(w, 'mail-none').text()).toBe('Bu kampanyada e-posta yok. Önizlemek için bir konu ve bir gövde yazın.')
    expect(text(w)).toContain('Bu kampanyada SMS yok')
    expect(text(w)).toContain('Bu kampanyada e-posta yok')
  })

  it('says a scheduled campaign', async () => {
    const { w } = await open({ campaign: scheduledCampaign() })
    expect(hook(w, 'verdict').text()).toBe('Kampanya zamanlandığı için düzenleme duraklatıldı')
    noEnglish(w)
  })

  it('says the rule\'s removal, the reset to Claude\'s draft and its diff', async () => {
    const { w } = await open({ backend: { [`${PATH}/proposal`]: () => proposalAnswer({ sms_body: 'Selam {{first_name}}, ilk taslak.' }) } })
    expect(hook(w, 'reset').text()).toBe('Sıfırla: Claude taslağı')
    await w.get('button[aria-label^="Kuralı kaldır"]').trigger('click')
    await settle()
    expect(hook(w, 'rule-pending').text()).toMatch(/^1 kural çıkarıldı, henüz kaydedilmedi\. /)
    expect(hook(w, 'rule-undo').text()).toBe('Geri al')
    expect(hook(w, 'sample-note').text()).toContain('Bu kişiler kayıtlı kuraldan geliyor')
    expect(hook(w, 'diff-sms_body').text()).toContain('Claude taslağından bu yana değişenler')
    await hook(w, 'reset').trigger('click')
    await settle()
    expect(hook(w, 'diff-sms_body').text()).toBe('Claude taslağıyla aynı.')
  })

  it('says the alternate copy: its section, its counters, the offer to add it', async () => {
    const both = await open({ campaign: bilingual(), backend: { [CHECK]: () => checkOf({ audience: bilingual().audience }) } })
    expect(hook(both.w, 'alt-title').text()).toBe('İngilizce metni')
    expect(hook(both.w, 'alt-reach').text()).toBe('114 kişi İngilizce konuşuyor · 100 kişiye SMS ile ulaşılıyor · 90 kişiye e-posta ile')
    expect(hook(both.w, 'alt-remove').text()).toBe('Kaldır: İngilizce metni')
    expect(both.w.get('label[for="alt-sms-body"]').text()).toBe('SMS metni (İngilizce)')
    expect(both.w.get('label[for="alt-email-subject"]').text()).toBe('Konu (İngilizce)')
    expect(both.w.get('label[for="alt-email-body"]').text()).toBe('Gövde (İngilizce)')
    // The alternate's copy is English data: the fixtures' own sentences are allowed.
    const data = [altOf().sms_body, altOf().email_subject, altOf().email_body]
    expect(englishLeftovers(text(both.w).replace(/\s+/g, ' '), data)).toEqual([])
    mounted?.unmount()

    const offer = await open({ campaign: monolingual(), backend: { [`${PATH}/proposal`]: () => proposalAnswer(bilingualProposal()), [CHECK]: () => checkOf({ audience: audienceOf() }) } })
    expect(hook(offer.w, 'alt-offer').get('p').text()).toBe('114 kişi İngilizce konuşuyor · 100 kişiye SMS ile ulaşılıyor · 90 kişiye e-posta ile. İngilizce metni ekleyene kadar ana metni alırlar.')
    expect(hook(offer.w, 'alt-add').text()).toBe('İngilizce metni ekle')
    expect(EN.language).toBe('en')
  })

  it('names the copy a person gets when it is not in their language', async () => {
    const people = sampleOf([customer({ language: 'en', first_name: 'Alex', last_initial: 'M' })])
    const { w } = await open({ campaign: savedCampaign({ language: 'tr' }), backend: { [`${PATH}/sample`]: () => people } })
    expect(hook(w, 'copy-tag-sms').text()).toBe('Türkçe metni · Alex için İngilizce metni yok')
  })

  it('follows a switch of language without a remount', async () => {
    const { w } = await open()
    expect(w.get('h1').text()).toBe('İncele ve düzenle')
    setLocale('en')
    await settle()
    expect(w.get('h1').text()).toBe('Review and edit')
    expect(hook(w, 'save').text()).toBe('Save changes')
    expect(hook(w, 'continue').text()).toContain('Continue to approval')
    expect(w.findAll('ol.rv-steps li').map((li) => li.text())).toEqual(['1 Draft ✓', '2 Review', '3 Approve', '4 Send'])
    expect(hook(w, 'rule-words').text()).toContain('city is İstanbul and added to cart')
    expect(hook(w, 'verdict').text()).toBe('All checks pass')
    expect(NO_PROPOSAL.proposal).toBeNull()
  })
})
