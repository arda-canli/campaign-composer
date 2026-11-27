import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as port from '@/motion'
import { constellation, type ConstellationController, type ConstellationOptions, type ConstellationPoint } from './constellation'
import { setFrameClock } from './job'
import { FakeFrameClock } from '@/test/frameClock'
import { CanvasRecorder, html, layout, req, type DrawCall, type FakeContext2D } from '@/test/motionDom'
import { loadReference, referenceRoot } from '@/test/motionReference'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

beforeEach(() => {
  CanvasRecorder.install()
  // jsdom reports a document that is not visible; the loop only runs for a visible one.
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => false })
})
afterEach(() => {
  delete (document as { hidden?: boolean }).hidden
})

const W = 800
const H = 500

interface Rig {
  canvas: HTMLCanvasElement
  ctx: FakeContext2D
  rec: CanvasRecorder
  ctl: ConstellationController
  hovers: Array<ConstellationPoint | null>
  clicks: ConstellationPoint[]
}

function makeCanvas(w = W, h = H) {
  const host = html('<canvas></canvas>')
  const canvas = layout(host.querySelector('canvas')!, { clientWidth: w, clientHeight: h })
  canvas.getBoundingClientRect = () => ({ left: 0, top: 0, width: w, height: h, right: w, bottom: h, x: 0, y: 0, toJSON: () => ({}) })
  const rec = new CanvasRecorder()
  return { canvas, rec, ctx: rec.attach(canvas) }
}

function rig(opts: ConstellationOptions = {}, size: [number, number] = [W, H]): Rig {
  const { canvas, rec, ctx } = makeCanvas(...size)
  const hovers: Array<ConstellationPoint | null> = []
  const clicks: ConstellationPoint[] = []
  const ctl = rec.within(() => constellation(canvas, { onHover: (p) => hovers.push(p), onClick: (p) => clicks.push(p), ...opts }))
  return { canvas, ctx, rec, ctl, hovers, clicks }
}

const move = (canvas: HTMLElement, x: number, y: number) => canvas.dispatchEvent(new MouseEvent('pointermove', { clientX: x, clientY: y, bubbles: true }))
const centre = (c: DrawCall) => ({ x: c.x + c.w / 2, y: c.y + c.h / 2 })
const key = (c: DrawCall) => [c.x, c.y, c.w, c.h, c.alpha, c.sprite]
const spriteCounts = (ctx: FakeContext2D) => [0, 1, 2, 3].map((s) => ctx.frameCalls.filter((c) => c.sprite === s).length)

describe('constellation: the layout is deterministic (row 9)', () => {
  it('the same seed draws the same picture: every point in the same place, size, alpha and sprite', () => {
    const a = rig({ seed: 7 })
    const b = rig({ seed: 7 })
    expect(a.ctx.frameCalls.length).toBe(1284)
    expect(a.ctx.frameCalls.map(key)).toEqual(b.ctx.frameCalls.map(key))
  })

  it('a different seed draws a different one', () => {
    const a = rig({ seed: 7 })
    const b = rig({ seed: 8 })
    expect(a.ctx.frameCalls.map(key)).not.toEqual(b.ctx.frameCalls.map(key))
  })

  it('the default seed is 20261125 and the default audience is 1,284 of 5,000', () => {
    const a = rig()
    const b = rig({ seed: 20261125, total: 5000 })
    expect(a.ctl.stats()).toEqual({ lit: 1284, sms: 1102, email: 968, both: 786, smsOnly: 316, emailOnly: 182, none: 0, total: 5000 })
    expect(a.ctx.frameCalls.map(key)).toEqual(b.ctx.frameCalls.map(key))
  })

  it('draws exactly the lit points, and the sprite of each channel as many times as the stats say', () => {
    const { ctx, ctl } = rig({ lit: 1000, sms: 100, email: 200 })
    expect(ctx.frameCalls).toHaveLength(1000)
    expect(ctl.stats()).toMatchObject({ lit: 1000, both: 0, smsOnly: 100, emailOnly: 200, none: 700 })
    expect(spriteCounts(ctx)).toEqual([100, 200, 0, 700]) // SMS, email, both, no channel
  })

  it('keeps every point inside the canvas, and draws nearer rows larger', () => {
    const { ctx } = rig()
    for (const c of ctx.frameCalls) {
      const { x, y } = centre(c)
      expect(x).toBeGreaterThan(-20)
      expect(x).toBeLessThan(W + 20)
      expect(y).toBeGreaterThan(0)
      expect(y).toBeLessThan(H)
    }
    const sizes = ctx.frameCalls.map((c) => c.h)
    expect(Math.max(...sizes)).toBeGreaterThan(Math.min(...sizes))
  })

  it('matches the approved source, point for point', async () => {
    for (const opts of [{}, { seed: 99, total: 800, lit: 300, sms: 200, email: 150, focus: [-0.3, 0.1] as const, angle: 0.4 }]) {
      const typed = rig({ drift: false, ...opts })
      const clock = new FakeFrameClock()
      const { canvas, rec, ctx } = makeCanvas()
      rec.within(() => loadReference(referenceRoot(clock)).constellation(canvas, { drift: false, ...opts }))
      expect(typed.ctx.frameCalls.length).toBeGreaterThan(0)
      expect(typed.ctx.frameCalls.map(key)).toEqual(ctx.frameCalls.map(key))
    }
  })
})

