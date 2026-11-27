// FE8 row 2: the three.js scene's lifecycle. It draws only while it can be seen (on screen and
// the tab visible) and holds no animation frame otherwise; it caps the pixel ratio at 2; it
// follows the story (where the disc sits, which points are lit, in which colour); and everything
// it took from three (geometries, material, renderer, observers, listeners) is released on dispose.
// three is a recording stand-in (src/test/three.ts); one test at the end builds the scene against
// the real module, so a wrong class name or call there fails here and not in a visitor's browser.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { EXAMPLE } from './example'
import { buildCloud, CLASS, sendRanks } from './points'
import { createAudienceScene, type AudienceScene } from './scene'
import { DISTANCE, FOV, placementAt, worldFor } from './stage'
import { layout } from '@/test/motionDom'
import { useFrameClock } from '@/test/motionEnv'
import { useVisibility } from '@/test/visibility'
import { fakeThree, stubObservers, type FakeGeometry, type FakeGroup, type FakeRenderer, type FakeThreeLog } from '@/test/three'

const env = useFrameClock()
const tab = useVisibility()
const cloud = buildCloud()
const { audience: a } = EXAMPLE

let log: FakeThreeLog
let observers: ReturnType<typeof stubObservers>
let canvas: HTMLCanvasElement
let scene: AudienceScene | null = null

function make(input?: Parameters<AudienceScene['setInput']>[0]): AudienceScene {
  const f = fakeThree()
  log = f.log
  scene = createAudienceScene({ three: f.three, canvas, cloud })
  if (input) scene.setInput(input)
  return scene
}

beforeEach(() => {
  observers = stubObservers()
  canvas = document.createElement('canvas')
  layout(canvas, { clientWidth: 1440, clientHeight: 900 })
  document.body.appendChild(canvas)
})
afterEach(() => {
  scene?.dispose()
  scene = null
})

// The scene builds the cloud's geometry first, then the ring around the audience, then the rim.
const cloudGeometry = (): FakeGeometry => log.geometries[0]!
const classes = (g: FakeGeometry) => g.attributes.get('aClass')!.array
const counts = (g: FakeGeometry) => {
  const out: Record<number, number> = {}
  for (const c of classes(g)) out[c] = (out[c] ?? 0) + 1
  return out
}
const renderer = (): FakeRenderer => log.renderers[0]!
const root = (): FakeGroup => log.groups[0]!
/** Runs the frame clock long enough for every transition of the scene to finish. */
const settle = () => env.clock.advance(3000)

describe('what it builds', () => {
  it('draws on the canvas it was given, transparent so the daylight sky shows through, with the cloud as one points object of 5,000', () => {
    make()
    expect(log.renderers).toHaveLength(1)
    expect(renderer().params.canvas).toBe(canvas)
    expect(renderer().params.alpha).toBe(true)
    expect(renderer().clear).toEqual({ color: 0xffffff, alpha: 0 })
    expect(cloudGeometry().attributes.get('position')!.array).toHaveLength(3 * EXAMPLE.population)
    expect(classes(cloudGeometry())).toHaveLength(EXAMPLE.population)
  })

  it('sizes the renderer to the canvas box and the camera to its shape', () => {
    make()
    expect(renderer().size).toEqual({ width: 1440, height: 900 })
    expect(log.cameras[0]!.aspect).toBeCloseTo(1.6, 8)
    expect(log.cameras[0]!.fov).toBe(FOV)
    expect(log.cameras[0]!.position.z).toBe(DISTANCE)
  })

  it('starts with nothing lit: the whole customer base is dim ground', () => {
    make()
    expect(counts(cloudGeometry())).toEqual({ [CLASS.ground]: EXAMPLE.population })
  })

  it('shares one material between everything it draws, so there is one to release', () => {
    make()
    expect(log.materials).toHaveLength(1)
    for (const p of log.points) expect(p.material).toBe(log.materials[0])
  })
})

describe('pixel ratio is capped at 2', () => {
  it.each([
    [1, 1],
    [1.5, 1.5],
    [2, 2],
    [3, 2],
    [4.5, 2],
  ])('a screen at %s draws at %s', (dpr, expected) => {
    vi.stubGlobal('devicePixelRatio', dpr)
    make()
    expect(renderer().pixelRatio).toBe(expected)
  })
})

