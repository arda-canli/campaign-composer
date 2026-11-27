import { describe, expect, it } from 'vitest'
import { signature } from './signature'
import { expectParity } from '@/test/motionParity'
import { fragment, html } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

const SVG = (paths: number) =>
  `<svg class="dp-sig" viewBox="0 0 240 92" aria-hidden="true">${'<path d="M30 34 C16 24 4 40 18 46"/>'.repeat(paths)}</svg>`

/** jsdom has no getTotalLength; each path gets a length. */
function withLengths<T extends HTMLElement>(root: T, lens: number[]): T {
  root.querySelectorAll('path').forEach((p, i) => Object.defineProperty(p, 'getTotalLength', { value: () => lens[i] ?? 0, configurable: true }))
  return root
}

function sig(lens: number[]) {
  const host = withLengths(html(SVG(lens.length)), lens)
  return { svg: host.querySelector('svg')!, paths: [...host.querySelectorAll('path')] }
}

describe('signature (row 7)', () => {
  it('hides the stroke and draws it like a pen: dasharray = length + gap, the offset runs from the length to 0, sine in-out', async () => {
    const { svg, paths } = sig([100])
    const run = signature(svg, { duration: 1 })
    expect(paths[0]!.style.strokeDasharray).toBe('100 102')
    expect(paths[0]!.style.strokeDashoffset).toBe('100') // nothing drawn yet
    await env.clock.frame(100) // the delay of 0 settles
    await env.clock.advance(600, 100) // six frames: the sixth is half way
    expect(Number(paths[0]!.style.strokeDashoffset)).toBeCloseTo(50, 6)
    await env.clock.advance(800, 100)
    expect(await run).toBe(true)
  })

  it('leaves the path fully drawn at the end: no dash styles at all', async () => {
    const { svg, paths } = sig([100, 60])
    const run = signature(svg, { duration: 0.5 })
    await env.clock.drain(50)
    expect(await run).toBe(true)
    for (const p of paths) {
      expect(p.style.strokeDasharray).toBe('')
      expect(p.style.strokeDashoffset).toBe('')
    }
  })

  it('several paths draw one after another, in proportion to their length', async () => {
    const { svg, paths } = sig([100, 50])
    void signature(svg, { duration: 1 })
    await env.clock.frame(100)
    await env.clock.advance(600, 100) // half way: 75 of 150 units drawn
    expect(Number(paths[0]!.style.strokeDashoffset)).toBeCloseTo(25, 6)
    expect(Number(paths[1]!.style.strokeDashoffset)).toBeCloseTo(50, 6) // the second has not started
    await env.clock.advance(300, 100)
    expect(Number(paths[0]!.style.strokeDashoffset)).toBeCloseTo(0, 6)
    expect(Number(paths[1]!.style.strokeDashoffset)).toBeGreaterThan(0)
  })

  it('takes a lone <path> as well as an <svg>', async () => {
    const { paths } = sig([80])
    const run = signature(paths[0] as SVGPathElement, { duration: 0.2 })
    expect(paths[0]!.style.strokeDasharray).toBe('80 82')
    await env.clock.drain(50)
    expect(await run).toBe(true)
    expect(paths[0]!.style.strokeDasharray).toBe('')
  })

  it('waits for the delay before drawing', async () => {
    const { svg, paths } = sig([100])
    void signature(svg, { duration: 1, delay: 0.5 })
    await env.clock.advance(400, 100)
    expect(paths[0]!.style.strokeDashoffset).toBe('100')
    await env.clock.advance(700, 100)
    expect(Number(paths[0]!.style.strokeDashoffset)).toBeLessThan(100)
  })

  it('reduced motion: fully drawn at once, no frames', async () => {
    setReduced()
    const { svg, paths } = sig([100])
    expect(await signature(svg)).toBe(true)
    expect(paths[0]!.style.strokeDasharray).toBe('')
    expect(env.clock.pending).toBe(0)
  })

  it('a path with no measurable length (no layout) is left drawn and resolves true', async () => {
    const host = html(SVG(1))
    expect(await signature(host.querySelector('svg')!)).toBe(true)
    expect(env.clock.pending).toBe(0)
  })

  it('a second call cancels the first: it resolves false and the stroke is left fully drawn', async () => {
    const { svg, paths } = sig([100])
    const first = signature(svg, { duration: 2 })
    await env.clock.advance(500, 100)
    expect(paths[0]!.style.strokeDashoffset).not.toBe('')
    setReduced()
    void signature(svg)
    expect(await first).toBe(false)
    expect(paths[0]!.style.strokeDasharray).toBe('')
    expect(paths[0]!.style.strokeDashoffset).toBe('')
  })

  it('resolves false when there is no path', async () => {
    expect(await signature(null)).toBe(false)
    expect(await signature(html('<svg></svg>').querySelector('svg')!)).toBe(false)
  })

  it('frame by frame, the same as the approved source', async () => {
    const t = await expectParity(
      () => withLengths(fragment(SVG(3)), [120, 80, 40]),
      (api, root, log) => void api.signature(root.querySelector('svg')!, { duration: 0.8, delay: 0.1 }).then((ok) => log('signature ' + ok)),
      { frames: 140, step: 10 },
    )
    expect(t.log).toEqual(['signature true'])
    await expectParity(
      () => withLengths(fragment(SVG(1)), [100]),
      async (api, root, log, clock) => {
        const svg = root.querySelector('svg')!
        void api.signature(svg, { duration: 1 }).then((ok) => log('first ' + ok))
        await clock.advance(300, 10)
        void api.signature(svg, { duration: 0.3 }).then((ok) => log('second ' + ok))
      },
      { frames: 60, step: 10 },
    )
    await expectParity(() => withLengths(fragment(SVG(1)), [100]), (api, root, log) => void api.signature(root.querySelector('svg')!).then((ok) => log('r ' + ok)), { frames: 2, reduced: true })
  })
})