describe('constellation: setLit and its stats (row 9)', () => {
  it('splits the lit set into both, smsOnly, emailOnly and none', () => {
    const { ctl } = rig()
    ctl.setLit(1000, { sms: 100, email: 200 }, { instant: true })
    expect(ctl.stats()).toEqual({ lit: 1000, sms: 100, email: 200, both: 0, smsOnly: 100, emailOnly: 200, none: 700, total: 5000 })
    ctl.setLit(1000, { sms: 900, email: 800 }, { instant: true })
    expect(ctl.stats()).toEqual({ lit: 1000, sms: 900, email: 800, both: 700, smsOnly: 200, emailOnly: 100, none: 0, total: 5000 })
  })

  it('without a split it keeps the ratio of the last one', () => {
    const { ctl } = rig()
    ctl.setLit(500, undefined, { instant: true })
    // 500 x 1102/1284 = 429.1 and 500 x 968/1284 = 376.9
    expect(ctl.stats()).toEqual({ lit: 500, sms: 429, email: 377, both: 306, smsOnly: 123, emailOnly: 71, none: 0, total: 5000 })
    ctl.setLit(0, undefined, { instant: true })
    expect(ctl.stats()).toMatchObject({ lit: 0, sms: 0, email: 0, both: 0, none: 0 })
    ctl.setLit(100, undefined, { instant: true }) // nothing lit before: the ratio falls back to the initial 1102/1284 and 968/1284
    expect(ctl.stats()).toMatchObject({ lit: 100, sms: 86, email: 75 })
  })

  it('clamps the count to 0..total and rounds it, and a channel count to 0..count', () => {
    const { ctl } = rig({ total: 1000, lit: 10, sms: 5, email: 5 })
    ctl.setLit(99_999, { sms: 5000, email: -4 }, { instant: true })
    expect(ctl.stats()).toMatchObject({ lit: 1000, sms: 1000, email: 0, both: 0, smsOnly: 1000, emailOnly: 0, none: 0 })
    ctl.setLit(-5, undefined, { instant: true })
    expect(ctl.stats().lit).toBe(0)
    ctl.setLit(Number.NaN, undefined, { instant: true })
    expect(ctl.stats().lit).toBe(0)
    ctl.setLit(10.6, { sms: 3.4, email: 3.6 }, { instant: true })
    expect(ctl.stats()).toMatchObject({ lit: 11, sms: 3, email: 4 })
  })

  it('stats() is a copy', () => {
    const { ctl } = rig()
    ctl.stats().lit = 5
    expect(ctl.stats().lit).toBe(1284)
  })

  it('an instant re-count draws the new picture at once, with each customer\'s channel kept where it was', () => {
    const { ctl, ctx } = rig({ lit: 300, sms: 200, email: 150 })
    ctl.setLit(1000, { sms: 100, email: 200 }, { instant: true })
    expect(ctx.frameCalls).toHaveLength(1000)
    expect(spriteCounts(ctx)).toEqual([100, 200, 0, 700])
  })

  it('under reduced motion a re-count is instant too, and draws without waiting for a frame', () => {
    const { ctl, ctx } = rig({ lit: 300, sms: 200, email: 150 })
    setReduced()
    ctl.setLit(900, { sms: 500, email: 500 })
    expect(ctx.frameCalls).toHaveLength(900)
    expect(spriteCounts(ctx)).toEqual([400, 400, 100, 0])
  })

  it('a re-count ripples outward from the focus: first only the points nearest it, all of them in the end', async () => {
    const { ctl, ctx } = rig({ total: 800, lit: 0, sms: 0, email: 0, drift: false })
    ctl.setLit(400, { sms: 400, email: 0 })
    const alphas: number[] = []
    for (let i = 0; i < 150; i++) {
      await env.clock.frame(16)
      alphas.push(ctx.frameCalls.length)
    }
    expect(alphas[0]).toBeLessThan(400) // not all at once
    expect(alphas.at(-1)).toBe(400)
    expect(alphas).toEqual([...alphas].sort((a, b) => a - b)) // the audience only grows when widened
    expect(new Set(alphas).size).toBeGreaterThan(10) // over many frames, not one jump
  })

  it('matches the approved source through a sequence of re-counts, frame by frame', async () => {
    const opts: ConstellationOptions = { total: 900, lit: 250, sms: 200, email: 120, seed: 424242, drift: true }
    const drive = async (ctl: ConstellationController, clock: FakeFrameClock, snap: () => void) => {
      const steps: Array<() => void> = [
        () => ctl.setLit(600, { sms: 500, email: 300 }),
        () => ctl.setLit(100),
        () => ctl.setLit(700, { sms: 100, email: 100 }, { instant: true }),
        () => ctl.setLit(400, { sms: 400, email: 400 }),
        () => ctl.highlight(3),
        () => ctl.setLit(1e6),
      ]
      for (const step of steps) {
        step()
        for (let i = 0; i < 25; i++) {
          await clock.frame(33)
          snap()
        }
      }
    }
    const typed = await runTrace('port', opts, drive)
    const source = await runTrace('source', opts, drive)
    expect(typed.length).toBe(source.length)
    for (let i = 0; i < typed.length; i++) expect(typed[i], 'snapshot ' + i).toBe(source[i])
  })
})

