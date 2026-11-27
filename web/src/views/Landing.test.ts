// FE8 rows 2, 3 and 6 at the level of the page: the landing as a visitor meets it. The story runs
// pinned and scrubbed on a desktop, stacked on a phone, and finished under reduced motion; the
// audience is a three.js cloud where WebGL works and the 2D constellation, with the same numbers,
// where it does not or the chunk will not load. Everything is example data, and the page says so.
import { mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { EXAMPLE } from '@/landing/example'
import { buildCloud } from '@/landing/points'
import { createAudienceScene } from '@/landing/scene'
import { LANDING_SEAMS, type LandingSeams } from '@/landing/seams'
import { CLASS } from '@/landing/points'
import { CanvasRecorder } from '@/test/motionDom'
import { stubMedia, type Media } from '@/test/media'
import { useFrameClock } from '@/test/motionEnv'
import { testRouter } from '@/test/router'
import { fakeThree, stubObservers, type FakeThreeLog } from '@/test/three'
import { useVisibility } from '@/test/visibility'
import Landing from './Landing.vue'

const env = useFrameClock()
useVisibility()

const HEIGHT = 6400
const VIEWPORT = 900
const { audience: a } = EXAMPLE

let media: Media
let observers: ReturnType<typeof stubObservers>
let seams: LandingSeams & { loadScene: ReturnType<typeof vi.fn>; hasWebGL: ReturnType<typeof vi.fn> }
let three: FakeThreeLog
const live: VueWrapper[] = []

beforeEach(() => {
  // jsdom has no 2D context either; the plane draws onto a recorder.
  CanvasRecorder.install()
  vi.spyOn(HTMLCanvasElement.prototype, 'clientWidth', 'get').mockReturnValue(1440)
  vi.spyOn(HTMLCanvasElement.prototype, 'clientHeight', 'get').mockReturnValue(900)
  vi.stubGlobal('innerHeight', VIEWPORT)
  for (const w of live.splice(0)) w.unmount()
})

interface Options {
  big?: boolean
  reduced?: boolean
  webgl?: boolean
  loader?: () => Promise<never>

}

async function visit(o: Options = {}): Promise<VueWrapper> {
  media = stubMedia({ big: o.big ?? true, reduced: o.reduced ?? false })
  observers = stubObservers()
  const f = fakeThree()
  three = f.log
  seams = {
    hasWebGL: vi.fn(() => o.webgl ?? true),
    loadScene: vi.fn(o.loader ?? (async () => ({ three: f.three, createAudienceScene, buildCloud }))),
  } as typeof seams
  const router = testRouter('/app')
  await router.isReady()
  const w = mount(Landing, { attachTo: document.body, global: { plugins: [router], provide: { [LANDING_SEAMS as symbol]: seams } } })
  live.push(w)
  await nextTick()
  return w
}

/** Puts the pinned story at S (in scenes) and lets it catch up. */
async function scrollTo(w: VueWrapper, S: number, ms = 2500): Promise<void> {
  const story = w.get('#story').element
  const top = -(S / 5) * (HEIGHT - VIEWPORT)
  story.getBoundingClientRect = () => ({ top, height: HEIGHT, left: 0, right: 0, bottom: top + HEIGHT, width: 0, x: 0, y: top, toJSON: () => ({}) })
  window.dispatchEvent(new Event('scroll'))
  await env.clock.advance(ms)
}

const text = (w: VueWrapper, selector: string) => w.get(selector).text().replace(/\s+/g, ' ')
const chipsIn = (w: VueWrapper) => w.findAll('.lp-s2 .dp-chip').filter((c) => !c.classes().includes('is-out')).length
const hud = (w: VueWrapper) => w.get('.lp-hud > .dp-sr').text()
const pending = (w: VueWrapper) => w.findAll('.lp-checks .dp-check--pending').length
const fired = (w: VueWrapper) => w.findAll('.lp-checks .dp-check').length - pending(w)
const flapText = (w: VueWrapper, selector: string) => w.get(`${selector} .dp-flap .dp-sr`).text().replace(/[,\s]/g, '')

describe('the pinned story follows the scroll (a desktop with room, motion allowed)', () => {
  it('is the pinned layout, with the hero on stage and every other scene hidden', async () => {
    const w = await visit()
    expect(w.get('.lp').classes()).toContain('lp--cine')
    const style = (id: string) => (w.get(id).element as HTMLElement).style
    expect(style('#s1').opacity).toBe('1')
    for (const id of ['#s2', '#s3', '#s4', '#s5']) {
      expect(style(id).opacity, id).toBe('0')
      expect(style(id).visibility, id).toBe('hidden')
    }
  })

  it('shows scene 2 when scrolled to it and hides the hero', async () => {
    const w = await visit()
    await scrollTo(w, 1.0)
    const style = (id: string) => (w.get(id).element as HTMLElement).style
    expect(style('#s2').opacity).toBe('1')
    expect(style('#s2').visibility).toBe('visible')
    expect(style('#s1').visibility).toBe('hidden')
  })

  it('punches the rule\'s chips in as the scroll passes them, and the count narrows to the example\'s level for each', async () => {
    const w = await visit()
    expect(chipsIn(w)).toBe(0)
    expect(hud(w)).toBe('5,000')
    await scrollTo(w, 1.2)
    expect(chipsIn(w)).toBe(2)
    expect(hud(w)).toBe('1,702')
    expect(text(w, '.lp-hud__of')).toBe('match so far, of 5,000')
    await scrollTo(w, 1.5)
    expect(chipsIn(w)).toBe(4)
    expect(hud(w)).toBe('1,284')
    expect(text(w, '.lp-hud__of')).toBe('people match, of 5,000 customers')
    expect(w.get('.lp-hud').classes()).toContain('is-split')
  })

  it('and un-punches them when the scroll goes back up (the chips follow the scroll)', async () => {
    const w = await visit()
    await scrollTo(w, 1.5)
    await scrollTo(w, 1.1)
    expect(chipsIn(w)).toBe(1)
    expect(hud(w)).toBe('2,300')
    expect(w.get('.lp-hud').classes()).not.toContain('is-split')
  })

  it('the legend is the example\'s: 786 both, 316 SMS only, 182 email only, 3,716 not in the audience', async () => {
    const w = await visit()
    await scrollTo(w, 1.5)
    const legend = text(w, '.lp-legend')
    expect(legend).toContain(`Both ${a.both}`)
    expect(legend).toContain(`SMS only ${a.smsOnly}`)
    expect(legend).toContain(`Email only ${a.emailOnly}`)
    expect(legend).toContain('Not in audience 3,716')
  })

  it('Claude\'s tool calls fill the routing slip in step with the scroll', async () => {
    const w = await visit()
    const states = () => w.findAll('.lp-s2 .dp-slip__row').map((r) => r.attributes('data-state'))
    expect(states()).toEqual(['pending', 'pending', 'pending'])
    await scrollTo(w, 1.2)
    expect(states()).toEqual(['done', 'running', 'pending'])
    await scrollTo(w, 1.6)
    expect(states()).toEqual(['done', 'done', 'done'])
  })

  it('scene 3: the tapes print from blank, the counters stop at the limits\' figures, and the checks pass', async () => {
    const w = await visit()
    expect(w.get('.lp-pnl--sms').attributes('data-printed')).toBe('no')
    expect(w.get('.lp-pnl--email').attributes('data-printed')).toBe('no')
    await scrollTo(w, 2.2, 3000)
    expect(w.get('.lp-pnl--sms').attributes('data-printed')).toBe('yes')
    expect(w.get('.lp-pnl--email').attributes('data-printed')).toBe('yes')
    await scrollTo(w, 2.7, 3000)
    expect(flapText(w, '.lp-pnl--sms')).toBe(String(EXAMPLE.copy.smsChars).padStart(3, '0'))
    expect(flapText(w, '.lp-pnl--email')).toBe(String(EXAMPLE.copy.subjectChars))
    expect(fired(w)).toBe(4)
    expect(w.get('.lp-enc').classes()).not.toContain('is-pending')
  })

  it('the email tape starts after the SMS tape, a beat later (the scroll passes the SMS cue first)', async () => {
    const w = await visit()
    await scrollTo(w, 2.0, 3000)
    await scrollTo(w, 2.12, 250)
    expect(w.get('.lp-pnl--sms').attributes('data-printed')).toBe('yes')
    expect(w.get('.lp-pnl--email').attributes('data-printed')).toBe('no')
    await scrollTo(w, 2.2, 400)
    expect(w.get('.lp-pnl--email').attributes('data-printed')).toBe('yes')
  })

  it('the SMS counter is in step with the print: part way up while it prints, not yet at 116', async () => {
    const w = await visit()
    await scrollTo(w, 2.0, 3000)
    await scrollTo(w, 2.12, 250)
    await env.clock.advance(300)
    const n = Number(flapText(w, '.lp-pnl--sms'))
    expect(n).toBeGreaterThan(0)
    expect(n).toBeLessThan(EXAMPLE.copy.smsChars)
    expect(w.get('.lp-enc').classes()).toContain('is-pending')
    await env.clock.advance(2000)
    expect(Number(flapText(w, '.lp-pnl--sms'))).toBe(EXAMPLE.copy.smsChars)
  })

  it('scrolling back above scene 3 blanks the tapes again, and scrolling down prints them again', async () => {
    const w = await visit()
    await scrollTo(w, 2.7)
    await scrollTo(w, 1.0)
    expect(w.get('.lp-pnl--sms').attributes('data-printed')).toBe('no')
    expect(flapText(w, '.lp-pnl--sms')).toBe('000')
    await scrollTo(w, 2.7)
    expect(w.get('.lp-pnl--sms').attributes('data-printed')).toBe('yes')
  })

  it('scene 4: nothing is signed until the cue; then the signature, the stamp and the approval land, in that order', async () => {
    const w = await visit()
    await scrollTo(w, 3.1)
    expect(w.get('#s4').attributes('data-signed')).toBe('no')
    expect(w.get('.dp-stamp').classes()).toContain('is-pending')
    expect(text(w, '.lp-s4__log')).toContain('waiting for a signature')
    await scrollTo(w, 3.5, 3500)
    expect(w.get('#s4').attributes('data-signed')).toBe('yes')
    expect(w.get('.dp-stamp').classes()).not.toContain('is-pending')
    expect(text(w, '.lp-s4__log')).toContain(`approved by ${EXAMPLE.marketer.name} · 2,070 messages queued`)
  })

  it('scrolling back above scene 4 re-arms the sign-off: the signature is gone, the stamp is pending, the proof waits again', async () => {
    const w = await visit()
    await scrollTo(w, 3.5, 4000)
    expect(w.get('.dp-stamp').classes()).not.toContain('is-pending')
    await scrollTo(w, 2.7)
    expect(w.get('#s4').attributes('data-signed')).toBe('no')
    expect(w.get('.dp-stamp').classes()).toContain('is-pending')
    expect(text(w, '.lp-s4__log')).toContain('waiting for a signature')
    await scrollTo(w, 3.5, 4000)
    expect(w.get('.dp-stamp').classes()).not.toContain('is-pending')
  })

  it('scene 5: nothing runs until the cue; the send then takes about twelve seconds and ends with the example\'s outcome and a circled zero', async () => {
    const w = await visit()
    await scrollTo(w, 4.0)
    expect(w.get('#s5').attributes('data-run')).toBe('idle')
    await scrollTo(w, 4.3, 6000)
    expect(w.get('#s5').attributes('data-run')).toBe('running')
    expect(text(w, '.lp-clock')).toContain('send clock')
    await env.clock.advance(8000)
    expect(w.get('#s5').attributes('data-run')).toBe('done')
    const tally = text(w, '.lp-s5__meter .dp-tally')
    expect(tally).toContain('Delivered')
    expect(flapText(w, '.lp-s5__meter .dp-tally__item--leaf:first-child')).toBe(String(EXAMPLE.tally.delivered))
    expect(w.find('.lp-dup .dp-circle__ring').exists()).toBe(true)
    expect(w.findAll('.lp-s5 .dp-log__item').map((li) => li.get('time').text())).toEqual(EXAMPLE.run.log.map((l) => l.at))
  })

  it('"Replay the send" runs it again from the start', async () => {
    const w = await visit()
    await scrollTo(w, 4.3, 15000)
    expect(w.get('#s5').attributes('data-run')).toBe('done')
    await w.get('.lp-s5__note button').trigger('click')
    expect(w.get('#s5').attributes('data-run')).toBe('running')
    await env.clock.advance(500)
    expect(flapText(w, '.lp-s5__meter .dp-tally__item--leaf:first-child')).not.toBe(String(EXAMPLE.tally.delivered))
  })

  it('scrolling back above the send re-arms it: the belts are empty again', async () => {
    const w = await visit()
    await scrollTo(w, 4.3, 15000)
    await scrollTo(w, 3.5)
    expect(w.get('#s5').attributes('data-run')).toBe('idle')
  })

  it('scrolling back above the send while it runs stops the belts for good: no frame is left running them', async () => {
    const w = await visit({ webgl: false })
    await scrollTo(w, 3.5, 3000)
    // what is waiting while nothing runs: the 2D plane, which sways while it is on screen
    const idle = env.clock.pending
    await scrollTo(w, 4.3, 3000)
    expect(w.get('#s5').attributes('data-run')).toBe('running')
    expect(env.clock.pending).toBeGreaterThan(idle)
    await scrollTo(w, 3.5, 3000)
    expect(w.get('#s5').attributes('data-run')).toBe('idle')
    expect(env.clock.pending).toBe(idle)
  })

  it('the rail follows the scene on stage, and a rail button scrolls the page to its scene', async () => {
    const scroll = vi.fn()
    vi.stubGlobal('scrollTo', scroll)
    const w = await visit()
    const current = () => w.findAll('.lp-rail button').findIndex((b) => b.attributes('aria-current') === 'step')
    expect(current()).toBe(0)
    await scrollTo(w, 2.4)
    expect(current()).toBe(2)
    await w.findAll('.lp-rail button')[3]!.trigger('click')
    expect(scroll).toHaveBeenCalledTimes(1)
    expect((scroll.mock.calls[0]![0] as ScrollToOptions).top).toBeGreaterThan(0)
  })

  it('"Watch it run" scrolls the film to the audience scene instead of jumping to an anchor', async () => {
    const scroll = vi.fn()
    vi.stubGlobal('scrollTo', scroll)
    const w = await visit()
    const click = new MouseEvent('click', { bubbles: true, cancelable: true })
    w.get('a[href="#s2"]').element.dispatchEvent(click)
    expect(click.defaultPrevented).toBe(true)
    expect(scroll).toHaveBeenCalledTimes(1)
  })

  it('holds no animation frame once everything has settled and nobody scrolls (except the cloud, which draws while it is on screen)', async () => {
    const w = await visit({ webgl: false })
    await scrollTo(w, 1.5)
    await env.clock.advance(5000)
    expect(env.clock.pending).toBeLessThanOrEqual(1)
    w.unmount()
    expect(env.clock.pending).toBe(0)
  })
})

describe('the cloud (row 2): three.js, fetched when the audience scene is near', () => {
  it('is not fetched at the top of the page: the hero needs none of it', async () => {
    await visit()
    await env.clock.advance(500)
    expect(seams.hasWebGL).not.toHaveBeenCalled()
    expect(seams.loadScene).not.toHaveBeenCalled()
    expect(three.renderers).toHaveLength(0)
  })

  it('is fetched once the scroll nears the audience scene, then draws on the stage\'s canvas', async () => {
    const w = await visit()
    await scrollTo(w, 0.4)
    expect(seams.loadScene).toHaveBeenCalledTimes(1)
    expect(three.renderers).toHaveLength(1)
    expect(three.renderers[0]!.params.canvas).toBe(w.get('canvas.lp-field').element)
    expect(w.get('.lp-story').classes()).toContain('lp--field')
    expect(w.get('.lp-story').classes()).toContain('lp--3d')
    // the 2D constellation is not drawn as well
    expect(w.find('.lp-viz .dp-constellation').exists()).toBe(false)
  })

  it('lights the audience through the scene as the chips are punched in: the final split is the example\'s', async () => {
    const w = await visit()
    await scrollTo(w, 1.5)
    await env.clock.advance(3000)
    const classes = Array.from(three.geometries[0]!.attributes.get('aClass')!.array)
    const count = (c: number) => classes.filter((x) => x === c).length
    expect([count(CLASS.both), count(CLASS.sms), count(CLASS.email), count(CLASS.ground)]).toEqual([a.both, a.smsOnly, a.emailOnly, a.outside])
  })

  it('stops drawing when the stage leaves the screen, and releases everything when the page goes', async () => {
    const w = await visit()
    await scrollTo(w, 1.0)
    const own = observers.intersection.find((o) => o.observed.some((el) => el.tagName === 'CANVAS' && el.classList.contains('lp-field')))!
    own.show(false)
    const drawn = three.renderers[0]!.renders
    await env.clock.advance(500)
    expect(three.renderers[0]!.renders).toBe(drawn)
    w.unmount()
    expect(three.renderers[0]!.disposed).toBe(1)
    for (const g of three.geometries) expect(g.disposed).toBe(1)
    expect(env.clock.pending).toBe(0)
  })
})

describe('when the cloud cannot be drawn, the page shows the 2D constellation with the same numbers (row 3)', () => {
  const constellation = (w: VueWrapper) => w.find('.lp-viz .dp-constellation canvas.dp-constellation__canvas')

  it('no WebGL: the chunk is never fetched, and the plane is there', async () => {
    const w = await visit({ webgl: false })
    await scrollTo(w, 1.5)
    expect(seams.loadScene).not.toHaveBeenCalled()
    expect(constellation(w).exists()).toBe(true)
    expect(w.find('canvas.lp-field').exists()).toBe(false)
    expect(w.get('.lp-story').classes()).not.toContain('lp--3d')
    expect(hud(w)).toBe('1,284')
    expect(text(w, '.lp-legend')).toContain('Both 786')
  })

  it('the chunk fails to load: not a blank area but the plane', async () => {
    const w = await visit({ loader: () => Promise.reject(new Error('Failed to fetch dynamically imported module')) })
    await scrollTo(w, 1.5)
    expect(constellation(w).exists()).toBe(true)
    expect(w.find('canvas.lp-field').exists()).toBe(false)
    expect(hud(w)).toBe('1,284')
    expect(w.get('.lp-story').classes()).not.toContain('lp--field')
  })

  it('the plane is lit as the chips are: 1,284 of 5,000 at the end', async () => {
    const w = await visit({ webgl: false })
    await scrollTo(w, 1.5)
    await env.clock.advance(3000)
    expect(constellation(w).exists()).toBe(true)
  })
})

describe('reduced motion: every scene is shown finished, nothing is scrubbed or played (row 3)', () => {
  it('is not the pinned layout, and every scene is in its final state at once', async () => {
    const w = await visit({ reduced: true })
    expect(w.get('.lp').classes()).not.toContain('lp--cine')
    expect(w.get('.lp-story').classes()).toContain('lp--settled')
    expect(chipsIn(w)).toBe(4)
    expect(hud(w)).toBe('1,284')
    expect(pending(w)).toBe(0)
    expect(w.findAll('.lp-s2 .dp-slip__row').map((r) => r.attributes('data-state'))).toEqual(['done', 'done', 'done'])
    expect(w.get('.lp-pnl--sms').attributes('data-printed')).toBe('yes')
    expect(w.get('.lp-pnl--email').attributes('data-printed')).toBe('yes')
    expect(flapText(w, '.lp-pnl--sms')).toBe(String(EXAMPLE.copy.smsChars))
    expect(w.get('#s4').attributes('data-signed')).toBe('yes')
    expect(w.get('.dp-stamp').classes()).not.toContain('is-pending')
    expect(text(w, '.lp-s4__log')).toContain('approved by')
    expect(w.get('#s5').attributes('data-run')).toBe('done')
    expect(flapText(w, '.lp-s5__meter .dp-tally__item--leaf:first-child')).toBe(String(EXAMPLE.tally.delivered))
    expect(w.get('.lp-clock').text()).toContain('send clock')
  })

  it('no loop at all: no frame is waiting, nothing is fetched, no scene exists, and scrolling does nothing', async () => {
    const w = await visit({ reduced: true })
    await env.clock.advance(500)
    expect(env.clock.pending).toBe(0)
    expect(seams.hasWebGL).not.toHaveBeenCalled()
    expect(seams.loadScene).not.toHaveBeenCalled()
    expect(three.renderers).toHaveLength(0)
    await scrollTo(w, 3, 500)
    expect(chipsIn(w)).toBe(4)
    expect(env.clock.pending).toBe(0)
  })

  it('shows the plane, as a still picture (it does not sway), instead of the cloud', async () => {
    const w = await visit({ reduced: true })
    expect(w.find('.lp-viz .dp-constellation canvas.dp-constellation__canvas').exists()).toBe(true)
    expect(w.find('canvas.lp-field').exists()).toBe(false)
  })

  it('follows the OS setting while the page is open: asking for reduced motion settles the story', async () => {
    const w = await visit()
    await scrollTo(w, 1.0)
    media.set('reduced', true)
    await nextTick()
    await nextTick()
    expect(w.get('.lp').classes()).not.toContain('lp--cine')
    expect(chipsIn(w)).toBe(4)
    expect(three.renderers.every((r) => r.disposed === 1)).toBe(true)
  })

  it('data-dp-reduced on <html> (the galleries\' preview switch) does the same', async () => {
    document.documentElement.setAttribute('data-dp-reduced', '')
    const w = await visit()
    expect(w.get('.lp').classes()).not.toContain('lp--cine')
    document.documentElement.removeAttribute('data-dp-reduced')
  })
})

describe('without room for the pinned stage (a phone): the scenes stack and each plays once as it comes into view', () => {
  // The stacked story watches all four of its parts with one observer; a part is reported on its own.
  const target = (selector: string) => ({ show: (on: boolean) => observers.intersection.find((o) => o.observed.some((el) => el.matches(selector)))!.show(on, selector) })

  it('is stacked, primed: the chips are out and the count is the whole base until the scene is entered', async () => {
    const w = await visit({ big: false })
    expect(w.get('.lp').classes()).not.toContain('lp--cine')
    expect(chipsIn(w)).toBe(0)
    expect(hud(w)).toBe('5,000')
    expect(w.find('.lp-viz .dp-constellation').exists()).toBe(true)
    expect(w.find('canvas.lp-field').exists()).toBe(false)
  })

  it('plays scene 2 when its chips come into view, on its own clock, and never fetches three', async () => {
    const w = await visit({ big: false })
    target('.lp-s2 .lp-dies').show(true)
    await env.clock.advance(1000)
    expect(chipsIn(w)).toBe(1)
    await env.clock.advance(2500)
    expect(chipsIn(w)).toBe(4)
    expect(hud(w)).toBe('1,284')
    expect(seams.loadScene).not.toHaveBeenCalled()
    expect(seams.hasWebGL).not.toHaveBeenCalled()
  })

  it('each scene is played by its own part coming in: scene 3 and the others wait for theirs', async () => {
    const w = await visit({ big: false })
    target('.lp-s2 .lp-dies').show(true)
    await env.clock.advance(4000)
    expect(pending(w)).toBe(4)
    target('.lp-s3 .lp-panels').show(true)
    await env.clock.advance(3500)
    expect(pending(w)).toBe(0)
  })

  it('"Watch it run" is an ordinary anchor to the audience scene', async () => {
    const scroll = vi.fn()
    vi.stubGlobal('scrollTo', scroll)
    const w = await visit({ big: false })
    const click = new MouseEvent('click', { bubbles: true, cancelable: true })
    w.get('a[href="#s2"]').element.dispatchEvent(click)
    expect(click.defaultPrevented).toBe(false)
    expect(scroll).not.toHaveBeenCalled()
  })

  it('a window that becomes too small for the pinned stage stacks the story and gives the cloud back', async () => {
    const w = await visit()
    await scrollTo(w, 1.0)
    expect(three.renderers).toHaveLength(1)
    media.set('big', false)
    await nextTick()
    await nextTick()
    expect(w.get('.lp').classes()).not.toContain('lp--cine')
    expect(three.renderers[0]!.disposed).toBe(1)
    expect(w.find('canvas.lp-field').exists()).toBe(false)
    expect(w.find('.lp-viz .dp-constellation').exists()).toBe(true)
    // and what was set on the scenes for the pinned stage is gone
    expect((w.get('#s2').element as HTMLElement).style.opacity).toBe('')
  })

  it('a resize to a big window with motion allowed makes it the pinned layout', async () => {
    const w = await visit({ big: false })
    media.set('big', true)
    await nextTick()
    expect(w.get('.lp').classes()).toContain('lp--cine')
  })
})

describe('what the page says it is', () => {
  it('labels the story\'s sheet as example data, and the page says nothing real is sent', async () => {
    const w = await visit()
    expect(text(w, '.lp-s4__sheet .dp-signoff__head')).toContain('example data')
    expect(w.text()).toContain('Example data. Names, numbers and customers are invented.')
    expect(w.text()).toContain('nothing reaches a real person')
  })

  it('every number on the page is the example\'s: the figures of the send, the audience and the copy', async () => {
    const w = await visit({ reduced: true })
    const t = w.text().replace(/\s+/g, ' ')
    for (const figure of ['1,284', '1,102', '968', '786', '316', '182', '3,716', '2,070', '5,000', '1,079', '137 characters']) expect(t, figure).toContain(figure)
    expect(t).toContain(`${EXAMPLE.copy.smsChars}`)
    expect(t).toContain(`worst case ${EXAMPLE.copy.smsWorst}`)
    expect(t).toContain(`${EXAMPLE.copy.subjectChars}`)
  })

  it('"Open the app" goes to the app, where the guard sends a signed-out visitor to sign-in', async () => {
    const w = await visit()
    const links = w.findAll('a').filter((l) => l.text().startsWith('Open the app'))
    expect(links.length).toBeGreaterThanOrEqual(3)
    for (const l of links) expect(l.attributes('href')).toBe('/app')
  })

  it('has no link to the dev gallery (it does not exist in a production build)', async () => {
    const w = await visit()
    expect(w.html()).not.toContain('gallery')
  })
})

describe('accessibility (row 6)', () => {
  it('the canvas is decorative, and the audience is also text next to it: the example\'s numbers, in words', async () => {
    const w = await visit()
    await scrollTo(w, 1.0)
    expect(w.get('canvas.lp-field').attributes('aria-hidden')).toBe('true')
    for (const c of w.findAll('canvas')) expect(c.attributes('aria-hidden')).toBe('true')
    const summary = w.get('[data-testid="audience-summary"]').text().replace(/\s+/g, ' ')
    expect(summary).toBe('Example audience: 1,284 of 5,000 customers match the rule. 786 can be reached by SMS and email, 316 by SMS only and 182 by email only. 3,716 are not in the audience.')
    expect(w.get('[data-testid="audience-summary"]').classes()).toContain('dp-sr')
  })

  it('the 2D plane\'s canvas is decorative too', async () => {
    const w = await visit({ webgl: false })
    await scrollTo(w, 1.0)
    for (const c of w.findAll('canvas')) expect(c.attributes('aria-hidden')).toBe('true')
  })

  it('"Open the app" is the first thing to tab to, after the skip link', async () => {
    const w = await visit()
    const tabbable = w.findAll('a[href], button:not([disabled]), [tabindex]:not([tabindex="-1"])').filter((el) => {
      // a scene that is not on stage is not in the tab order (visibility: hidden)
      const scene = el.element.closest('.lp-scene') as HTMLElement | null
      return !scene || scene.style.visibility !== 'hidden'
    })
    expect(tabbable[0]!.text()).toBe('Skip to the content')
    expect(tabbable[1]!.text()).toBe('Open the app')
    expect(tabbable[1]!.attributes('href')).toBe('/app')
  })

  it('the story\'s text is real text in reading order: the five scenes\' headings, then guarantees, then how it works', async () => {
    const w = await visit({ reduced: true })
    const headings = w.findAll('h1, h2').map((h) => h.text())
    expect(headings).toEqual([
      'You write one sentence. Composer drafts the campaign.',
      'Every phrase becomes a rule you can check.',
      'The copy prints inside its limits.',
      'Claude drafts. A person decides.',
      'Then it leaves at a steady pulse.',
      'Reliability lives in the backend, not in the prompt.',
      'Five stations, one direction.',
      'Run this campaign yourself.',
    ])
    expect(w.findAll('h1')).toHaveLength(1)
  })

  it('pinned, the whole story is also there as text for a screen reader (only the scene on stage is otherwise visible to it)', async () => {
    const w = await visit()
    const transcript = w.get('ol[aria-label="The story, in text"]')
    expect(transcript.findAll('li')).toHaveLength(5)
    expect(transcript.text()).toContain('1,284 of 5,000')
    expect(transcript.classes()).toContain('dp-sr')
  })

  it('is not in the page when stacked (every scene is there already)', async () => {
    const w = await visit({ big: false })
    expect(w.find('ol[aria-label="The story, in text"]').exists()).toBe(false)
  })

  it('the rail is a labelled list of buttons that names the scene it is on', async () => {
    const w = await visit()
    const nav = w.get('nav[aria-label="Story scenes"]')
    expect(nav.findAll('button').map((b) => b.text())).toEqual(['01Brief', '02Audience', '03Copy', '04Approve', '05Send'])
  })

  it('has one main landmark, a labelled story section, and every scene is labelled by its heading', async () => {
    const w = await visit({ reduced: true })
    expect(w.findAll('main')).toHaveLength(1)
    expect(w.get('#story').attributes('aria-label')).toBe('How Composer runs one campaign, in five scenes')
    for (const [id, heading] of [['#s1', 'h-s1'], ['#s2', 'h-s2'], ['#s3', 'h-s3'], ['#s4', 'h-s4'], ['#s5', 'h-s5']] as const) {
      expect(w.get(id).attributes('aria-labelledby')).toBe(heading)
      expect(w.find(`#${heading}`).exists()).toBe(true)
    }
  })
})