describe('it draws only while it can be seen', () => {
  it('draws a frame while the canvas is on screen and the tab is visible', async () => {
    make()
    expect(scene!.running).toBe(true)
    expect(env.clock.pending).toBe(1)
    await env.clock.advance(100)
    expect(renderer().renders).toBeGreaterThan(3)
  })

  it('stops completely when the canvas leaves the screen: no frame requested, nothing drawn', async () => {
    make()
    await env.clock.advance(50)
    observers.intersection[0]!.show(false)
    expect(scene!.running).toBe(false)
    expect(env.clock.pending).toBe(0)
    const drawn = renderer().renders
    await env.clock.advance(500)
    expect(renderer().renders).toBe(drawn)
  })

  it('starts again, and draws at once, when it comes back on screen', async () => {
    make()
    observers.intersection[0]!.show(false)
    const drawn = renderer().renders
    observers.intersection[0]!.show(true)
    expect(scene!.running).toBe(true)
    expect(env.clock.pending).toBe(1)
    await env.clock.advance(32)
    expect(renderer().renders).toBeGreaterThan(drawn)
  })

  it('stops when the tab is hidden and starts when it is shown again', async () => {
    make()
    tab.set('hidden')
    expect(scene!.running).toBe(false)
    expect(env.clock.pending).toBe(0)
    tab.set('visible')
    expect(scene!.running).toBe(true)
    expect(env.clock.pending).toBe(1)
  })

  it('needs both: back on screen in a hidden tab draws nothing, and showing the tab while off screen draws nothing', () => {
    make()
    tab.set('hidden')
    observers.intersection[0]!.show(false)
    observers.intersection[0]!.show(true)
    expect(env.clock.pending).toBe(0)
    tab.set('visible')
    expect(env.clock.pending).toBe(1)
    observers.intersection[0]!.show(false)
    tab.set('hidden')
    tab.set('visible')
    expect(env.clock.pending).toBe(0)
  })

  it('never has more than one frame waiting, however many times visibility flips', () => {
    make()
    for (let i = 0; i < 5; i++) {
      observers.intersection[0]!.show(true)
      tab.set('visible')
    }
    expect(env.clock.pending).toBe(1)
  })
})

describe('it follows the story', () => {
  it('puts the disc where the story is: right of centre for the audience scene, low for the hero', async () => {
    make({ S: 0 })
    await env.clock.advance(32)
    const hero = { x: root().position.x, y: root().position.y, s: root().scale.x }
    expect(hero.x).toBeCloseTo(worldFor(placementAt(0), 1.6).x, 5)
    scene!.setInput({ S: 1.2 })
    await env.clock.advance(32)
    const w = worldFor(placementAt(1.2), 1.6)
    expect(root().position.x).toBeCloseTo(w.x, 5)
    expect(root().position.y).toBeCloseTo(w.y, 5)
    expect(root().scale.x).toBeCloseTo(w.scale, 5)
    expect(root().position.x).toBeGreaterThan(hero.x)
    expect(root().scale.x).toBeLessThan(hero.s)
  })

  it('turns a little with the scroll (the parallax) besides its own slow sway', async () => {
    make({ S: 0 })
    await env.clock.advance(32)
    const before = root().rotation.y
    scene!.setInput({ S: 2 })
    await env.clock.advance(1)
    expect(Math.abs(root().rotation.y - before)).toBeGreaterThan(0.05)
    expect(Math.abs(root().rotation.y - before)).toBeLessThan(0.3)
  })

  it('lights the audience the story says: narrowing in nested steps, each a subset of the one before', async () => {
    make()
    const lit = (g: FakeGeometry) => Array.from(classes(g)).map((c, id) => (c !== CLASS.ground ? id : -1)).filter((id) => id >= 0)
    let before = new Set<number>()
    for (const level of EXAMPLE.levels.slice(0, 4)) {
      scene!.setInput({ lit: level, coloured: false })
      await settle()
      const now = lit(cloudGeometry())
      expect(now).toHaveLength(level)
      if (before.size) for (const id of now) expect(before.has(id)).toBe(true)
      before = new Set(now)
    }
    expect(counts(cloudGeometry())[CLASS.lit]).toBe(EXAMPLE.levels[3])
  })

  it('splits the final audience by channel, exactly the example\'s: 786 both, 316 SMS only, 182 email only', async () => {
    make({ lit: a.people, coloured: true })
    await settle()
    expect(counts(cloudGeometry())).toEqual({ [CLASS.both]: a.both, [CLASS.sms]: a.smsOnly, [CLASS.email]: a.emailOnly, [CLASS.ground]: a.outside })
  })

  it('raises the lit points off the plane, and puts them back when the audience shrinks', async () => {
    make({ lit: 500 })
    await settle()
    const lift = cloudGeometry().attributes.get('aLift')!.array
    expect(Array.from(lift).filter((v) => v > 0.99)).toHaveLength(500)
    scene!.setInput({ lit: 0 })
    await settle()
    expect(Array.from(lift).filter((v) => v > 0.01)).toHaveLength(0)
  })

  it('animates a re-count as a ripple over about a second and a half, then goes quiet (no work for a still scene)', async () => {
    make({ lit: 2300 })
    await env.clock.advance(300)
    const early = Array.from(cloudGeometry().attributes.get('aLift')!.array).filter((v) => v > 0 && v < 1).length
    expect(early).toBeGreaterThan(0)
    // a ripple: the first points to rise are not the last to, so at no moment is everyone moving at once
    expect(early).toBeLessThan(2300)
    await settle()
    expect(Array.from(cloudGeometry().attributes.get('aLift')!.array).filter((v) => v > 0 && v < 1)).toHaveLength(0)
    const attr = cloudGeometry().attributes.get('aLift')!
    attr.needsUpdate = false
    await env.clock.advance(200)
    expect(attr.needsUpdate).toBe(false)
  })

  it('draws the ring around the audience as far as the story says', async () => {
    make()
    const ring = log.geometries[1]!
    scene!.setInput({ ring: 0 })
    await env.clock.advance(32)
    expect(ring.drawRange.count).toBe(0)
    scene!.setInput({ ring: 1 })
    await env.clock.advance(32)
    expect(ring.drawRange.count).toBe(ring.attributes.get('position')!.array.length / 3)
    scene!.setInput({ ring: 0.5 })
    await env.clock.advance(32)
    expect(ring.drawRange.count).toBeCloseTo(ring.attributes.get('position')!.array.length / 6, -1)
  })

  it('flashes the lit points when the stamp lands, and not otherwise', async () => {
    make({ lit: a.people, coloured: true })
    const flash = log.materials[0]!.uniforms.uFlash!
    await env.clock.advance(32)
    expect(flash.value).toBe(0)
    scene!.setInput({ flash: 0.8 })
    await env.clock.advance(32)
    expect(flash.value).toBe(0.8)
  })
})

