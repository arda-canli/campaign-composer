// matchMedia, driven by hand. jsdom has none; the landing asks two questions of it (is there room
// for the pinned stage, is motion reduced) and listens for the answers to change.
import { vi } from 'vitest'

export interface Media {
  /** Changes an answer and tells the listeners, as the browser does when a window is resized or an OS setting is toggled. */
  set(which: 'big' | 'reduced', value: boolean): void
}

export function stubMedia(initial: { big?: boolean; reduced?: boolean } = {}): Media {
  const now = { big: initial.big ?? true, reduced: initial.reduced ?? false }
  const listeners: Record<'big' | 'reduced', Set<(e: { matches: boolean }) => void>> = { big: new Set(), reduced: new Set() }
  vi.stubGlobal('matchMedia', (query: string) => {
    const key = query.includes('prefers-reduced-motion') ? 'reduced' : query.includes('min-width: 960px') ? 'big' : null
    return {
      media: query,
      get matches() {
        return key ? now[key] : false
      },
      addEventListener: (_type: string, fn: (e: { matches: boolean }) => void) => key && listeners[key].add(fn),
      removeEventListener: (_type: string, fn: (e: { matches: boolean }) => void) => key && listeners[key].delete(fn),
    }
  })
  return {
    set(which, value) {
      now[which] = value
      for (const fn of listeners[which]) fn({ matches: value })
    },
  }
}
