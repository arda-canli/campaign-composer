// Per-test setup shared by the motion suites: a fake frame clock in, a clean document out.
import { afterEach, beforeEach, vi } from 'vitest'
import { setFrameClock } from '@/motion/job'
import { FakeFrameClock } from './frameClock'

export function useFrameClock(): { readonly clock: FakeFrameClock } {
  const env = { clock: new FakeFrameClock() }
  beforeEach(() => {
    env.clock = new FakeFrameClock()
    setFrameClock(env.clock)
  })
  afterEach(() => {
    setFrameClock(null)
    vi.useRealTimers()
    document.body.innerHTML = ''
    document.documentElement.removeAttribute('data-dp-reduced')
  })
  return env
}

/** The reduced-motion preview switch the galleries use (data-dp-reduced on <html>). */
export function setReduced(on = true): void {
  document.documentElement.toggleAttribute('data-dp-reduced', on)
}