describe('the send takes the audience out through the gates, channel by channel', () => {
  const gone = (g: FakeGeometry) => Array.from(g.attributes.get('aGone')!.array)

  it('sends nobody before the run starts, and everybody when it is over', async () => {
    make({ lit: a.people, coloured: true, sent: { sms: 0, email: 0 } })
    await settle()
    expect(gone(cloudGeometry()).filter((v) => v > 0)).toHaveLength(0)
    scene!.setInput({ sent: { sms: a.sms, email: a.email } })
    await settle()
    expect(gone(cloudGeometry()).filter((v) => v > 0.99)).toHaveLength(a.people)
  })

  it('a customer on both channels is gone only when both are sent, and shows the channel still to go until then', async () => {
    make({ lit: a.people, coloured: true, sent: { sms: a.sms, email: 0 } })
    await settle()
    const g = cloudGeometry()
    const smsRank = sendRanks(cloud, 'sms')
    let smsOnly = 0
    let bothNowEmail = 0
    for (let id = 0; id < cloud.count; id++) {
      const own = cloud.channel[id]
      if (own === CLASS.sms) {
        expect(gone(g)[id]).toBeCloseTo(1, 5)
        smsOnly++
      }
      if (own === CLASS.both) {
        expect(gone(g)[id]).toBe(0)
        expect(classes(g)[id]).toBe(CLASS.email)
        bothNowEmail++
      }
      if (own === CLASS.email) expect(classes(g)[id]).toBe(CLASS.email)
    }
    expect(smsOnly).toBe(a.smsOnly)
    expect(bothNowEmail).toBe(a.both)
    expect(smsRank.filter((r) => r >= 0)).toHaveLength(a.sms)
  })

  it('leaves from the side facing the gates: the first sent are the ones furthest right', async () => {
    make({ lit: a.people, coloured: true, sent: { sms: 100, email: 0 } })
    await settle()
    const smsRank = sendRanks(cloud, 'sms')
    for (let id = 0; id < cloud.count; id++) {
      if (cloud.channel[id] !== CLASS.sms) continue
      expect(gone(cloudGeometry())[id]! > 0.5).toBe(smsRank[id]! < 100)
    }
  })
})

