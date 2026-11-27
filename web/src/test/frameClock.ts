// A frame clock the tests drive by hand (motion's setFrameClock seam), so no test
// waits on a real timer or requestAnimationFrame. Time only moves when a test says so.
import type { FrameClock } from '@/motion/job'

/** Lets every promise continuation queued so far run. The animations chain a few `.then`s per frame. */
export async function settle(): Promise<void> {
  for (let i = 0; i < 50; i++) await Promise.resolve()
}

export class FakeFrameClock implements FrameClock {
  /** The clock's time in milliseconds. */
  t = 0
  private seq = 0
  private callbacks = new Map<number, (t: number) => void>()

  now = (): number => this.t

  request = (cb: (t: number) => void): number => {
    const id = ++this.seq
    this.callbacks.set(id, cb)
    return id
  }

  cancel = (id: number): void => {
    this.callbacks.delete(id)
  }

  /** How many frame callbacks are waiting. */
  get pending(): number {
    return this.callbacks.size
  }

  /** One frame: time moves by `ms`, every callback requested so far runs, then promise continuations settle. */
  async frame(ms = 16): Promise<void> {
    this.t += ms
    const due = [...this.callbacks.values()]
    this.callbacks.clear()
    for (const cb of due) cb(this.t)
    await settle()
  }

  /** Frames of `step` ms until `ms` of clock time has passed. */
  async advance(ms: number, step = 16): Promise<void> {
    const end = this.t + ms
    while (this.t < end) await this.frame(Math.min(step, end - this.t))
  }

  /** Frames until nothing is waiting (bounded, so a loop that never ends fails instead of hanging). */
  async drain(step = 16, maxFrames = 5000): Promise<void> {
    await settle()
    for (let i = 0; i < maxFrames && this.pending > 0; i++) await this.frame(step)
    if (this.pending > 0) throw new Error('FakeFrameClock.drain: still animating after ' + maxFrames + ' frames')
  }
}
