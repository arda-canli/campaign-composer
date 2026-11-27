// The clock a cue runs on: seconds since it fired, on the frame clock (so a test moves it by hand),
// ending exactly at its length and holding no frame afterwards. The counters beside a tape and a
// belt read it, and so does the ring around the audience.
import { describe, expect, it } from 'vitest'
import { useFrameClock } from '@/test/motionEnv'
import { stopwatch } from './stopwatch'

const env = useFrameClock()

describe('stopwatch', () => {
  it('reports 0 at once when started, then the seconds since, at every frame', async () => {
    const ticks: number[] = []
    const w = stopwatch(2, (t) => ticks.push(t))
    w.start()
    expect(ticks).toEqual([0])
    expect(w.running).toBe(true)
    await env.clock.frame(500)
    await env.clock.frame(500)
    expect(ticks).toEqual([0, 0.5, 1])
  })

  it('ends with exactly its length, once, and then holds no frame', async () => {
    const ticks: number[] = []
    const w = stopwatch(1, (t) => ticks.push(t))
    w.start()
    await env.clock.advance(1500, 100)
    expect(ticks[ticks.length - 1]).toBe(1)
    expect(ticks.filter((t) => t === 1)).toHaveLength(1)
    expect(w.running).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('never reports more than its length even when a frame comes late', async () => {
    const ticks: number[] = []
    stopwatch(1, (t) => ticks.push(t)).start()
    await env.clock.frame(5000)
    expect(Math.max(...ticks)).toBe(1)
  })

  it('stop() cancels the next frame and reports nothing more', async () => {
    const ticks: number[] = []
    const w = stopwatch(5, (t) => ticks.push(t))
    w.start()
    await env.clock.frame(100)
    w.stop()
    expect(w.running).toBe(false)
    expect(env.clock.pending).toBe(0)
    const n = ticks.length
    await env.clock.advance(1000)
    expect(ticks).toHaveLength(n)
  })

  it('start() again begins from zero, and does not leave the first run ticking beside it', async () => {
    const ticks: number[] = []
    const w = stopwatch(5, (t) => ticks.push(t))
    w.start()
    await env.clock.frame(1000)
    ticks.length = 0
    w.start()
    expect(ticks).toEqual([0])
    expect(env.clock.pending).toBe(1)
    await env.clock.frame(250)
    expect(ticks).toEqual([0, 0.25])
  })
})