describe('it releases everything on dispose (no leaked GPU memory, listeners or frames)', () => {
  it('disposes every geometry, the material and the renderer, once each, and gives the GL context back', () => {
    make()
    expect(log.geometries.length).toBeGreaterThanOrEqual(2)
    scene!.dispose()
    for (const g of log.geometries) expect(g.disposed).toBe(1)
    expect(log.materials).toHaveLength(1)
    expect(log.materials[0]!.disposed).toBe(1)
    expect(renderer().disposed).toBe(1)
    expect(renderer().contextLost).toBe(1)
  })

  it('stops the frame loop and disconnects both observers', () => {
    make()
    expect(observers.intersection).toHaveLength(1)
    expect(observers.resize).toHaveLength(1)
    scene!.dispose()
    expect(env.clock.pending).toBe(0)
    expect(observers.intersection[0]!.disconnected).toBe(true)
    expect(observers.resize[0]!.disconnected).toBe(true)
    expect(scene!.running).toBe(false)
  })

  it('stops listening to the tab: showing it again after dispose starts nothing', () => {
    make()
    scene!.dispose()
    tab.set('hidden')
    tab.set('visible')
    expect(env.clock.pending).toBe(0)
  })

  it('removes the listeners it added, the very ones (a listener that outlives the scene keeps it alive)', () => {
    const added: Array<[string, unknown]> = []
    const removed: Array<[string, unknown]> = []
    const add = vi.spyOn(document, 'addEventListener').mockImplementation((type: string, fn: unknown) => void added.push([type, fn]))
    const remove = vi.spyOn(document, 'removeEventListener').mockImplementation((type: string, fn: unknown) => void removed.push([type, fn]))
    make()
    scene!.dispose()
    add.mockRestore()
    remove.mockRestore()
    expect(added.map(([t]) => t)).toContain('visibilitychange')
    for (const a of added) expect(removed, `${a[0]} listener`).toContainEqual(a)
  })

  it('is safe to dispose twice and to feed after (a late input from a screen that is going)', async () => {
    make()
    scene!.dispose()
    scene!.dispose()
    scene!.setInput({ lit: 100 })
    await env.clock.advance(100)
    for (const g of log.geometries) expect(g.disposed).toBe(1)
    expect(renderer().disposed).toBe(1)
    expect(env.clock.pending).toBe(0)
  })

  it('does not leak when the context cannot be made: the renderer is built first, so nothing else exists yet, and the error reaches the caller', () => {
    const f = fakeThree({ rendererThrows: true })
    expect(() => createAudienceScene({ three: f.three, canvas, cloud })).toThrow(/WebGL/)
    expect(f.log.geometries).toHaveLength(0)
    expect(f.log.materials).toHaveLength(0)
    expect(observers.intersection).toHaveLength(0)
    expect(observers.resize).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
  })
})

describe('it follows the stage as it is resized', () => {
  it('resizes the renderer and the camera when the canvas box changes', async () => {
    make()
    layout(canvas, { clientWidth: 800, clientHeight: 1000 })
    observers.resize[0]!.resize()
    await env.clock.advance(32)
    expect(renderer().size).toEqual({ width: 800, height: 1000 })
    expect(log.cameras[0]!.aspect).toBeCloseTo(0.8, 8)
    expect(log.cameras[0]!.updates).toBeGreaterThan(0)
  })

  it('draws nothing into a canvas with no box (display: none), and does not divide by zero', async () => {
    layout(canvas, { clientWidth: 0, clientHeight: 0 })
    make()
    await env.clock.advance(100)
    expect(Number.isFinite(log.cameras[0]!.aspect)).toBe(true)
    expect(renderer().renders).toBe(0)
  })
})

describe('against the real three module', () => {
  it('builds the scene from three\'s own classes (only the GL renderer is replaced): every name and call the scene makes exists', async () => {
    const real = (await import('three')) as unknown as Record<string, unknown>
    const fake = fakeThree()
    const three = { ...real, WebGLRenderer: (fake.three as unknown as Record<string, unknown>).WebGLRenderer } as never
    const s = createAudienceScene({ three, canvas, cloud })
    s.setInput({ S: 1.2, lit: a.people, coloured: true, ring: 0.5, flash: 0.3, sent: { sms: 10, email: 10 } })
    await env.clock.advance(200)
    expect(fake.log.renderers[0]!.renders).toBeGreaterThan(0)
    s.dispose()
    expect(fake.log.renderers[0]!.disposed).toBe(1)
  })
})