describe('constellation: the overlap can be told exactly (T15)', () => {
  // 1,000 lit, 900 with SMS and 800 with email: at least 700 have both (900 + 800 - 1,000) and at
  // most 800. 720 is one of the answers in between, which only the CRM can tell.
  it('uses the overlap it is given: smsOnly, emailOnly and none follow from it', () => {
    const { ctl, ctx } = rig({ lit: 1000, sms: 900, email: 800, both: 720 })
    expect(ctl.stats()).toEqual({ lit: 1000, sms: 900, email: 800, both: 720, smsOnly: 180, emailOnly: 80, none: 20, total: 5000 })
    expect(spriteCounts(ctx)).toEqual([180, 80, 720, 20])
  })

  it('setLit takes the overlap in its split, and draws the dots of each category', () => {
    const { ctl, ctx } = rig()
    ctl.setLit(1000, { sms: 900, email: 800, both: 720 }, { instant: true })
    expect(ctl.stats()).toEqual({ lit: 1000, sms: 900, email: 800, both: 720, smsOnly: 180, emailOnly: 80, none: 20, total: 5000 })
    expect(spriteCounts(ctx)).toEqual([180, 80, 720, 20])
  })

  it('without an overlap it is still the lower bound, as before', () => {
    const { ctl, ctx } = rig({ lit: 1000, sms: 900, email: 800 })
    expect(ctl.stats()).toMatchObject({ both: 700, smsOnly: 200, emailOnly: 100, none: 0 })
    expect(spriteCounts(ctx)).toEqual([200, 100, 700, 0])
  })

  it('an overlap that cannot be is held to what the other numbers allow: between 700 and 800 here', () => {
    const { ctl } = rig({ lit: 1000, sms: 900, email: 800 })
    for (const [given, held] of [[5000, 800], [0, 700], [-5, 700], [720.4, 720], [720.6, 721]] as const) {
      ctl.setLit(1000, { sms: 900, email: 800, both: given }, { instant: true })
      expect(ctl.stats().both, `given ${given}`).toBe(held)
    }
    ctl.setLit(1000, { sms: 900, email: 800, both: Number.NaN }, { instant: true })
    expect(ctl.stats().both, 'a number that is not one').toBe(700)
    const s = ctl.stats()
    expect(s.both + s.smsOnly + s.emailOnly + s.none).toBe(s.lit)
  })

  it('every category adds up to the lit points for any overlap, whatever the split', () => {
    const { ctl } = rig({ lit: 10, sms: 5, email: 5 })
    for (const [lit, sms, email, both] of [[100, 60, 70, 40], [100, 0, 0, 10], [7, 7, 7, 3], [1, 1, 0, 1], [0, 0, 0, 0]] as const) {
      ctl.setLit(lit, { sms, email, both }, { instant: true })
      const s = ctl.stats()
      expect([s.both + s.smsOnly + s.emailOnly + s.none, s.smsOnly >= 0, s.emailOnly >= 0, s.none >= 0], `${lit}/${sms}/${email}/${both}`).toEqual([lit, true, true, true])
    }
  })
})

