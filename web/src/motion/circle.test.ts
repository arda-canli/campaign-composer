import { describe, expect, it } from 'vitest'
import { circle } from './circle'
import { expectParity } from '@/test/motionParity'
import { fragment, html, req } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

const RING_D = 'M74 9C56 -1 14 4 7 27C0 51 46 60 78 49C97 42 99 19 66 8'

function zero() {
  const host = html('<span class="zero">0</span>')
  const el = host.querySelector<HTMLElement>('.zero')!
  return { el, rings: () => el.querySelectorAll('.dp-circle__ring'), d: () => req(el.querySelector('path'), 'the ring path').getAttribute('d')! }
}

describe('circle (row 7)', () => {
  it('injects one decorative SVG ring and marks the element dp-circle', async () => {
    const { el, rings } = zero()
    void circle(el)
    expect(el.classList.contains('dp-circle')).toBe(true)
    expect(rings()).toHaveLength(1)
    const svg = rings()[0]!
    expect(svg.namespaceURI).toBe('http://www.w3.org/2000/svg')
    expect(svg.getAttribute('viewBox')).toBe('0 0 100 60')
    expect(svg.getAttribute('preserveAspectRatio')).toBe('none')
    expect(svg.getAttribute('aria-hidden')).toBe('true')
    expect(svg.getAttribute('focusable')).toBe('false')
    expect(el.textContent).toBe('0') // the number is still there
  })

  it('draws the ring in one stroke by growing the path, and ends with the complete path', async () => {
    const { el, d } = zero()
    const run = circle(el, { duration: 1 })
    expect(d()).toBe('M74 9') // nothing drawn yet
    await env.clock.frame(100) // the delay of 0 settles
    await env.clock.frame(100) // p = 0
    await env.clock.advance(500, 100) // p = 0.5: quad(0.5) of the 91 points is 46, so 45 line segments
    expect(d().split('L')).toHaveLength(46)
    expect(d().startsWith('M74.00 9.00L')).toBe(true) // it starts at the first sampled point of the curve
    await env.clock.advance(700, 100)
    expect(await run).toBe(true)
    expect(d()).toBe(RING_D)
  })

  it('draws more of the ring as time passes, never less', async () => {
    const { el, d } = zero()
    void circle(el, { duration: 1 })
    let last = 0
    for (let i = 0; i < 14 && d() !== RING_D; i++) {
      await env.clock.frame(100)
      if (d() === RING_D) break // the end swaps the sampled polyline for the real curve
      const n = d().split('L').length
      expect(n).toBeGreaterThanOrEqual(last)
      last = n
    }
    expect(last).toBeGreaterThan(40)
  })

  it('instant and reduced motion: the complete ring now, no frames', async () => {
    const a = zero()
    expect(await circle(a.el, { instant: true })).toBe(true)
    expect(a.d()).toBe(RING_D)
    expect(env.clock.pending).toBe(0)

    setReduced()
    const b = zero()
    expect(await circle(b.el)).toBe(true)
    expect(b.d()).toBe(RING_D)
  })

  it('reuses the ring when called again: still one', async () => {
    const { el, rings } = zero()
    await circle(el, { instant: true })
    await circle(el, { instant: true })
    const run = circle(el, { duration: 0.1 })
    await env.clock.drain(10)
    await run
    expect(rings()).toHaveLength(1)
  })

  it('a second call cancels the first: it resolves false and the ring is left complete', async () => {
    const { el, d } = zero()
    const first = circle(el, { duration: 2 })
    await env.clock.advance(400, 100)
    expect(d()).not.toBe(RING_D)
    void circle(el, { instant: true })
    expect(await first).toBe(false)
    expect(d()).toBe(RING_D)
  })

  it('waits for the delay', async () => {
    const { el, d } = zero()
    void circle(el, { delay: 0.5, duration: 0.5 })
    await env.clock.advance(400, 100)
    expect(d()).toBe('M74 9')
  })

  it('resolves false for a missing element', async () => {
    expect(await circle(null)).toBe(false)
  })

  it('frame by frame, the same as the approved source', async () => {
    const fixture = () => fragment('<span class="zero">0</span>')
    const t = await expectParity(
      fixture,
      (api, root, log) => void api.circle(root.querySelector<HTMLElement>('.zero')!, { delay: 0.05 }).then((ok) => log('circle ' + ok)),
      { frames: 90, step: 10 },
    )
    expect(t.log).toEqual(['circle true'])
    await expectParity(
      fixture,
      async (api, root, log, clock) => {
        const el = root.querySelector<HTMLElement>('.zero')!
        void api.circle(el, { duration: 1 }).then((ok) => log('first ' + ok))
        await clock.advance(300, 10)
        void api.circle(el, { duration: 0.2 }).then((ok) => log('second ' + ok))
      },
      { frames: 50, step: 10 },
    )
    await expectParity(fixture, (api, root, log) => void api.circle(root.querySelector<HTMLElement>('.zero')!, { instant: true }).then((ok) => log('i ' + ok)), { frames: 2 })
    await expectParity(fixture, (api, root, log) => void api.circle(root.querySelector<HTMLElement>('.zero')!).then((ok) => log('r ' + ok)), { frames: 2, reduced: true })
  })
})
