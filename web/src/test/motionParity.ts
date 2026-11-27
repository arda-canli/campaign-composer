// Differential tests: one scenario runs against the typed port and against the approved
// motion.js, each on its own fake frame clock and its own copy of the markup, and every
// frame's DOM must come out the same. The explicit tests say what the behaviour is;
// this says it did not drift from the file the mocks were approved with.
import * as port from '@/motion'
import { setFrameClock } from '@/motion/job'
import { expect } from 'vitest'
import { FakeFrameClock, settle } from './frameClock'
import { loadReference, referenceRoot, type MotionApi } from './motionReference'

export interface Trace {
  /** The markup after the call and after each frame. */
  frames: string[]
  /** Whatever the scenario logged: callbacks, resolved values. */
  log: string[]
}

export interface ParityOptions {
  frames: number
  /** Milliseconds per frame (default 16). */
  step?: number
  /** Run under reduced motion. */
  reduced?: boolean
}

export type Scenario = (api: MotionApi, root: HTMLElement, log: (line: string) => void, clock: FakeFrameClock) => unknown

async function run(which: 'port' | 'source', fixture: () => HTMLElement, scenario: Scenario, o: ParityOptions): Promise<Trace> {
  const clock = new FakeFrameClock()
  clock.t = 1000
  const root = fixture()
  // Loaded before the markup is attached: the source upgrades the document once as it loads (DOMContentLoaded), and must not touch the fixture.
  const api: MotionApi = which === 'port' ? port : loadReference(referenceRoot(clock))
  document.body.appendChild(root)
  if (o.reduced) document.documentElement.setAttribute('data-dp-reduced', '')
  if (which === 'port') setFrameClock(clock)
  const out: Trace = { frames: [], log: [] }
  // jsdom has no Web Animations. A recorder stands in, so the flicks, slams and shakes (which
  // the source and the port both fire through element.animate) are compared too: what, on what, when.
  Object.defineProperty(Element.prototype, 'animate', {
    configurable: true,
    writable: true,
    value(this: Element, frames: unknown, options: unknown) {
      out.log.push(`animate ${clock.t - 1000} ${this.tagName.toLowerCase()}.${this.getAttribute('class') ?? ''} ${JSON.stringify(frames)} ${JSON.stringify(options)}`)
      return null
    },
  })
  try {
    await scenario(api, root, (line) => out.log.push(line), clock)
    await settle()
    out.frames.push(root.outerHTML)
    for (let i = 0; i < o.frames; i++) {
      await clock.frame(o.step ?? 16)
      out.frames.push(root.outerHTML)
    }
  } finally {
    delete (Element.prototype as { animate?: unknown }).animate
    setFrameClock(null)
    document.documentElement.removeAttribute('data-dp-reduced')
    root.remove()
  }
  return out
}

/** Runs the scenario twice and expects identical frames and logs; returns the port's trace for further checks. */
export async function expectParity(fixture: () => HTMLElement, scenario: Scenario, o: ParityOptions): Promise<Trace> {
  const typed = await run('port', fixture, scenario, o)
  const source = await run('source', fixture, scenario, o)
  expect(typed.log).toEqual(source.log)
  expect(typed.frames.length).toBe(source.frames.length)
  // Compared frame by frame, so a failure names the first frame that differs.
  for (let i = 0; i < typed.frames.length; i++) expect(typed.frames[i], 'frame ' + i).toBe(source.frames[i])
  return typed
}
