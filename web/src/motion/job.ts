// Frames, jobs and tweens. A job is one running animation on one element. Claiming a slot
// cancels whatever ran there, which is what makes every "Replay" button safe to press twice.

/** The three things the animations need from time. Tests inject their own (setFrameClock). */
export interface FrameClock {
  now(): number
  request(cb: (t: number) => void): number
  cancel(id: number): void
}

// requestAnimationFrame everywhere. The source also had a setTimeout fallback "for non-browser
// hosts (node tests)"; the tests inject a clock now, so there is no fallback to keep.
const browserClock: FrameClock = {
  now: () => (typeof performance !== 'undefined' && performance.now ? performance.now() : Date.now()),
  request: (cb) => requestAnimationFrame(cb),
  cancel: (id) => cancelAnimationFrame(id),
}

// Module state, one of two (the other is the slot registry below): the seam a test uses to move time by hand.
let clock: FrameClock = browserClock

/** Replaces the frame clock; null restores the browser's. For tests. */
export function setFrameClock(next: FrameClock | null): void {
  clock = next ?? browserClock
}

export function now(): number {
  return clock.now()
}

export function frame(cb: (t: number) => void): number {
  return clock.request(cb)
}

export function cancelFrame(id: number): void {
  clock.cancel(id)
}

export interface Job {
  alive: boolean
  raf: number
  /** Run, in order, when the job is cancelled (not when it finishes): they leave the element in its final state. */
  cleanup: Array<() => void>
  /** Resolves the promise of the tween in flight, with false, on cancel. */
  pending: ((ok: boolean) => void) | null
  cancel(): void
}

function makeJob(): Job {
  const j: Job = {
    alive: true,
    raf: 0,
    cleanup: [],
    pending: null,
    cancel() {
      if (!j.alive) return
      j.alive = false
      if (j.raf) cancelFrame(j.raf)
      for (const fn of j.cleanup) {
        try {
          fn()
        } catch {
          /* keep cancelling */
        }
      }
      j.cleanup = []
      if (j.pending) {
        const resolve = j.pending
        j.pending = null
        resolve(false)
      }
    },
  }
  return j
}

// The only module state besides the clock: which job holds which slot on which element. A
// cache keyed by the element and weak, so it never keeps a removed element alive.
const registry = new WeakMap<object, Map<string, Job>>()

/** Takes the slot `key` on `el`, cancelling the job that held it. */
export function claim(el: object | null | undefined, key: string): Job {
  const j = makeJob()
  if (!el) return j
  let slots = registry.get(el)
  if (!slots) {
    slots = new Map()
    registry.set(el, slots)
  }
  slots.get(key)?.cancel()
  slots.set(key, j)
  return j
}

/** A finished job must not run its cleanups when a later call claims the slot. */
export function done(j: Job): true {
  j.alive = false
  j.cleanup = []
  j.pending = null
  return true
}

/** One tween on the frame clock. onFrame(p) gets p in [0, 1]; the last call is always p = 1. */
export function tween(j: Job, seconds: number, onFrame: (p: number) => void): Promise<boolean> {
  return new Promise((resolve) => {
    if (!j.alive) {
      resolve(false)
      return
    }
    if (!(seconds > 0)) {
      onFrame(1)
      resolve(true)
      return
    }
    let start: number | null = null
    const ms = seconds * 1000
    j.pending = resolve
    const step = (t: number): void => {
      if (!j.alive) return
      if (start === null) start = t
      const p = Math.min(1, (t - start) / ms)
      onFrame(p)
      if (p < 1) {
        j.raf = frame(step)
        return
      }
      j.raf = 0
      j.pending = null
      resolve(true)
    }
    j.raf = frame(step)
  })
}

export function wait(j: Job, seconds: number): Promise<boolean> {
  return tween(j, seconds, () => {})
}