describe('constellation: hover, click and highlight (row 9)', () => {
  /** The pointer position of a drawn point of the last frame. */
  function aim(r: Rig, n = 0) {
    return centre(req(r.ctx.frameCalls[n], 'drawn point ' + n))
  }

  it('hovering a lit point reports {id, sample, channel, x, y}; leaving reports null', () => {
    const r = rig({ samples: 5, drift: false })
    const { x, y } = aim(r, 10)
    move(r.canvas, x, y)
    expect(r.hovers).toHaveLength(1)
    const p = r.hovers[0]!
    expect(p.sample).toBe(p.id % 5)
    expect(['sms', 'email', 'both', 'none']).toContain(p.channel)
    expect(p.x).toBeCloseTo(x, 3)
    expect(p.y).toBeCloseTo(y, 3)
    r.canvas.dispatchEvent(new MouseEvent('pointerleave'))
    expect(r.hovers).toHaveLength(2)
    expect(r.hovers[1]).toBeNull()
  })

  it('does not repeat the same hover, and reports empty space as null', () => {
    const r = rig({ drift: false })
    const { x, y } = aim(r, 3)
    move(r.canvas, x, y)
    move(r.canvas, x + 0.2, y)
    expect(r.hovers).toHaveLength(1)
    move(r.canvas, 1, 1) // a corner, far from every lit point
    expect(r.hovers).toHaveLength(2)
    expect(r.hovers[1]).toBeNull()
  })

  it('picks the nearest lit point within 14 px of the pointer, and nothing beyond', () => {
    const r = rig({ total: 400, lit: 6, sms: 6, email: 0, drift: false })
    const centres = r.ctx.frameCalls.map(centre)
    // A point with no neighbour within 60 px, so the only candidate is itself.
    const alone = centres.find((c, i) => centres.every((o, k) => k === i || Math.hypot(o.x - c.x, o.y - c.y) > 60))
    const { x, y } = req(alone, 'an isolated lit point')
    move(r.canvas, x + 13.5, y)
    expect(r.hovers.at(-1)).not.toBeNull()
    expect(req(r.hovers.at(-1), 'a hover').x).toBeCloseTo(x, 3)
    move(r.canvas, x + 14.5, y)
    expect(r.hovers.at(-1)).toBeNull()
  })

  it('names the channel of the point that is hovered', () => {
    const r = rig({ lit: 1000, sms: 100, email: 200, drift: false })
    const seen = new Set<string>()
    for (const sprite of [0, 1, 3]) {
      const call = req(r.ctx.frameCalls.find((c) => c.sprite === sprite), 'a point of sprite ' + sprite)
      const { x, y } = centre(call)
      move(r.canvas, x, y)
      seen.add(req(r.hovers.at(-1), 'a hover').channel)
    }
    expect([...seen].sort()).toEqual(['email', 'none', 'sms'])
  })

  it('click on a lit point calls onClick with the same info; a click on nothing does not', () => {
    const r = rig({ drift: false })
    const { x, y } = aim(r, 20)
    r.canvas.dispatchEvent(new MouseEvent('click', { clientX: x, clientY: y, bubbles: true }))
    expect(r.clicks).toHaveLength(1)
    expect(r.clicks[0]!.x).toBeCloseTo(x, 3)
    r.canvas.dispatchEvent(new MouseEvent('click', { clientX: 1, clientY: 1, bubbles: true }))
    expect(r.clicks).toHaveLength(1)
  })

  it('onHover and onClick add handlers, and chain', () => {
    const r = rig({ drift: false })
    const hover = vi.fn()
    const click = vi.fn()
    expect(r.ctl.onHover(hover).onClick(click)).toBe(r.ctl)
    const { x, y } = aim(r, 5)
    move(r.canvas, x, y)
    r.canvas.dispatchEvent(new MouseEvent('click', { clientX: x, clientY: y, bubbles: true }))
    expect(hover).toHaveBeenCalledTimes(1)
    expect(click).toHaveBeenCalledTimes(1)
    expect(r.hovers).toHaveLength(1) // the options' handler heard it too
  })

  it('maps the pointer through the canvas\'s on-screen size', () => {
    const r = rig({ drift: false })
    r.canvas.getBoundingClientRect = () => ({ left: 100, top: 50, width: W / 2, height: H / 2, right: 100 + W / 2, bottom: 50 + H / 2, x: 100, y: 50, toJSON: () => ({}) })
    const { x, y } = aim(r, 5)
    move(r.canvas, 100 + x / 2, 50 + y / 2)
    expect(r.hovers).toHaveLength(1)
    expect(r.hovers[0]!.x).toBeCloseTo(x, 3)
  })

  it('highlight(id) rings one customer, as if hovered, and highlight(null) clears it', async () => {
    const r = rig({ drift: false })
    const { x, y } = aim(r, 7)
    move(r.canvas, x, y)
    const id = req(r.hovers[0], 'a hover').id
    r.canvas.dispatchEvent(new MouseEvent('pointerleave'))
    await env.clock.frame(16)
    expect(r.ctx.arcs.filter((a) => a.strokeStyle === '#0F2530')).toHaveLength(0)

    expect(r.ctl.highlight(id)).toBe(r.ctl)
    await env.clock.frame(16)
    const rings = r.ctx.arcs.filter((a) => a.strokeStyle === '#0F2530')
    expect(rings).toHaveLength(1)
    expect(rings[0]!.x).toBeCloseTo(x, 3)
    expect(rings[0]!.y).toBeCloseTo(y, 3)

    r.ctl.highlight(null)
    await env.clock.frame(16)
    expect(r.ctx.arcs.filter((a) => a.strokeStyle === '#0F2530')).toHaveLength(0)
  })

  it('does not ring a customer who is not lit', async () => {
    const r = rig({ total: 1000, lit: 10, sms: 10, email: 10, drift: false })
    // Which ids are lit is private: hovering each drawn point tells us.
    const lit = new Set<number>()
    for (const call of r.ctx.frameCalls) {
      const { x, y } = centre(call)
      move(r.canvas, x, y)
      lit.add(req(r.hovers.at(-1), 'a hover').id)
    }
    expect(lit.size).toBeGreaterThan(5)
    const dark = [...Array(1000).keys()].find((id) => !lit.has(id))!
    const rings = () => r.ctx.arcs.filter((a) => a.strokeStyle === '#0F2530').length

    r.ctl.highlight(dark)
    await env.clock.frame(16)
    expect(rings()).toBe(0)
    r.ctl.highlight([...lit][0]!)
    await env.clock.frame(16)
    expect(rings()).toBe(1)
  })
})

