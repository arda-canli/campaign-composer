import { effectScope } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useNow } from './now'

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-11-28T12:00:00Z'))
})
afterEach(() => vi.useRealTimers())

describe('useNow', () => {
  it('is the current time, and moves on by itself at its interval, so "in 2 h" does not stand still', () => {
    const scope = effectScope()
    const now = scope.run(() => useNow(10_000))!
    expect(now.value.toISOString()).toBe('2026-11-28T12:00:00.000Z')
    vi.advanceTimersByTime(10_000)
    expect(now.value.toISOString()).toBe('2026-11-28T12:00:10.000Z')
    scope.stop()
  })

  it('stops with the scope that asked for it', () => {
    const scope = effectScope()
    const now = scope.run(() => useNow(10_000))!
    scope.stop()
    vi.advanceTimersByTime(60_000)
    expect(now.value.toISOString()).toBe('2026-11-28T12:00:00.000Z')
    expect(vi.getTimerCount()).toBe(0)
  })

  it('refresh() reads the clock at once (the sign press must judge the time as it is, not as it was ten seconds ago)', () => {
    const scope = effectScope()
    const clock = scope.run(() => useNow(10_000))!
    vi.setSystemTime(new Date('2026-11-28T12:00:03Z'))
    expect(clock.value.toISOString()).toBe('2026-11-28T12:00:00.000Z')
    expect(clock.refresh().toISOString()).toBe('2026-11-28T12:00:03.000Z')
    expect(clock.value.toISOString()).toBe('2026-11-28T12:00:03.000Z')
    scope.stop()
  })
})
