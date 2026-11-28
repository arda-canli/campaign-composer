// The language switch in the landing's header (I18N-1). The story below it is I18N-6's.
import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { locale } from '@/i18n'
import { buildCloud } from '@/landing/points'
import { createAudienceScene } from '@/landing/scene'
import { LANDING_SEAMS, type LandingSeams } from '@/landing/seams'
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

async function visit() {
  stubMedia({ big: false, reduced: true })
  stubObservers()
  const f = fakeThree()
  const seams = { hasWebGL: vi.fn(() => true), loadScene: vi.fn(async () => ({ three: f.three, createAudienceScene, buildCloud })) } as unknown as LandingSeams
  const router = testRouter('/app')
  await router.isReady()
  w = mount(Landing, { attachTo: document.body, global: { plugins: [router], provide: { [LANDING_SEAMS as symbol]: seams } } })
  await nextTick()
  return w
}

describe('the landing header', () => {
  it('ends with the language switch, after the page links and the open-the-app button', async () => {
    const page = await visit()
    const header = page.get('header.lp-top')
    const kids = Array.from(header.element.children)
    expect(kids.at(-1)?.classList.contains('app-locale')).toBe(true)
    expect(header.findAll('.app-locale button').map((b) => b.text())).toEqual(['TR', 'EN'])
    await header.findAll('.app-locale button')[0]!.trigger('click')
    expect(locale()).toBe('tr')
    expect(header.findAll('.app-locale button')[0]!.attributes('aria-pressed')).toBe('true')
  })
})
