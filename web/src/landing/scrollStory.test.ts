// FE8 rows 1 and 2: how a pinned story follows the scroll. The window's scroll becomes a target
// position in scenes (story.ts's progress), and the story eases toward it, so a wheel's jumps
// become smooth film. It holds no animation frame while the target is reached, which is when
// nobody is scrolling.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useFrameClock } from '@/test/motionEnv'
import { createScrollStory, type ScrollStory } from './scrollStory'
import { STORY_LENGTH } from './story'

const env = useFrameClock()

const HEIGHT = 6400
const VIEWPORT = 1000
let top = 0
let scrollY = 0
let story: HTMLElement
let frames: number[]
let driver: ScrollStory | null = null

function scrollTo(y: number): void {
  // The story's top edge is where it is in the document minus the scroll: here it starts at the top of the page.
  scrollY = y
  top = -y
  window.dispatchEvent(new Event('scroll'))
}

const make = (catchUp?: number): ScrollStory => {
  driver = createScrollStory({ story, onFrame: (S) => frames.push(S), ...(catchUp !== undefined && { catchUp }) })
  return driver
}

beforeEach(() => {
  top = 0
  scrollY = 0
  frames = []
  story = document.createElement('section')
  story.getBoundingClientRect = () => ({ top, height: HEIGHT, left: 0, right: 0, bottom: top + HEIGHT, width: 0, x: 0, y: top, toJSON: () => ({}) })
  document.body.appendChild(story)
  vi.stubGlobal('innerHeight', VIEWPORT)
  Object.defineProperty(window, 'scrollY', { configurable: true, get: () => scrollY })
})
afterEach(() => {
  driver?.dispose()
  driver = null
  Reflect.deleteProperty(window, 'scrollY')
})

describe('following the scroll', () => {
  it('starts where the page already is: a visitor who reloads half way down does not watch the story run from the top', () => {
    top = -2700
    scrollY = 2700
    make()
    expect(frames).toEqual([STORY_LENGTH * 0.5])
    expect(driver!.S).toBe(STORY_LENGTH * 0.5)
    expect(env.clock.pending).toBe(0)
  })

  it('eases toward the scrolled-to position and arrives exactly at it', async () => {
    make()
    scrollTo(5400)
    await env.clock.advance(2000)
    expect(frames[frames.length - 1]).toBe(STORY_LENGTH)
    expect(driver!.S).toBe(STORY_LENGTH)
  })

  it('moves one way only, and by less each frame near the end (an ease, not a jump)', async () => {
    make()
    scrollTo(2700)
    await env.clock.advance(2000)
    const moving = frames.slice(1)
    for (let i = 1; i < moving.length; i++) expect(moving[i]!).toBeGreaterThanOrEqual(moving[i - 1]!)
    expect(moving[0]!).toBeGreaterThan(0)
    expect(moving[0]!).toBeLessThan(STORY_LENGTH * 0.5)
    const steps = moving.map((v, i) => v - (moving[i - 1] ?? 0))
    expect(steps[steps.length - 2]!).toBeLessThan(steps[1]!)
  })

  it('goes back up the same way', async () => {
    top = -5400
    scrollY = 5400
    make()
    scrollTo(0)
    await env.clock.advance(2000)
    expect(frames[frames.length - 1]).toBe(0)
  })

  it('holds no frame when there is nothing to catch up on: still at rest, and once it has arrived', async () => {
    make()
    expect(env.clock.pending).toBe(0)
    scrollTo(1200)
    expect(env.clock.pending).toBe(1)
    await env.clock.advance(3000)
    expect(env.clock.pending).toBe(0)
    const n = frames.length
    await env.clock.advance(500)
    expect(frames).toHaveLength(n)
  })

  it('never has two loops, however many scroll events a wheel sends in one frame', () => {
    make()
    for (let y = 100; y < 1000; y += 100) scrollTo(y)
    expect(env.clock.pending).toBe(1)
  })

  it('a long catch-up takes about as long as the catch-up time says', async () => {
    make(0.2)
    scrollTo(5400)
    await env.clock.advance(1000)
    // after five time constants the gap is under 1%
    expect(STORY_LENGTH - driver!.S).toBeLessThan(0.05)
    expect(STORY_LENGTH - driver!.S).toBeGreaterThanOrEqual(0)
  })

  it('a resize recomputes the target (a taller window changes how far the story has been scrolled)', async () => {
    make()
    scrollTo(2700)
    await env.clock.advance(2000)
    expect(driver!.S).toBeCloseTo(2.5, 6)
    vi.stubGlobal('innerHeight', 1400)
    window.dispatchEvent(new Event('resize'))
    await env.clock.advance(2000)
    expect(driver!.S).toBeCloseTo((2700 / (HEIGHT - 1400)) * STORY_LENGTH, 6)
  })
})

describe('a frame that comes late', () => {
  it('does not jump the story the whole way (a background tab, a long task): it closes a bounded part of the gap', async () => {
    make()
    scrollTo(5400)
    await env.clock.frame(5000)
    expect(driver!.S).toBeGreaterThan(0)
    expect(driver!.S).toBeLessThan(STORY_LENGTH * 0.6)
  })
})

describe('jumping to a scene', () => {
  it('scrolls the window to the position that puts the story at S, smoothly', () => {
    const scroll = vi.fn()
    vi.stubGlobal('scrollTo', scroll)
    scrollY = 3000
    top = -3000
    make()
    driver!.goTo(2.72)
    expect(scroll).toHaveBeenCalledTimes(1)
    const arg = scroll.mock.calls[0]![0] as ScrollToOptions
    expect(arg.behavior).toBe('smooth')
    expect(arg.top).toBeCloseTo((2.72 / STORY_LENGTH) * (HEIGHT - VIEWPORT), 6)
  })

  it('jumps without the smooth scroll under reduced motion', () => {
    document.documentElement.setAttribute('data-dp-reduced', '')
    const scroll = vi.fn()
    vi.stubGlobal('scrollTo', scroll)
    make()
    driver!.goTo(1)
    expect((scroll.mock.calls[0]![0] as ScrollToOptions).behavior).toBe('auto')
    document.documentElement.removeAttribute('data-dp-reduced')
  })
})

describe('dispose', () => {
  it('removes its listeners and its frame: later scrolls do nothing', async () => {
    make()
    scrollTo(500)
    driver!.dispose()
    expect(env.clock.pending).toBe(0)
    const n = frames.length
    scrollTo(3000)
    await env.clock.advance(500)
    expect(frames).toHaveLength(n)
    expect(env.clock.pending).toBe(0)
  })

  it('removes the listeners it added, the very ones', () => {
    const added: Array<[string, unknown]> = []
    const removed: Array<[string, unknown]> = []
    const add = vi.spyOn(window, 'addEventListener').mockImplementation((type: string, fn: unknown) => void added.push([type, fn]))
    const remove = vi.spyOn(window, 'removeEventListener').mockImplementation((type: string, fn: unknown) => void removed.push([type, fn]))
    make()
    driver!.dispose()
    add.mockRestore()
    remove.mockRestore()
    expect(added.map(([t]) => t).sort()).toEqual(['resize', 'scroll'])
    for (const a of added) expect(removed, `${a[0]} listener`).toContainEqual(a)
  })

  it('is safe twice', () => {
    make()
    driver!.dispose()
    expect(() => driver!.dispose()).not.toThrow()
  })
})
