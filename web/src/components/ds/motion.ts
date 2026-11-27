// What every component that runs a motion module shares: stopping it when the component goes.
// A screen is unmounted by the router at any moment, and a late animation frame or promise
// must neither touch a dead element nor call back into a dead component.
import { onBeforeUnmount } from 'vue'
import { claim } from '@/motion/job'

/**
 * Cancels whatever motion holds the named slots on an element. A motion module has no cancel of
 * its own: starting any job on a slot cancels the one running there, so taking the slot (and
 * never running anything on it) is the cancel. The cancelled animation leaves the element in
 * its final state and resolves false, which is what the components already treat as "stop".
 */
export function cancelMotion(el: object | null | undefined, ...slots: string[]): void {
  for (const slot of slots) claim(el, slot)
}

/**
 * A flag for continuations: `alive()` is true from the moment this is called (in setup) until
 * the component starts unmounting. Check it before emitting from a promise that a motion
 * resolved, since a cancelled motion resolves false but one that finished a moment before
 * the unmount resolves true after it.
 */
export function useAlive(): () => boolean {
  let alive = true
  onBeforeUnmount(() => {
    alive = false
  })
  return () => alive
}
