import { describe, expect, it } from 'vitest'
import { badgeAt, boxOf, edgeSpecs, pointAlong, routePath, zoneOf, type Boxes, type NodeId } from './edges'

// The mock's grid: five columns, three rows, each station 180 x 120 with 40 between.
const COLS = [0, 220, 440, 660, 880]
const ROWS = [0, 160, 320]
const at = (c: number, r: number, w = 180, h = 120) => boxOf(COLS[c]!, ROWS[r]!, w, h)
const BOXES: Boxes = {
  web: at(0, 0),
  api: at(1, 0),
  claude: at(3, 0),
  crm: at(0, 1),
  postgres: at(1, 1),
  worker: at(2, 1),
  sms: at(3, 1),
  email: at(3, 2),
  twilio: at(4, 1, 100, 60),
  resend: at(4, 2, 100, 60),
}

describe('boxOf', () => {
  it('derives the sides and the centre from a corner and a size', () => {
    expect(boxOf(10, 20, 100, 40)).toEqual({ l: 10, t: 20, r: 110, b: 60, cx: 60, cy: 40 })
  })
})

describe('routePath: orthogonal paths with rounded corners (FE3b row 6, the diagram)', () => {
  it('a straight line is a move and a line', () => {
    expect(routePath([[0, 0], [100, 0]])).toBe('M0.0 0.0L100.0 0.0')
  })
  it('a corner is cut with a quadratic of at most 12 units, so the bend stays round', () => {
    expect(routePath([[0, 0], [100, 0], [100, 100]])).toBe('M0.0 0.0L88.0 0.0Q100.0 0.0 100.0 12.0L100.0 100.0')
  })
  it('a corner on a short leg shrinks to half of it, never past the middle', () => {
    expect(routePath([[0, 0], [10, 0], [10, 100]])).toBe('M0.0 0.0L5.0 0.0Q10.0 0.0 10.0 5.0L10.0 100.0')
  })
})

describe('edgeSpecs: the topology of the mock (FE3b row 6, the diagram)', () => {
  const specs = edgeSpecs(BOXES)
  const byId = Object.fromEntries(specs.map((e) => [e.id, e]))

  it('has the twelve flows of the mock, numbered 1 to 12 in order', () => {
    expect(specs.map((e) => [e.n, e.id])).toEqual([
      [1, 'web-api'],
      [2, 'api-claude'],
      [3, 'api-crm'],
      [4, 'api-pg'],
      [5, 'pg-worker'],
      [6, 'worker-crm'],
      [7, 'worker-sms'],
      [8, 'worker-email'],
      [9, 'sms-api'],
      [10, 'email-api'],
      [11, 'sms-twilio'],
      [12, 'email-resend'],
    ])
  })

  it('names the two stations each flow joins, so a down station can colour its flows', () => {
    const ends = Object.fromEntries(specs.map((e) => [e.id, [e.from, e.to] as [NodeId, NodeId]]))
    expect(ends['web-api']).toEqual(['web', 'api'])
    expect(ends['api-crm']).toEqual(['api', 'crm'])
    expect(ends['pg-worker']).toEqual(['postgres', 'worker'])
    expect(ends['worker-sms']).toEqual(['worker', 'sms'])
    expect(ends['sms-api']).toEqual(['sms', 'api'])
    expect(ends['email-resend']).toEqual(['email', 'resend'])
  })

  it('draws web to api straight across, from the right edge of the one to the left edge of the other', () => {
    expect(byId['web-api']!.pts).toEqual([[BOXES.web.r, BOXES.web.cy], [BOXES.api.l, BOXES.api.cy]])
  })

  it('draws the requests of the worker to the two services into their left edges, and the reports back into the api', () => {
    const last = (id: string) => byId[id]!.pts.at(-1)!
    expect(last('worker-sms')[0]).toBe(BOXES.sms.l)
    expect(last('worker-email')[0]).toBe(BOXES.email.l)
    expect(last('sms-api')[1]).toBe(BOXES.api.b)
    expect(last('email-api')[1]).toBe(BOXES.api.b)
  })

  it('marks the kinds: sends solid and heavy, reports dashed, the call to Claude and the two providers outside', () => {
    expect(byId['worker-sms']!.kind).toBe('send')
    expect(byId['sms-api']!.kind).toBe('cb')
    expect(byId['api-claude']!.kind).toBe('ext')
    expect(byId['sms-twilio']!.kind).toBe('prod')
    expect(byId['web-api']!.kind).toBe('req')
  })

  it('places a numbered badge on each flow, on the segment and at the share along it that the mock chose', () => {
    const p0 = byId['web-api']!.pts[0]!
    expect(badgeAt(byId['web-api']!)).toEqual({ x: (p0[0] + byId['web-api']!.pts[1]![0]) / 2, y: p0[1] })
  })

  it('fences the internal network around everything that has no published port', () => {
    const z = zoneOf(BOXES)
    expect(z.x).toBe(Math.min(BOXES.crm.l, BOXES.postgres.l) - 12)
    expect(z.y).toBe(Math.min(BOXES.crm.t, BOXES.worker.t) - 14)
    expect(z.x + z.width).toBe(BOXES.sms.r + 12)
    expect(z.y + z.height).toBe(BOXES.email.b + 16)
    expect(z.labelY).toBe(z.y + z.height - 12)
  })
})

describe('pointAlong: where a label sits on a path', () => {
  const pts: Array<[number, number]> = [[0, 0], [100, 0], [100, 100]] // 200 long, one corner at its middle
  it('walks the polyline by length, so a share of 0.5 is the corner', () => {
    expect(pointAlong(pts, 0.5)).toEqual({ x: 100, y: 0 })
    expect(pointAlong(pts, 0.25)).toEqual({ x: 50, y: 0 })
    expect(pointAlong(pts, 0.75)).toEqual({ x: 100, y: 50 })
  })
  it('stays on the path for a share outside 0 to 1', () => {
    expect(pointAlong(pts, -1)).toEqual({ x: 0, y: 0 })
    expect(pointAlong(pts, 2)).toEqual({ x: 100, y: 100 })
  })
})
