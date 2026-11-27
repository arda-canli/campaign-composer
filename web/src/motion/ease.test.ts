import { describe, expect, it } from 'vitest'
import { ease } from './ease'
import { loadReference } from '@/test/motionReference'

const ref = loadReference().ease
const POINTS = [0, 0.25, 0.5, 0.75, 1]

describe('ease', () => {
  it.each(['linear', 'in', 'out', 'inOut', 'quad', 'human'] as const)('%s equals the source at 0, 0.25, 0.5, 0.75 and 1', (name) => {
    for (const p of POINTS) expect(ease[name](p)).toBe(ref[name](p))
  })

  it.each([undefined, 1.7, 1.8, 3, 0])('back(%s) equals the source', (s) => {
    for (const p of POINTS) expect(ease.back(s)(p)).toBe(ref.back(s)(p))
  })

  it.each([1, 4, 20])('steps(%s) equals the source', (n) => {
    for (const p of [...POINTS, 0.1, 0.99, 0.999]) expect(ease.steps(n)(p)).toBe(ref.steps(n)(p))
  })

  it('has the known shapes, so a wrong reference cannot make a wrong port pass', () => {
    expect(ease.linear(0.3)).toBe(0.3)
    expect(ease.in(0.5)).toBe(0.125)
    expect(ease.out(0.5)).toBe(0.875)
    expect(ease.inOut(0.25)).toBe(0.0625)
    expect(ease.quad(0.25)).toBe(0.125)
    expect(ease.human(0.5)).toBeCloseTo(0.5, 12)
    expect(ease.steps(4)(0.74)).toBe(0.5)
    expect(ease.steps(4)(0.75)).toBe(0.75)
    expect(ease.steps(4)(1)).toBe(1)
    expect(ease.back(3)(0)).toBe(0)
    expect(ease.back(3)(1)).toBe(1)
    expect(Math.max(...[0.6, 0.7, 0.8, 0.9].map(ease.back(3)))).toBeGreaterThan(1) // the overshoot
    expect(ease.back()(0.8)).toBe(ease.back(1.7)(0.8))
  })
})
