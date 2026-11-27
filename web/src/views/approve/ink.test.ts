import { describe, expect, it } from 'vitest'
import { strokePath, type Point } from './ink'

// The signature pad draws what a pointer draws, as a smooth path: each point is a control point and the
// curve passes through the middles between them, as in the approved mock.
describe('strokePath', () => {
  it('a press with no movement is a dot', () => {
    expect(strokePath([[10, 20]])).toBe('M10 20l.1 .1')
  })

  it('two points are a line', () => {
    expect(strokePath([[0, 0], [10, 10]])).toBe('M0.0 0.0L10.0 10.0')
  })

  it('more points are quadratic curves through the middles between them, ending on the last point', () => {
    const pts: Point[] = [[0, 0], [10, 0], [20, 10], [30, 10]]
    expect(strokePath(pts)).toBe('M0.0 0.0Q10.0 0.0 15.0 5.0Q20.0 10.0 25.0 10.0L30.0 10.0')
  })
})
