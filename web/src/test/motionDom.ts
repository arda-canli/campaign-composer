// jsdom has no layout, no canvas and no Path2D. These doubles give the motion tests
// just enough of each, and record what the code drew.
import { afterEach, beforeEach, expect, vi } from 'vitest'

/** A value the test needs: fails as an assertion (not as a TypeError further on) when the code under test did not produce it. */
export function req<T>(value: T | null | undefined, what = 'the element'): T {
  expect(value, what + ' exists').toBeDefined()
  expect(value, what + ' exists').not.toBeNull()
  return value as T
}

type Box = Partial<Record<'offsetHeight' | 'offsetTop' | 'offsetWidth' | 'clientWidth' | 'clientHeight', number>>

/** Gives an element the layout numbers jsdom does not compute. */
export function layout<T extends HTMLElement>(el: T, box: Box): T {
  for (const [k, v] of Object.entries(box)) Object.defineProperty(el, k, { value: v, configurable: true })
  return el
}

/** Markup as an element, attached to the document (the tests clean the body up). */
export function html(markup: string): HTMLElement {
  const host = fragment(markup)
  document.body.appendChild(host)
  return host
}

/** Markup as a detached wrapper element: a fresh copy of a fixture for each run. */
export function fragment(markup: string): HTMLElement {
  const host = document.createElement('div')
  host.innerHTML = markup.trim()
  return host
}

export function pathWithLength(len: number): SVGPathElement {
  const p = document.createElementNS('http://www.w3.org/2000/svg', 'path')
  Object.defineProperty(p, 'getTotalLength', { value: () => len, configurable: true })
  return p
}

export interface DrawCall {
  x: number
  y: number
  w: number
  h: number
  alpha: number
  /** Which sprite: 0 SMS, 1 email, 2 both (ringed), 3 no channel; -1 if unknown. */
  sprite: number
}

class FakePath2D {
  rect(): void {}
}

class FakeGradient {
  addColorStop(): void {}
}

/** A 2D context that does nothing but remember its drawImage calls and the rings drawn around a hovered point. */
export class FakeContext2D {
  globalAlpha = 1
  lineWidth = 1
  strokeStyle: unknown = ''
  fillStyle: unknown = ''
  /** The drawImage calls since the last clearRect: one frame. */
  frameCalls: DrawCall[] = []
  arcs: Array<{ x: number; y: number; r: number; strokeStyle: unknown }> = []
  clears = 0
  constructor(private readonly spriteIndex: (img: unknown) => number) {}
  setTransform(): void {}
  clearRect(): void {
    this.clears++
    this.frameCalls = []
    this.arcs = []
  }
  beginPath(): void {}
  moveTo(): void {}
  lineTo(): void {}
  closePath(): void {}
  stroke(): void {}
  fill(): void {}
  fillRect(): void {}
  rect(): void {}
  arc(x: number, y: number, r: number): void {
    this.arcs.push({ x, y, r, strokeStyle: this.strokeStyle })
  }
  createLinearGradient(): FakeGradient {
    return new FakeGradient()
  }
  createRadialGradient(): FakeGradient {
    return new FakeGradient()
  }
  drawImage(img: unknown, x: number, y: number, w: number, h: number): void {
    this.frameCalls.push({ x, y, w, h, alpha: this.globalAlpha, sprite: this.spriteIndex(img) })
  }
}

/**
 * Replaces getContext and Path2D. A canvas passed to `attach` gets a recording context;
 * any other canvas asked for a context is a sprite the code made for itself, and is
 * numbered in creation order (the constellation makes its four in channel order).
 */
export class CanvasRecorder {
  readonly sprites: HTMLCanvasElement[] = []
  /** The recording contexts made for canvases that `attachWhen` matched, in order. */
  readonly contexts: FakeContext2D[] = []
  private readonly rules: Array<{ match: (c: HTMLCanvasElement) => boolean; width: number; height: number }> = []
  // Static so a context is found whoever asks, and whenever: the canvas under test is attached once.
  private static readonly attached = new WeakMap<HTMLCanvasElement, FakeContext2D>()
  private static active: CanvasRecorder | null = null

  static install(): void {
    vi.stubGlobal('Path2D', FakePath2D)
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(function (this: HTMLCanvasElement) {
      const known = CanvasRecorder.attached.get(this)
      if (known) return known
      const rec = CanvasRecorder.active
      const rule = rec?.rules.find((r) => r.match(this))
      if (rec && rule) {
        // A component makes its own canvas: it gets the size a browser would lay it out at, and a recording context.
        layout(this, { clientWidth: rule.width, clientHeight: rule.height })
        this.getBoundingClientRect = () => ({ left: 0, top: 0, width: rule.width, height: rule.height, right: rule.width, bottom: rule.height, x: 0, y: 0, toJSON: () => ({}) })
        const ctx = rec.attach(this)
        rec.contexts.push(ctx)
        return ctx
      }
      if (rec && !rec.sprites.includes(this)) rec.sprites.push(this)
      return new FakeContext2D(() => -1)
    } as never)
  }

  /** Registers the canvas the code under test draws on. */
  attach(canvas: HTMLCanvasElement): FakeContext2D {
    const ctx = new FakeContext2D((img) => this.sprites.indexOf(img as HTMLCanvasElement))
    CanvasRecorder.attached.set(canvas, ctx)
    return ctx
  }

  /** Any canvas that is made and asked for a context, and matches, is the one under test (a component makes its own). */
  attachWhen(match: (c: HTMLCanvasElement) => boolean, width = 800, height = 500): this {
    this.rules.push({ match, width, height })
    return this
  }

  /** Makes this recorder the one that numbers sprites and matches canvases, until deactivate(). */
  activate(): this {
    CanvasRecorder.active = this
    return this
  }

  deactivate(): void {
    if (CanvasRecorder.active === this) CanvasRecorder.active = null
  }

  /** Runs `fn` with this recorder numbering the sprites the code creates. */
  within<T>(fn: () => T): T {
    const before = CanvasRecorder.active
    CanvasRecorder.active = this
    try {
      return fn()
    } finally {
      CanvasRecorder.active = before
    }
  }
}

export interface AnimateCall {
  el: Element
  frames: Keyframe[]
  options: KeyframeAnimationOptions
}

/**
 * jsdom has no Web Animations. This stands in for element.animate, so the flicks, stamps and
 * entries the motion modules fire through it can be asserted: what, on which element. Call it
 * once in a describe block (like useFrameClock); `calls` is emptied before each test.
 */
export function useAnimationRecorder(): { readonly calls: AnimateCall[] } {
  const rec = { calls: [] as AnimateCall[] }
  beforeEach(() => {
    rec.calls = []
    Object.defineProperty(Element.prototype, 'animate', {
      configurable: true,
      writable: true,
      value(this: Element, frames: Keyframe[], options: KeyframeAnimationOptions) {
        rec.calls.push({ el: this, frames, options })
        return { cancel: () => {} }
      },
    })
  })
  afterEach(() => {
    delete (Element.prototype as { animate?: unknown }).animate
  })
  return rec
}
