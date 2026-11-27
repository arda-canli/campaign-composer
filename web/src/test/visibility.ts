// The page's visibility, driven by hand: jsdom has no tabs, so a test says when the page is hidden.
import { afterEach, beforeEach } from 'vitest'

let state: DocumentVisibilityState = 'visible'

/** Call once per test file: the page starts visible and is visible again after each test. */
export function useVisibility(): { set(next: DocumentVisibilityState): void } {
  beforeEach(() => {
    state = 'visible'
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state })
  })
  afterEach(() => {
    state = 'visible'
    Reflect.deleteProperty(document, 'visibilityState')
  })
  return {
    set(next) {
      state = next
      document.dispatchEvent(new Event('visibilitychange'))
    },
  }
}
