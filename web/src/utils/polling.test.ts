import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { useVisibility } from '@/test/visibility'
import { createPoller, usePolling } from './polling'

// Only the timers are faked: promises and the DOM stay real, so nothing here waits on a real clock.
beforeEach(() => vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] }))
afterEach(() => vi.useRealTimers())
const page = useVisibility()

const instant = () => vi.fn<(signal: AbortSignal) => Promise<void>>(() => Promise.resolve())

describe('createPoller (FE3b row 7)', () => {
  it('runs at once and then once per interval while the page is visible', async () => {
    const run = instant()
    const poller = createPoller({ intervalMs: 3000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(0)
    expect(run).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(2999)
    expect(run).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(6000)
    expect(run).toHaveBeenCalledTimes(4)
    poller.stop()
  })

  it('does not start a second run while one is still going: the next waits a full interval after it finishes', async () => {
    let finish: () => void = () => {}
    const run = vi.fn(() => new Promise<void>((resolve) => (finish = resolve)))
    const poller = createPoller({ intervalMs: 3000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(run).toHaveBeenCalledTimes(1)
    finish()
    await vi.advanceTimersByTimeAsync(2999)
    expect(run).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(2)
    poller.stop()
  })

  it('keeps its cadence after a run fails: a failed poll is the store\'s news, not the end of polling', async () => {
    const run = vi.fn<(signal: AbortSignal) => Promise<void>>().mockRejectedValueOnce(new Error('offline')).mockResolvedValue()
    const poller = createPoller({ intervalMs: 1000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(1000)
    expect(run).toHaveBeenCalledTimes(2)
    poller.stop()
  })

  it('stops when the page is hidden: the timer is cleared and the request in flight is aborted', async () => {
    let seen: AbortSignal | undefined
    const run = vi.fn((signal: AbortSignal) => {
      seen = signal
      return new Promise<void>(() => {})
    })
    const poller = createPoller({ intervalMs: 3000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(0)
    expect(seen?.aborted).toBe(false)
    page.set('hidden')
    expect(seen?.aborted).toBe(true)
    expect(vi.getTimerCount()).toBe(0)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(run).toHaveBeenCalledTimes(1)
    poller.stop()
  })

  it('a run that finishes after the page was hidden (or the poller stopped) does not schedule the next one', async () => {
    let finish: () => void = () => {}
    const run = vi.fn(() => new Promise<void>((resolve) => (finish = resolve)))
    const poller = createPoller({ intervalMs: 3000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(0)
    page.set('hidden')
    finish()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(run).toHaveBeenCalledTimes(1)
    expect(vi.getTimerCount()).toBe(0)
    poller.stop()
  })

  it('does not run at all when it is started on a hidden page, and runs the moment the page returns', async () => {
    page.set('hidden')
    const run = instant()
    const poller = createPoller({ intervalMs: 3000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(run).not.toHaveBeenCalled()
    page.set('visible')
    await vi.advanceTimersByTimeAsync(0)
    expect(run).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(3000)
    expect(run).toHaveBeenCalledTimes(2)
    poller.stop()
  })

  it('resumes with an immediate run when the page becomes visible again, then keeps the cadence', async () => {
    const run = instant()
    const poller = createPoller({ intervalMs: 3000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(0)
    page.set('hidden')
    await vi.advanceTimersByTimeAsync(30_000)
    expect(run).toHaveBeenCalledTimes(1)
    page.set('visible')
    await vi.advanceTimersByTimeAsync(0)
    expect(run).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(3000)
    expect(run).toHaveBeenCalledTimes(3)
    poller.stop()
  })

  it('a second visibilitychange to visible while already running does not double the cadence', async () => {
    const run = instant()
    const poller = createPoller({ intervalMs: 3000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(0)
    page.set('visible')
    page.set('visible')
    await vi.advanceTimersByTimeAsync(0)
    expect(run).toHaveBeenCalledTimes(1)
    expect(vi.getTimerCount()).toBe(1)
    poller.stop()
  })

  it('immediate: false waits one interval before the first run (the screen has just loaded the data itself)', async () => {
    const run = instant()
    const poller = createPoller({ intervalMs: 10_000, run })
    poller.start({ immediate: false })
    await vi.advanceTimersByTimeAsync(9999)
    expect(run).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(1)
    poller.stop()
  })

  it('stop() ends it for good: no timer, no listener, no run on a later visibilitychange', async () => {
    const run = instant()
    const poller = createPoller({ intervalMs: 3000, run })
    poller.start()
    await vi.advanceTimersByTimeAsync(0)
    poller.stop()
    expect(vi.getTimerCount()).toBe(0)
    page.set('hidden')
    page.set('visible')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(run).toHaveBeenCalledTimes(1)
  })
})

describe('usePolling (FE3b row 7)', () => {
  const Host = (run: (signal: AbortSignal) => Promise<unknown>) =>
    defineComponent({
      setup() {
        usePolling(run, 3000)
        return () => h('div')
      },
    })

  it('polls from mount to unmount', async () => {
    const run = instant()
    const w = mount(Host(run))
    await vi.advanceTimersByTimeAsync(3000)
    expect(run).toHaveBeenCalledTimes(2)
    w.unmount()
    await vi.advanceTimersByTimeAsync(30_000)
    expect(run).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })
})
