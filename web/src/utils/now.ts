import { onScopeDispose, shallowRef, type ShallowRef } from 'vue'

export type NowRef = ShallowRef<Date> & { refresh(): Date }

/**
 * The current time as a ref that moves on by itself, for text like "in 2 h" that would otherwise go
 * stale on a page left open. It stops with the scope (component) that asked. `refresh()` reads the
 * clock right now, for the moment a decision is made.
 */
export function useNow(intervalMs = 15_000): NowRef {
  const now = shallowRef(new Date()) as NowRef
  now.refresh = () => {
    now.value = new Date()
    return now.value
  }
  // A chain of timeouts, not an interval: the same clock the screens' tests already own.
  let timer: ReturnType<typeof setTimeout>
  const tick = () => {
    now.refresh()
    timer = setTimeout(tick, intervalMs)
  }
  timer = setTimeout(tick, intervalMs)
  onScopeDispose(() => clearTimeout(timer))
  return now
}
