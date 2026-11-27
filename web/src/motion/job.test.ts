import { describe, expect, it, vi } from 'vitest'
import { cancelFrame, claim, done, frame, now, setFrameClock, tween, wait } from './job'
import { useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

describe('tween', () => {
  it('starts at p = 0 on its first frame and always ends with exactly p = 1', async () => {
    const seen: number[] = []
    const result = tween(claim({}, 'k'), 0.1, (p) => seen.push(p))
    await env.clock.advance(300)
    expect(await result).toBe(true)
    expect(seen[0]).toBe(0)
    expect(seen.at(-1)).toBe(1)
    expect(seen.filter((p) => p === 1)).toHaveLength(1)
    expect(seen).toEqual([...seen].sort((a, b) => a - b))
  })

  it('measures from the first frame it sees, not from when it was asked', async () => {
    const seen: number[] = []
    const result = tween(claim({}, 'k'), 0.1, (p) => seen.push(p))
    env.clock.t = 5000 // a long wait before the first frame must not eat the animation
    await env.clock.frame(20)
    expect(seen).toEqual([0])
    await env.clock.advance(100, 20)
    expect(await result).toBe(true)
  })

  it.each([0, -1, Number.NaN])('a duration of %s calls onFrame(1) at once, with no frame', async (seconds) => {
    const onFrame = vi.fn()
    expect(await tween(claim({}, 'k'), seconds, onFrame)).toBe(true)
    expect(onFrame.mock.calls).toEqual([[1]])
    expect(env.clock.pending).toBe(0)
  })

  it('resolves false without a frame when the job was already cancelled', async () => {
    const j = claim({}, 'k')
    j.cancel()
    const onFrame = vi.fn()
    expect(await tween(j, 1, onFrame)).toBe(false)
    expect(onFrame).not.toHaveBeenCalled()
    expect(env.clock.pending).toBe(0)
  })

  it('wait() is a tween that draws nothing', async () => {
    const j = claim({}, 'k')
    let finished = false
    void wait(j, 0.05).then(() => (finished = true))
    await env.clock.advance(30)
    expect(finished).toBe(false)
    await env.clock.advance(60)
    expect(finished).toBe(true)
  })
})

describe('claim', () => {
  it('cancels the job that holds the same slot on the same element, and resolves its promise false', async () => {
    const el = {}
    const first = claim(el, 'flap')
    const cleanup = vi.fn()
    first.cleanup.push(cleanup)
    const running = tween(first, 1, () => {})
    await env.clock.frame()

    const second = claim(el, 'flap')
    expect(await running).toBe(false)
    expect(first.alive).toBe(false)
    expect(cleanup).toHaveBeenCalledTimes(1)
    expect(second.alive).toBe(true)
    expect(env.clock.pending).toBe(0) // the cancelled job's frame is gone
  })

  it('cancels only the job in the same slot: other slots and other elements are left alone', () => {
    const el = {}
    const a = claim(el, 'flap')
    const b = claim(el, 'tape')
    const c = claim({}, 'flap')
    claim(el, 'circle')
    expect([a.alive, b.alive, c.alive]).toEqual([true, true, true])
    claim(el, 'flap')
    expect([a.alive, b.alive, c.alive]).toEqual([false, true, true])
  })

  it('does not run the cleanups of a job that finished', () => {
    const el = {}
    const j = claim(el, 'flap')
    const cleanup = vi.fn()
    j.cleanup.push(cleanup)
    expect(done(j)).toBe(true)
    expect(j.alive).toBe(false)
    claim(el, 'flap')
    expect(cleanup).not.toHaveBeenCalled()
  })

  it('keeps cancelling when one cleanup throws', () => {
    const j = claim({}, 'k')
    const after = vi.fn()
    j.cleanup.push(() => {
      throw new Error('boom')
    }, after)
    expect(() => j.cancel()).not.toThrow()
    expect(after).toHaveBeenCalledTimes(1)
  })

  it('cancelling twice runs the cleanups once', () => {
    const j = claim({}, 'k')
    const cleanup = vi.fn()
    j.cleanup.push(cleanup)
    j.cancel()
    j.cancel()
    expect(cleanup).toHaveBeenCalledTimes(1)
  })

  it('hands out a working job for a missing element, without registering it', () => {
    const j = claim(null, 'k')
    expect(j.alive).toBe(true)
    expect(claim(null, 'k').alive).toBe(true)
    expect(j.alive).toBe(true)
  })
})

describe('the frame clock seam', () => {
  it('routes now, frame and cancelFrame through the injected clock', () => {
    env.clock.t = 1234
    expect(now()).toBe(1234)
    const cb = vi.fn()
    const id = frame(cb)
    expect(env.clock.pending).toBe(1)
    cancelFrame(id)
    expect(env.clock.pending).toBe(0)
  })

  it('goes back to performance.now and requestAnimationFrame when reset with null', () => {
    const raf = vi.fn(() => 7)
    const caf = vi.fn()
    vi.stubGlobal('requestAnimationFrame', raf)
    vi.stubGlobal('cancelAnimationFrame', caf)
    setFrameClock(null)
    const cb = vi.fn()
    expect(frame(cb)).toBe(7)
    expect(raf).toHaveBeenCalledWith(cb)
    cancelFrame(7)
    expect(caf).toHaveBeenCalledWith(7)
    expect(now()).toBeCloseTo(performance.now(), -2)
  })
})