describe('constellation: the frame loop (row 9)', () => {
  it('sways while it is on screen, and draws a new frame each time', async () => {
    const r = rig()
    const first = r.ctx.frameCalls.map(key)
    await env.clock.advance(500)
    expect(r.ctx.clears).toBeGreaterThan(10)
    expect(r.ctx.frameCalls.map(key)).not.toEqual(first)
  })

  it('with drift off and nothing animating it draws once more and stops', async () => {
    const r = rig({ drift: false })
    const before = r.ctx.clears
    await env.clock.frame(16)
    expect(r.ctx.clears).toBe(before + 1)
    expect(env.clock.pending).toBe(0)
  })

  it('under reduced motion it never sways: the picture is the same at any time', async () => {
    setReduced()
    const r = rig()
    const first = r.ctx.frameCalls.map(key)
    expect(first.length).toBe(1284)
    await env.clock.advance(2000)
    expect(env.clock.pending).toBe(0)
    r.ctl.redraw()
    await env.clock.advance(500)
    expect(r.ctx.frameCalls.map(key)).toEqual(first)
  })

  it('stops requesting frames once a re-count has finished', async () => {
    const r = rig({ total: 600, lit: 100, sms: 100, email: 100, drift: false })
    r.ctl.setLit(300, { sms: 300, email: 0 })
    await env.clock.advance(4000)
    expect(env.clock.pending).toBe(0)
    expect(r.ctx.frameCalls).toHaveLength(300)
  })

  it('pauses off screen and resumes when it is visible again', async () => {
    const callbacks: Array<(entries: Array<{ isIntersecting: boolean }>) => void> = []
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        observe = vi.fn()
        disconnect = vi.fn()
        constructor(cb: (entries: Array<{ isIntersecting: boolean }>) => void) {
          callbacks.push(cb)
        }
      },
    )
    const r = rig()
    await env.clock.advance(100)
    expect(env.clock.pending).toBe(1)
    callbacks[0]!([{ isIntersecting: false }])
    expect(env.clock.pending).toBe(0)
    const n = r.ctx.clears
    await env.clock.advance(500)
    expect(r.ctx.clears).toBe(n)
    callbacks[0]!([{ isIntersecting: true }])
    expect(env.clock.pending).toBe(1)
    await env.clock.advance(100)
    expect(r.ctx.clears).toBeGreaterThan(n)
  })

  it('pauses in a hidden tab and resumes when the tab is shown', async () => {
    const r = rig()
    await env.clock.advance(100)
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true })
    document.dispatchEvent(new Event('visibilitychange'))
    expect(env.clock.pending).toBe(0)
    const n = r.ctx.clears
    await env.clock.advance(300)
    expect(r.ctx.clears).toBe(n)
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => false })
    document.dispatchEvent(new Event('visibilitychange'))
    await env.clock.advance(100)
    expect(r.ctx.clears).toBeGreaterThan(n)
  })

  it('caps the pixel ratio at 2 and sizes the canvas to it', () => {
    vi.stubGlobal('devicePixelRatio', 3)
    const r = rig()
    expect(r.canvas.width).toBe(W * 2)
    expect(r.canvas.height).toBe(H * 2)
    vi.stubGlobal('devicePixelRatio', 1)
    const s = rig()
    expect(s.canvas.width).toBe(W)
  })

  it('a canvas with no size draws nothing and asks for no frames, until it is measured again', async () => {
    const r = rig({}, [0, 0])
    expect(r.ctx.clears).toBe(0)
    expect(env.clock.pending).toBe(0)
    layout(r.canvas, { clientWidth: W, clientHeight: H })
    r.ctl.redraw()
    expect(r.ctx.frameCalls).toHaveLength(1284)
  })

  it('redraw() re-measures: a resized canvas is drawn at its new size', () => {
    const r = rig({ drift: false })
    const before = r.ctx.frameCalls.map(key)
    layout(r.canvas, { clientWidth: 400, clientHeight: 250 })
    expect(r.ctl.redraw()).toBe(r.ctl)
    expect(r.ctx.frameCalls.map(key)).not.toEqual(before)
    expect(r.canvas.width).toBe(400)
  })

  it('draws again when the canvas is resized (ResizeObserver)', async () => {
    let resized: () => void = () => {}
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe = vi.fn()
        disconnect = vi.fn()
        constructor(cb: () => void) {
          resized = cb
        }
      },
    )
    const r = rig({ drift: false })
    expect(r.canvas.width).toBe(W)
    layout(r.canvas, { clientWidth: 320, clientHeight: 200 })
    resized()
    expect(r.canvas.width).toBe(320)
    expect(r.ctx.frameCalls).toHaveLength(1284) // and drawn again
  })

  it('wakes up when the reduced-motion preference changes', async () => {
    let reducedNow = true
    let change: () => void = () => {}
    vi.stubGlobal('matchMedia', () => ({
      get matches() {
        return reducedNow
      },
      addEventListener: (_type: string, fn: () => void) => (change = fn),
      removeEventListener: vi.fn(),
    }))
    const r = rig()
    await env.clock.advance(200)
    expect(env.clock.pending).toBe(0) // reduced: no sway, so no loop
    reducedNow = false
    change()
    expect(env.clock.pending).toBe(1)
    await env.clock.advance(200)
    expect(r.ctx.clears).toBeGreaterThan(5)
  })
})

