// FE8 row 2 (the camera): where the audience cloud sits on the stage at each point of the story,
// and how that placement turns into the scene's world coordinates. The mock moved a 2D plane
// between boxes of the layout; the three.js scene moves its disc between the same places.
import { describe, expect, it } from 'vitest'
import { DISTANCE, FOV, placementAt, worldFor } from './stage'
import { STORY_LENGTH } from './story'

const sweep = (steps = 500) => Array.from({ length: steps + 1 }, (_, i) => (i / steps) * STORY_LENGTH)

describe('the cloud moves with the story: behind the brief, beside the rule, under the copy, left of the sign-off, under the send', () => {
  it('sits low and wide behind the hero, then moves to the right half for scene 2', () => {
    const hero = placementAt(0)
    const audience = placementAt(1.2)
    expect(hero.cy).toBeGreaterThan(0.85)
    expect(hero.r).toBeGreaterThan(audience.r)
    expect(audience.cx).toBeGreaterThan(0.6)
    expect(audience.cy).toBeLessThan(hero.cy)
  })

  it('stays put during a scene and moves between scenes', () => {
    expect(placementAt(1.0)).toEqual(placementAt(1.8))
    expect(placementAt(2.2)).toEqual(placementAt(2.8))
    expect(placementAt(1.8)).not.toEqual(placementAt(2.2))
  })

  it('dims behind the copy and the send, where the text needs the room', () => {
    expect(placementAt(1.2).dim).toBe(1)
    expect(placementAt(2.4).dim).toBeLessThan(0.6)
    expect(placementAt(3.4).dim).toBeGreaterThan(0.9)
    expect(placementAt(4.5).dim).toBeLessThan(0.5)
  })

  it('never jumps: between any two nearby scroll positions the placement changes a little', () => {
    const all = sweep(2000)
    for (let i = 1; i < all.length; i++) {
      const a = placementAt(all[i - 1]!)
      const b = placementAt(all[i]!)
      for (const k of ['cx', 'cy', 'r', 'dim', 'tilt'] as const) expect(Math.abs(a[k] - b[k]), `${k} at S=${all[i]}`).toBeLessThan(0.05)
    }
  })

  it('is the last scene\'s placement for any scroll past the end, and the first\'s before the start', () => {
    expect(placementAt(9)).toEqual(placementAt(STORY_LENGTH))
    expect(placementAt(-1)).toEqual(placementAt(0))
  })
})

describe('placement to world coordinates', () => {
  const visibleHeight = 2 * DISTANCE * Math.tan((FOV * Math.PI) / 360)

  it('the middle of the stage is the origin, and the scale is the disc\'s radius in world units', () => {
    const w = worldFor({ cx: 0.5, cy: 0.5, r: 0.25, dim: 1, tilt: 0.6 }, 2)
    expect(w.x).toBeCloseTo(0, 8)
    expect(w.y).toBeCloseTo(0, 8)
    expect(w.scale).toBeCloseTo(0.25 * visibleHeight * 2, 8)
  })

  it('right is +x and up is +y: a cloud at the lower right of the stage is at positive x, negative y', () => {
    const w = worldFor({ cx: 0.8, cy: 0.9, r: 0.2, dim: 1, tilt: 0.6 }, 1.6)
    expect(w.x).toBeCloseTo(0.3 * visibleHeight * 1.6, 8)
    expect(w.y).toBeCloseTo(-0.4 * visibleHeight, 8)
  })

  it('the same placement is the same fraction of the stage whatever its shape', () => {
    const p = { cx: 0.7, cy: 0.5, r: 0.25, dim: 1, tilt: 0.6 }
    const wide = worldFor(p, 2.4)
    const square = worldFor(p, 1)
    expect(wide.x / square.x).toBeCloseTo(2.4, 8)
    expect(wide.scale / square.scale).toBeCloseTo(2.4, 8)
  })
})
