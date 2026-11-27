// Runs the approved motion.js (docs/design/final/motion.js) inside the tests, so the typed
// port can be compared with the file the mocks were approved with. The source is kept as a
// text fixture because the web container mounts only web/ (scripts/npm.sh), so docs/ is not
// reachable from `make web-test`. A guard test checks the copy against docs/ when both exist.
import type * as Motion from '@/motion'
import type { FrameClock } from '@/motion/job'
import source from '@/motion/testdata/motion.source.txt?raw'

/** The calls of the library, as the typed port exports them and as the source's global DP has them. */
export interface MotionApi {
  flap: typeof Motion.flap
  punch: typeof Motion.punch
  unpunch: typeof Motion.unpunch
  tape: typeof Motion.tape
  slip: typeof Motion.slip
  signature: typeof Motion.signature
  stamp: typeof Motion.stamp
  circle: typeof Motion.circle
  conveyor: typeof Motion.conveyor
  constellation: typeof Motion.constellation
  counterGSM: typeof Motion.counterGSM
  toast: typeof Motion.toast
  tabs: typeof Motion.tabs
  upgrade: typeof Motion.upgrade
  format: typeof Motion.format
  ease: typeof Motion.ease
}

export type ReferenceDP = MotionApi

/** The `window` the source sees. Without a document it is the pure-function subset (no DOM is touched). */
export type ReferenceRoot = Record<string, unknown>

export function loadReference(root: ReferenceRoot = {}): ReferenceDP {
  const mod: { exports: unknown } = { exports: {} }
  // A function scope gives the source its own `window` and `module`; it is a repo file, not user input.
  new Function('window', 'module', source)(root, mod)
  return mod.exports as ReferenceDP
}

/** A browser-like root for the DOM parts of the source (conveyor, constellation), on a fake frame clock. */
export function referenceRoot(clock: FrameClock): ReferenceRoot {
  return {
    document,
    performance: { now: () => clock.now() },
    requestAnimationFrame: (cb: (t: number) => void) => clock.request(cb),
    cancelAnimationFrame: (id: number) => clock.cancel(id),
    getComputedStyle: (el: Element) => getComputedStyle(el),
    devicePixelRatio: 1,
    CustomEvent,
  }
}

export const referenceSource = source
