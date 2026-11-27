// A stand-in for the three module: just the classes the audience scene constructs, recording what
// it made and disposed. jsdom has no WebGL, and a test must not need a GPU to know the scene
// releases everything it took.
import { vi } from 'vitest'
import type { ThreeLike } from '@/landing/scene'

export interface FakeThreeLog {
  renderers: FakeRenderer[]
  geometries: FakeGeometry[]
  materials: FakeMaterial[]
  points: FakePoints[]
  groups: FakeGroup[]
  cameras: FakeCamera[]
}

class Vec {
  x = 0
  y = 0
  z = 0
  set(x: number, y: number, z: number): this {
    this.x = x
    this.y = y
    this.z = z
    return this
  }
  setScalar(v: number): this {
    return this.set(v, v, v)
  }
}

export class FakeAttribute {
  needsUpdate = false
  usage = 0
  constructor(
    readonly array: Float32Array,
    readonly itemSize: number,
  ) {}
  setUsage(u: number): this {
    this.usage = u
    return this
  }
}

export class FakeGeometry {
  attributes = new Map<string, FakeAttribute>()
  drawRange = { start: 0, count: Infinity }
  disposed = 0
  setAttribute(name: string, a: FakeAttribute): this {
    this.attributes.set(name, a)
    return this
  }
  setDrawRange(start: number, count: number): this {
    this.drawRange = { start, count }
    return this
  }
  dispose(): void {
    this.disposed++
  }
}

export class FakeMaterial {
  disposed = 0
  uniforms: Record<string, { value: unknown }>
  constructor(readonly params: { uniforms: Record<string, { value: unknown }>; vertexShader: string; fragmentShader: string }) {
    this.uniforms = params.uniforms
  }
  dispose(): void {
    this.disposed++
  }
}

export class FakePoints {
  frustumCulled = true
  constructor(
    readonly geometry: FakeGeometry,
    readonly material: FakeMaterial,
  ) {}
}

export class FakeGroup {
  position = new Vec()
  rotation = new Vec()
  scale = new Vec()
  children: unknown[] = []
  add(...o: unknown[]): this {
    this.children.push(...o)
    return this
  }
}

export class FakeCamera {
  position = new Vec()
  aspect: number
  updates = 0
  constructor(
    readonly fov: number,
    aspect: number,
  ) {
    this.aspect = aspect
  }
  updateProjectionMatrix(): void {
    this.updates++
  }
  lookAt(): void {}
}

export class FakeScene {
  children: unknown[] = []
  add(...o: unknown[]): this {
    this.children.push(...o)
    return this
  }
}

export class FakeRenderer {
  pixelRatio = 0
  size = { width: 0, height: 0 }
  renders = 0
  disposed = 0
  contextLost = 0
  clear: { color: number; alpha: number } | null = null
  constructor(readonly params: { canvas: HTMLCanvasElement } & Record<string, unknown>) {}
  setPixelRatio(v: number): void {
    this.pixelRatio = v
  }
  setSize(width: number, height: number): void {
    this.size = { width, height }
  }
  setClearColor(color: number, alpha: number): void {
    this.clear = { color, alpha }
  }
  render(): void {
    this.renders++
  }
  dispose(): void {
    this.disposed++
  }
  forceContextLoss(): void {
    this.contextLost++
  }
}

export function fakeThree(options: { rendererThrows?: boolean } = {}): { three: ThreeLike; log: FakeThreeLog } {
  const log: FakeThreeLog = { renderers: [], geometries: [], materials: [], points: [], groups: [], cameras: [] }
  const three = {
    WebGLRenderer: class extends FakeRenderer {
      constructor(params: { canvas: HTMLCanvasElement } & Record<string, unknown>) {
        super(params)
        if (options.rendererThrows) throw new Error('Error creating WebGL context.')
        log.renderers.push(this)
      }
    },
    Scene: FakeScene,
    Group: class extends FakeGroup {
      constructor() {
        super()
        log.groups.push(this)
      }
    },
    PerspectiveCamera: class extends FakeCamera {
      constructor(fov: number, aspect: number) {
        super(fov, aspect)
        log.cameras.push(this)
      }
    },
    BufferGeometry: class extends FakeGeometry {
      constructor() {
        super()
        log.geometries.push(this)
      }
    },
    BufferAttribute: FakeAttribute,
    ShaderMaterial: class extends FakeMaterial {
      constructor(params: ConstructorParameters<typeof FakeMaterial>[0]) {
        super(params)
        log.materials.push(this)
      }
    },
    Points: class extends FakePoints {
      constructor(g: FakeGeometry, m: FakeMaterial) {
        super(g, m)
        log.points.push(this)
      }
    },
    DynamicDrawUsage: 35048,
  }
  return { three: three as unknown as ThreeLike, log }
}

export interface FakeObserver {
  observed: Element[]
  disconnected: boolean
  /** Reports what it observes as on screen (IntersectionObserver), or not: all of it, or only what matches `selector`. */
  show(on: boolean, selector?: string): void
  /** Reports a new size (ResizeObserver). */
  resize(): void
}

function observerClass(): { Class: new (cb: (entries: Array<{ isIntersecting: boolean; target: Element }>) => void) => FakeObserver; all: FakeObserver[] } {
  const all: FakeObserver[] = []
  class Obs implements FakeObserver {
    observed: Element[] = []
    disconnected = false
    constructor(readonly callback: (entries: Array<{ isIntersecting: boolean; target: Element }>) => void) {
      all.push(this)
    }
    observe(el: Element): void {
      this.observed.push(el)
    }
    unobserve(): void {}
    disconnect(): void {
      this.disconnected = true
    }
    takeRecords(): [] {
      return []
    }
    show(on: boolean, selector?: string): void {
      this.callback(this.observed.filter((el) => !selector || el.matches(selector)).map((target) => ({ isIntersecting: on, target })))
    }
    resize(): void {
      this.callback(this.observed.map((target) => ({ isIntersecting: true, target })))
    }
  }
  return { Class: Obs, all }
}

/** Replaces IntersectionObserver and ResizeObserver (jsdom has neither) with ones a test fires by hand; vitest restores the globals. */
export function stubObservers(): { intersection: FakeObserver[]; resize: FakeObserver[] } {
  const io = observerClass()
  const ro = observerClass()
  vi.stubGlobal('IntersectionObserver', io.Class)
  vi.stubGlobal('ResizeObserver', ro.Class)
  return { intersection: io.all, resize: ro.all }
}
