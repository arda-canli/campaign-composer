// FE8 rows 2 and 3: the field the audience is drawn on. It does nothing until the audience section
// is near; then it checks for WebGL, fetches three.js, and builds the scene. At each step that can
// fail (no WebGL, the chunk does not load, the context cannot be made) it says so and the page
// shows the 2D constellation instead. It releases the scene when it goes.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { EXAMPLE } from './example'
import AudienceField from './AudienceField.vue'
import { defaultSeams, LANDING_SEAMS, type LandingSeams } from './seams'
import { buildCloud, CLASS } from './points'
import { createAudienceScene, type SceneInput } from './scene'
import { useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import { fakeThree, stubObservers, type FakeThreeLog } from '@/test/three'

const env = useFrameClock()
const mountDs = useMounts()
let observers: ReturnType<typeof stubObservers>

beforeEach(() => {
  observers = stubObservers()
  // jsdom lays nothing out: every canvas gets the size a stage would.
  vi.spyOn(HTMLCanvasElement.prototype, 'clientWidth', 'get').mockReturnValue(1440)
  vi.spyOn(HTMLCanvasElement.prototype, 'clientHeight', 'get').mockReturnValue(900)
})

interface Setup {
  seams: LandingSeams
  log: FakeThreeLog
  loads: () => number
  probes: () => number
  release: () => void
}

/** Seams that fetch a fake three, a controlled moment later. */
function setup(over: Partial<LandingSeams> = {}): Setup {
  const f = fakeThree()
  let resolve: () => void = () => {}
  const ready = new Promise<void>((r) => (resolve = r))
  const loadScene = vi.fn(async () => {
    await ready
    return { three: f.three, createAudienceScene, buildCloud }
  })
  const hasWebGL = vi.fn(() => true)
  return { seams: { ...defaultSeams, hasWebGL, loadScene, ...over }, log: f.log, loads: () => loadScene.mock.calls.length, probes: () => hasWebGL.mock.calls.length, release: resolve }
}

function field(s: Setup, props: { load: boolean }) {
  return mountDs(AudienceField, { props, global: { provide: { [LANDING_SEAMS as symbol]: s.seams } } })
}
type Field = ReturnType<typeof field>
const setInput = (w: Field, input: Partial<SceneInput>) => (w.vm as unknown as { setInput(i: Partial<SceneInput>): void }).setInput(input)

const statuses = (w: ReturnType<typeof field>) => (w.emitted('status') ?? []).map((e) => [(e as unknown[])[0], (e as unknown[])[1]])
const flush = async () => {
  for (let i = 0; i < 10; i++) await nextTick()
  await env.clock.frame(0)
}

describe('before the audience section is near', () => {
  it('does nothing: no WebGL probe, no fetch of three, no scene, no frame', async () => {
    const s = setup()
    const w = field(s, { load: false })
    await flush()
    expect(s.probes()).toBe(0)
    expect(s.loads()).toBe(0)
    expect(s.log.renderers).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
    expect(w.find('canvas').exists()).toBe(true)
  })

  it('has a decorative canvas: hidden from assistive technology', () => {
    const w = field(setup(), { load: false })
    expect(w.get('canvas').attributes('aria-hidden')).toBe('true')
  })
})

describe('when it is near', () => {
  it('asks for WebGL, then fetches three once, then builds the scene on its canvas and reports ready', async () => {
    const s = setup()
    const w = field(s, { load: true })
    await nextTick()
    expect(s.probes()).toBe(1)
    expect(s.loads()).toBe(1)
    expect(statuses(w)).toEqual([['loading', undefined]])
    expect(s.log.renderers).toHaveLength(0)
    s.release()
    await flush()
    expect(s.log.renderers).toHaveLength(1)
    expect(s.log.renderers[0]!.params.canvas).toBe(w.get('canvas').element)
    expect(statuses(w)).toEqual([['loading', undefined], ['ready', undefined]])
    expect(w.get('canvas').classes()).toContain('is-ready')
  })

  it('goes on to draw: a frame is waiting once the scene is up', async () => {
    const s = setup()
    field(s, { load: true })
    s.release()
    await flush()
    expect(env.clock.pending).toBe(1)
  })

  it('fetches only once, however often the trigger flips', async () => {
    const s = setup()
    const w = field(s, { load: true })
    s.release()
    await flush()
    await w.setProps({ load: false })
    await w.setProps({ load: true })
    await flush()
    expect(s.loads()).toBe(1)
    expect(s.log.renderers).toHaveLength(1)
  })

  it('lights what the story says, through the scene: what was said while it loaded is shown when it is ready, and later input follows', async () => {
    const s = setup()
    const w = field(s, { load: true })
    setInput(w, { lit: 2300, coloured: false })
    s.release()
    await flush()
    await env.clock.advance(3000)
    const classes = s.log.geometries[0]!.attributes.get('aClass')!.array
    expect(Array.from(classes).filter((c) => c === CLASS.lit)).toHaveLength(2300)
    setInput(w, { lit: EXAMPLE.audience.people, coloured: true })
    await env.clock.advance(3000)
    expect(Array.from(classes).filter((c) => c === CLASS.both)).toHaveLength(EXAMPLE.audience.both)
  })

  it('input said before the scene exists is not lost, and input after dispose is ignored', async () => {
    const s = setup()
    const w = field(s, { load: false })
    setInput(w, { lit: 500 })
    await w.setProps({ load: true })
    s.release()
    await flush()
    await env.clock.advance(3000)
    expect(Array.from(s.log.geometries[0]!.attributes.get('aClass')!.array).filter((c) => c === CLASS.lit)).toHaveLength(500)
    w.unmount()
    expect(() => setInput(w, { lit: 1 })).not.toThrow()
  })
})

describe('when it cannot draw, it says so and the page shows the 2D constellation (row 3)', () => {
  it('no WebGL: reports it, and never fetches three (a visitor who cannot draw it does not download it)', async () => {
    const s = setup({ hasWebGL: () => false })
    const w = field(s, { load: true })
    await flush()
    expect(s.loads()).toBe(0)
    expect(statuses(w)).toEqual([['fallback', 'no-webgl']])
    expect(w.find('canvas').exists()).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('the three chunk fails to load: reports it, without an unhandled rejection, and shows no broken canvas', async () => {
    const s = setup({ loadScene: () => Promise.reject(new Error('Failed to fetch dynamically imported module')) })
    const w = field(s, { load: true })
    await flush()
    expect(statuses(w)).toEqual([['loading', undefined], ['fallback', 'import']])
    expect(w.find('canvas').exists()).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('the context cannot be made even though the probe said it could: reports it, and nothing is left behind', async () => {
    const f = fakeThree({ rendererThrows: true })
    const s = setup({ loadScene: async () => ({ three: f.three, createAudienceScene, buildCloud }) })
    const w = field(s, { load: true })
    await flush()
    expect(statuses(w)).toEqual([['loading', undefined], ['fallback', 'context']])
    expect(f.log.geometries).toHaveLength(0)
    expect(observers.intersection).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
  })
})

describe('when it goes', () => {
  it('releases the scene: geometries, material and renderer disposed, observers disconnected, no frame left', async () => {
    const s = setup()
    const w = field(s, { load: true })
    s.release()
    await flush()
    w.unmount()
    for (const g of s.log.geometries) expect(g.disposed).toBe(1)
    expect(s.log.materials[0]!.disposed).toBe(1)
    expect(s.log.renderers[0]!.disposed).toBe(1)
    expect(env.clock.pending).toBe(0)
    expect(observers.intersection.every((o) => o.disconnected)).toBe(true)
  })

  it('if it goes while the chunk is failing to load, it reports nothing to a page that has gone', async () => {
    let fail: (e: Error) => void = () => {}
    const s = setup({ loadScene: () => new Promise((_, reject) => (fail = reject)) })
    const heard: unknown[][] = []
    const w = mountDs(AudienceField, { props: { load: true, onStatus: (...args: unknown[]) => heard.push(args) }, global: { provide: { [LANDING_SEAMS as symbol]: s.seams } } })
    await nextTick()
    w.unmount()
    fail(new Error('Failed to fetch dynamically imported module'))
    await flush()
    expect(heard).toEqual([['loading', undefined]])
  })

  it('if it goes while three is still loading, the late module is ignored: no scene is built for a page that has gone', async () => {
    const s = setup()
    const w = field(s, { load: true })
    await nextTick()
    w.unmount()
    s.release()
    await flush()
    expect(s.log.renderers).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
  })
})
