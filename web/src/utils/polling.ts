import { onBeforeUnmount, onMounted } from 'vue'

export interface Poller {
  /**
   * Begins polling: the first run is immediate when the page is visible, else it waits for the
   * page. A screen that has just loaded its data itself passes `immediate: false` so the first
   * poll comes one interval later instead of repeating the request it just made.
   */
  start(opts?: { immediate?: boolean }): void
  /** Ends it for good: no timer, no listener, the request in flight aborted. */
  stop(): void
}

export interface PollerOptions {
  intervalMs: number
  /**
   * One poll. A rejection is the caller's own news (a store records it) and does not end the
   * polling. The signal aborts when the page is hidden or the poller stops.
   */
  run: (signal: AbortSignal) => Promise<unknown>
}

/**
 * Polls while the page is visible. A hidden tab polls nothing (nobody is looking, and the
 * backend counts probes), and comes back with an immediate run so what it shows is fresh the
 * moment it is seen. The next run is scheduled when the last one finishes, never on a fixed
 * beat, so a slow answer cannot pile requests up.
 */
export function createPoller({ intervalMs, run }: PollerOptions): Poller {
  let active = false
  let timer: ReturnType<typeof setTimeout> | undefined
  let controller: AbortController | undefined

  const visible = () => document.visibilityState !== 'hidden'

  function halt() {
    clearTimeout(timer)
    timer = undefined
    controller?.abort()
    controller = undefined
  }

  function schedule() {
    timer = setTimeout(() => {
      timer = undefined
      cycle()
    }, intervalMs)
  }

  function cycle() {
    const own = new AbortController()
    controller = own
    new Promise<unknown>((resolve) => resolve(run(own.signal)))
      .catch(() => undefined)
      .finally(() => {
        // Halted meanwhile (hidden, stopped): whoever halted it owns what comes next.
        if (controller !== own) return
        controller = undefined
        schedule()
      })
  }

  function onVisibilityChange() {
    if (!active) return
    if (!visible()) halt()
    else if (controller === undefined && timer === undefined) cycle()
  }

  return {
    start(opts) {
      if (active) return
      active = true
      document.addEventListener('visibilitychange', onVisibilityChange)
      if (!visible()) return
      if (opts?.immediate === false) schedule()
      else cycle()
    },
    stop() {
      if (!active) return
      active = false
      document.removeEventListener('visibilitychange', onVisibilityChange)
      halt()
    },
  }
}

/** A screen polls from the moment it is mounted to the moment it goes. */
export function usePolling(run: PollerOptions['run'], intervalMs: number, opts?: { immediate?: boolean }): Poller {
  const poller = createPoller({ intervalMs, run })
  onMounted(() => poller.start(opts))
  onBeforeUnmount(() => poller.stop())
  return poller
}
