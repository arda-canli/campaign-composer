// The clock a cue runs on: seconds since it fired, on the motion frame clock (so a test moves it
// by hand). The counters beside a tape and a belt read it, and so does the ring around the audience.
// It reports exactly its length at the end and then holds no frame.
import { cancelFrame, frame, now } from '@/motion/job'

export interface Stopwatch {
  /** From zero. A run in progress is replaced. */
  start(): void
  /** Cancels the next frame and reports nothing more. */
  stop(): void
  readonly running: boolean
}

export function stopwatch(seconds: number, onTick: (t: number) => void): Stopwatch {
  let raf = 0
  let t0 = 0
  let running = false
  const step = (): void => {
    raf = 0
    const t = Math.min(seconds, (now() - t0) / 1000)
    onTick(t)
    if (t >= seconds) running = false
    else raf = frame(step)
  }
  return {
    start() {
      if (raf) cancelFrame(raf)
      t0 = now()
      running = true
      onTick(0)
      raf = frame(step)
    },
    stop() {
      if (raf) cancelFrame(raf)
      raf = 0
      running = false
    },
    get running() {
      return running
    },
  }
}
