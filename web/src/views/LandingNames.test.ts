// LN1: the landing shows the copy as a person receives it, with the name marked and no template syntax.
import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { setLocale, type Locale } from '@/i18n'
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
  CanvasRecorder.install()
  vi.spyOn(HTMLCanvasElement.prototype, 'clientWidth', 'get').mockReturnValue(1440)
  vi.spyOn(HTMLCanvasElement.prototype, 'clientHeight', 'get').mockReturnValue(900)
})
afterEach(() => w?.unmount())

async function visit(lang: Locale) {
  setLocale(lang)
  stubMedia({ big: true, reduced: true })
  stubObservers()
  const f = fakeThree()
  const seams = { hasWebGL: vi.fn(() => true), loadScene: vi.fn(async () => ({ three: f.three, createAudienceScene, buildCloud })) } as unknown as LandingSeams
  const router = testRouter('/app')
  await router.isReady()
  w = mount(Landing, { attachTo: document.body, global: { plugins: [router], provide: { [LANDING_SEAMS as symbol]: seams } } })
  await nextTick()
  return w
}
const squash = (s: string) => s.replace(/\s+/g, ' ')

describe.each(['tr', 'en'] as const)('the landing names (%s)', (lang) => {
  it('shows no template syntax', async () => {
    const page = await visit(lang)
    expect(page.text()).not.toContain('{{')
    expect(page.text()).not.toContain('first_name')
    expect(page.html()).not.toContain('dp-var')
  })

  it('the example is Zeynep: the marketer, the recipient and the signature, and nobody called Elif', async () => {
    const page = await visit(lang)
    expect(page.text()).toContain('Zeynep')
    expect(page.html()).toContain('Zeynep K.')
    expect(page.text()).not.toContain('Elif')
    expect(page.html()).not.toContain('Elif')
  })

  it('marks Zeynep in the SMS tape and the email tape', async () => {
    const page = await visit(lang)
    const sms = page.get('.lp-pnl--sms')
    expect(sms.findAll('mark.dp-name').map((x) => x.text())).toEqual(['Zeynep'])
    expect(sms.text()).toContain('/ 160')
    const email = page.get('.lp-pnl--email')
    expect(email.findAll('mark.dp-name').length).toBeGreaterThanOrEqual(2)
  })

  it('keeps the counter and the worst case as before', async () => {
    const page = await visit(lang)
    expect(page.get('.lp-pnl--sms .lp-ctr').text()).toContain('118')
    expect(squash(page.text())).toContain('Gülşahnur')
  })
})

describe('the landing names, wording', () => {
  it('Turkish: lede, checklist, sign-off row and caption', async () => {
    const page = await visit('tr')
    const t = squash(page.text())
    expect(t).toContain('Her mesaj alıcının kendi adıyla gider')
    expect(t).toContain('Yalnızca ad kişiselleştirilir')
    expect(t).toContain('Kişiselleştirme')
    expect(t).toContain('yalnızca ad')
    expect(t).toContain('Ad her alıcı için değişir; sınırlar ad yerleştirildikten sonra sayılır.')
    expect(t).not.toContain('Değişkenler')
    expect(englishLeftovers(page.text(), ['AND consent_sms OR consent_email', 'Selam Zeynep, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.'])).toEqual([])
  })

  it('English: lede, checklist, sign-off row and caption', async () => {
    const page = await visit('en')
    const t = squash(page.text())
    expect(t).toContain("Each message goes out with the recipient's own name")
    expect(t).toContain('Only the first name is personalised')
    expect(t).toContain('Personalisation')
    expect(t).toContain('first name only')
    expect(t).toContain('The name changes for every recipient; limits are counted after it is filled in.')
    expect(t).not.toContain('Variables')
  })
})
