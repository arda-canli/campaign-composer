// How the pinned story follows the scroll. The window's scroll becomes a target position in scenes
// (story.ts's progress), and the story eases toward it, so a wheel's jumps read as one smooth film:
// the mock's `scrub: 0.6` of GSAP's ScrollTrigger, without GSAP (D-019). No animation frame is held
// while the story is where the scroll is, which is whenever nobody is scrolling.
import { reduced } from '@/motion'
import { cancelFrame, frame, now } from '@/motion/job'
import { progressOf, scrollTopFor, STORY_LENGTH, type StoryGeometry } from './story'

export interface ScrollStory {
  /** Scrolls the window so the story is at S (smoothly, unless motion is reduced). */
  goTo(S: number): void
  /** Where the story is now, in scenes. */
  readonly S: number
  dispose(): void
}

export interface ScrollStoryOptions {
  /** The tall section the stage is pinned in. */
  story: HTMLElement
  /** Called with the position, in scenes, whenever it changes (and once at the start). */
  onFrame(S: number): void
  /** Seconds the story takes to close most of the gap to the scroll (default 0.18). */
  catchUp?: number
}

export function createScrollStory({ story, onFrame, catchUp = 0.18 }: ScrollStoryOptions): ScrollStory {
  const geometry = (): StoryGeometry => {
    const box = story.getBoundingClientRect()
    return { top: box.top, height: box.height, viewport: window.innerHeight }
  }
  const targetS = (): number => progressOf(geometry()) * STORY_LENGTH

  // A page that is opened half way down starts there, rather than watching the story run from the top.
  let S = targetS()
  let target = S
  let raf = 0
  let last = 0
  let disposed = false

  const step = (): void => {
    raf = 0
    const t = now()
    // A frame that comes late (a background tab, a long task) must not jump the whole way at once.
    const dt = Math.min(0.1, (t - last) / 1000)
    last = t
    S += (target - S) * (1 - Math.exp(-dt / catchUp))
    if (Math.abs(target - S) < 1e-3) S = target
    onFrame(S)
    if (S !== target) raf = frame(step)
  }

  const retarget = (): void => {
    if (disposed) return
    target = targetS()
    if (target !== S && !raf) {
      last = now()
      raf = frame(step)
    }
  }

  window.addEventListener('scroll', retarget, { passive: true })
  window.addEventListener('resize', retarget)
  onFrame(S)

  return {
    goTo(to) {
      window.scrollTo({ top: scrollTopFor(to, geometry(), window.scrollY), behavior: reduced() ? 'auto' : 'smooth' })
    },
    get S() {
      return S
    },
    dispose() {
      if (disposed) return
      disposed = true
      if (raf) cancelFrame(raf)
      raf = 0
      window.removeEventListener('scroll', retarget)
      window.removeEventListener('resize', retarget)
    },
  }
}
