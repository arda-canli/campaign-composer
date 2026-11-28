// I18N-6: the landing page in Turkish by default, English on the switch, in each of the ways the
// story runs (settled under reduced motion, stacked on a phone, pinned on a desktop).
import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { setLocale } from '@/i18n'
import { idleSend, sendAt } from '@/landing/run'
import { buildCloud } from '@/landing/points'
import { createAudienceScene } from '@/landing/scene'
import { LANDING_SEAMS, type LandingSeams } from '@/landing/seams'
import { englishLeftovers } from '@/test/i18n'
import { stubMedia } from '@/test/media'
import { CanvasRecorder } from '@/test/motionDom'
import { useFrameClock } from '@/test/motionEnv'
import { testRouter } from '@/test/router'
import { fakeThree, stubObservers } from '@/test/three'
import { useVisibility } from '@/test/visibility'
import Landing from './Landing.vue'

useFrameClock()
useVisibility()

let w: VueWrapper | undefined
beforeEach(() => {
  setLocale('tr')
  CanvasRecorder.install()
  vi.spyOn(HTMLCanvasElement.prototype, 'clientWidth', 'get').mockReturnValue(1440)
  vi.spyOn(HTMLCanvasElement.prototype, 'clientHeight', 'get').mockReturnValue(900)
})
afterEach(() => w?.unmount())

async function visit(o: { big: boolean; reduced: boolean }) {
  stubMedia(o)
  stubObservers()
  const f = fakeThree()
  const seams = { hasWebGL: vi.fn(() => true), loadScene: vi.fn(async () => ({ three: f.three, createAudienceScene, buildCloud })) } as unknown as LandingSeams
  const router = testRouter('/app')
  await router.isReady()
  w = mount(Landing, { attachTo: document.body, global: { plugins: [router], provide: { [LANDING_SEAMS as symbol]: seams } } })
  await nextTick()
  return w
}

// Example data that is Turkish on purpose (the brief, Claude's copy, the campaign name), plus the
// SQL sample: the leftovers detector would otherwise read them as English.
const DATA = [
  // The SQL the guarantee shows is code, not prose.
  'AND consent_sms OR consent_email',
  "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.",
  'Son 30 günde sepetine ürün ekleyip',
  'alışveriş yapmayan',
  "İstanbul'daki",
  'kullanıcılara %30 indirim hatırlatması gönder.',
  'Sepet hatırlatma · %30',
  'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.',
]
const attrs = (page: VueWrapper) => page.findAll('[aria-label],[title]').flatMap((e) => [e.attributes('aria-label') ?? '', e.attributes('title') ?? ''])

describe('the landing in Turkish', () => {
  it('writes the whole page, reduced motion, in Turkish with no English left', async () => {
    const page = await visit({ big: true, reduced: true })
    const txt = page.text().replace(/\s+/g, ' ')
    for (const s of ['Uygulamayı aç', 'Garantiler', 'Nasıl çalışır', 'Beş durak, tek yön.', 'Bu kampanyayı kendiniz çalıştırın.', 'Örnek veri.', 'Bir cümle yazarsınız', 'Provayı', 'Mükerrer', 'Prova onayı', 'şehir = İstanbul', 'Kitleyi say: 1.284', 'SMS · bant 01 · TR', 'E-posta · bant 02 · TR', 'Gönderimi yeniden oynat', 'CRM pazarlama']) {
      expect(txt).toContain(s)
    }
    expect(page.get('a.dp-skip').text()).toBe('İçeriğe geç')
    expect(page.get('nav.lp-nav').attributes('aria-label')).toBe('Sayfa')
    expect(englishLeftovers(page.text(), DATA)).toEqual([])
    expect(englishLeftovers(attrs(page).join(' '), DATA)).toEqual([])
  })

  it('numbers use the Turkish grouping', async () => {
    const page = await visit({ big: true, reduced: true })
    const txt = page.text().replace(/\s+/g, ' ')
    expect(txt).toContain('1.284')
    expect(txt).not.toContain('1,284')
    expect(page.get('[data-testid="audience-summary"]').text()).toContain('5.000')
  })

  it('the stacked story, on a phone, is Turkish too', async () => {
    const page = await visit({ big: false, reduced: false })
    expect(englishLeftovers(page.text(), DATA)).toEqual([])
    expect(page.get('.lp-s5 .dp-log').attributes('aria-label')).toBe('Olay günlüğü, en yenisi üstte')
  })

  it('the pinned story prints its text-only version in Turkish', async () => {
    const page = await visit({ big: true, reduced: false })
    const sr = page.get('ol.dp-sr')
    expect(sr.attributes('aria-label')).toBe('Hikâye, metin olarak')
    expect(englishLeftovers(sr.text(), DATA)).toEqual([])
  })

  it('follows the switch without a remount', async () => {
    const page = await visit({ big: true, reduced: true })
    setLocale('en')
    await nextTick()
    expect(page.get('a.dp-skip').text()).toBe('Skip to the content')
    expect(page.text()).toContain('Five stations, one direction.')
    expect(page.text()).toContain('1,284')
  })
})

describe('the send run speaks the language of the moment', () => {
  it('its log, belt rates and queue state are Turkish in tr and unchanged in en', () => {
    const run = sendAt(20)
    expect(run.log[0]!.text).toBe('sms · devam etti')
    expect(run.rate.sms.text).toBe('bitti')
    expect(idleSend().rate.sms.text).toBe('kuyrukta')
    expect(idleSend().log[0]!.text).toBe('kampanya Zeynep K. tarafından onaylandı · 2.070 mesaj kuyruğa alındı')
    setLocale('en')
    expect(sendAt(20).log[0]!.text).toBe('sms · resumed')
    expect(sendAt(20).rate.sms.text).toBe('done')
    expect(idleSend().rate.sms.text).toBe('queued')
  })
})