describe('constellation: destroy removes every listener (row 9)', () => {
  interface Calls {
    mock: { calls: unknown[][] }
  }

  /** Every (type, listener) added to a target must be removed from it. */
  function expectBalanced(add: Calls, remove: Calls, what: string) {
    const added = add.mock.calls.map((c) => [c[0], c[1]])
    const removed = remove.mock.calls.map((c) => [c[0], c[1]])
    expect(added.length, what + ' listeners added').toBeGreaterThan(0)
    for (const a of added) expect(removed, `${what}: ${String(a[0])} listener removed`).toContainEqual(a)
  }

  it('takes off the canvas\'s pointer and click listeners, the document\'s visibility listener, and the media query\'s', async () => {
    const mq = { matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() }
    vi.stubGlobal('matchMedia', () => mq)
    const { canvas, rec } = makeCanvas()
    const canvasAdd = vi.spyOn(canvas, 'addEventListener')
    const canvasRemove = vi.spyOn(canvas, 'removeEventListener')
    const docAdd = vi.spyOn(document, 'addEventListener')
    const docRemove = vi.spyOn(document, 'removeEventListener')
    const ctl = rec.within(() => constellation(canvas))
    expect(canvasAdd.mock.calls.map((c) => c[0]).sort()).toEqual(['click', 'pointerleave', 'pointermove'])
    ctl.destroy()
    expectBalanced(canvasAdd, canvasRemove, 'canvas')
    expectBalanced(docAdd, docRemove, 'document')
    expect(mq.addEventListener).toHaveBeenCalledTimes(1)
    expect(mq.removeEventListener).toHaveBeenCalledWith('change', mq.addEventListener.mock.calls[0]![1])
  })

  it('disconnects its observers', () => {
    const made: Array<{ disconnect: ReturnType<typeof vi.fn> }> = []
    for (const kind of ['IntersectionObserver', 'ResizeObserver']) {
      vi.stubGlobal(
        kind,
        class {
          observe = vi.fn()
          disconnect = vi.fn()
          constructor() {
            made.push(this)
          }
        },
      )
    }
    const r = rig()
    expect(made).toHaveLength(2)
    r.ctl.destroy()
    made.forEach((o) => expect(o.disconnect).toHaveBeenCalledTimes(1))
  })

  it('without a ResizeObserver it listens to the window and takes that off too', () => {
    const add = vi.spyOn(window, 'addEventListener')
    const remove = vi.spyOn(window, 'removeEventListener')
    const r = rig()
    expect(add.mock.calls.some((c) => c[0] === 'resize')).toBe(true)
    r.ctl.destroy()
    expectBalanced(add, remove, 'window')
  })

  it('stops drawing and stops hearing the pointer', async () => {
    const r = rig()
    await env.clock.advance(100)
    const { x, y } = centre(req(r.ctx.frameCalls[3], 'a drawn point'))
    r.ctl.destroy()
    expect(env.clock.pending).toBe(0)
    const n = r.ctx.clears
    await env.clock.advance(500)
    expect(r.ctx.clears).toBe(n)
    r.canvas.dispatchEvent(new MouseEvent('pointermove', { clientX: x, clientY: y }))
    r.canvas.dispatchEvent(new MouseEvent('click', { clientX: x, clientY: y }))
    expect(r.hovers).toEqual([])
    expect(r.clicks).toEqual([])
  })
})

async function runTrace(
  which: 'port' | 'source',
  opts: ConstellationOptions,
  drive: (ctl: ConstellationController, clock: FakeFrameClock, snap: () => void) => Promise<void>,
): Promise<string[]> {
  const clock = new FakeFrameClock()
  clock.t = 1000
  const { canvas, rec, ctx } = makeCanvas()
  const api = which === 'port' ? port : loadReference(referenceRoot(clock))
  if (which === 'port') setFrameClock(clock)
  const out: string[] = []
  const snap = () => out.push(JSON.stringify([ctx.clears, ctx.frameCalls.map(key), ctx.arcs.map((a) => [a.x, a.y, a.r])]))
  const ctl = rec.within(() => api.constellation(canvas, opts))
  snap()
  try {
    await drive(ctl, clock, snap)
  } finally {
    ctl.destroy()
    setFrameClock(null)
  }
  return out
}
