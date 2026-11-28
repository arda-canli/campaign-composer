// The geometry of the stack diagram, ported from the approved mock (app-system.html): given the
// boxes of the stations on the page, where each flow runs. Pure, so it is tested with made-up
// boxes; the component only measures the real ones.

import { m } from './messages'

export type NodeId = 'web' | 'api' | 'claude' | 'crm' | 'postgres' | 'worker' | 'sms' | 'email' | 'twilio' | 'resend'

export interface Box {
  l: number
  t: number
  r: number
  b: number
  cx: number
  cy: number
}
export type Boxes = Record<NodeId, Box>

/** req: a request; send: the send itself; cb: a signed delivery report; ext: a call that leaves the machine; prod: a provider behind a service. */
export type EdgeKind = 'req' | 'send' | 'cb' | 'ext' | 'prod'

export interface EdgeSpec {
  id: string
  /** The flow's number in the list under the map. */
  n: number
  kind: EdgeKind
  from: NodeId
  to: NodeId
  label: string
  /** Where along the path the label sits, 0 to 1. */
  labelAt: number
  /** [index of the segment, share along it] where the numbered badge sits. */
  badge: readonly [number, number]
  pts: Array<[number, number]>
}

export const boxOf = (l: number, t: number, w: number, h: number): Box => ({ l, t, r: l + w, b: t + h, cx: l + w / 2, cy: t + h / 2 })

const CORNER = 12
const f = (n: number) => n.toFixed(1)

/** M/L/Q path through the points with each corner cut round, but never further than half of a short leg. */
export function routePath(pts: ReadonlyArray<readonly [number, number]>): string {
  const first = pts[0]!
  let d = `M${f(first[0])} ${f(first[1])}`
  for (let i = 1; i < pts.length; i++) {
    const p = pts[i]!
    const prev = pts[i - 1]!
    const next = pts[i + 1]
    if (!next) {
      d += `L${f(p[0])} ${f(p[1])}`
      break
    }
    const inx = Math.sign(p[0] - prev[0])
    const iny = Math.sign(p[1] - prev[1])
    const ox = Math.sign(next[0] - p[0])
    const oy = Math.sign(next[1] - p[1])
    const r1 = Math.min(CORNER, Math.abs(p[0] - prev[0]) / 2 || CORNER, Math.abs(p[1] - prev[1]) / 2 || CORNER)
    const r2 = Math.min(CORNER, Math.abs(next[0] - p[0]) / 2 || CORNER, Math.abs(next[1] - p[1]) / 2 || CORNER)
    const r = Math.min(r1, r2)
    d += `L${f(p[0] - inx * r)} ${f(p[1] - iny * r)}Q${f(p[0])} ${f(p[1])} ${f(p[0] + ox * r)} ${f(p[1] + oy * r)}`
  }
  return d
}

/**
 * The point a share (0 to 1) of the way along the path, measured on the straight legs: the
 * rounded corners are a few units and a label does not need them. The SVG could measure the real
 * curve, but not under test, and not before the path is on the page.
 */
export function pointAlong(pts: ReadonlyArray<readonly [number, number]>, share: number): { x: number; y: number } {
  const legs = pts.slice(1).map((p, i) => ({ from: pts[i]!, to: p, len: Math.hypot(p[0] - pts[i]![0], p[1] - pts[i]![1]) }))
  const total = legs.reduce((sum, l) => sum + l.len, 0)
  let left = Math.min(1, Math.max(0, share)) * total
  for (const { from, to, len } of legs) {
    if (left <= len && len > 0) return { x: from[0] + ((to[0] - from[0]) * left) / len, y: from[1] + ((to[1] - from[1]) * left) / len }
    left -= len
  }
  const end = pts[pts.length - 1]!
  return { x: end[0], y: end[1] }
}

/** Where the numbered badge of a flow sits. */
export function badgeAt(e: EdgeSpec): { x: number; y: number } {
  const [seg, share] = e.badge
  const p0 = e.pts[seg]!
  const p1 = e.pts[seg + 1]!
  return { x: p0[0] + (p1[0] - p0[0]) * share, y: p0[1] + (p1[1] - p0[1]) * share }
}

/** The dashed fence of the internal network: everything without a published port (only web publishes one). */
export function zoneOf(B: Boxes) {
  const x = Math.min(B.crm.l, B.postgres.l) - 12
  const y = Math.min(B.crm.t, B.worker.t) - 14
  const width = B.sms.r + 12 - x
  const height = B.email.b + 16 - y
  return { x, y, width, height, labelX: x + 14, labelY: y + height - 12 }
}

export function edgeSpecs(B: Boxes): EdgeSpec[] {
  // The gutter between the api row and the worker row, where the long flows run; and the lane under the worker.
  const gy = (B.api.b + B.worker.t) / 2
  const gx = (B.worker.r + B.sms.l) / 2
  const under = B.worker.b + 28
  const edge = (
    n: number,
    id: string,
    kind: EdgeKind,
    from: NodeId,
    to: NodeId,
    badge: readonly [number, number],
    pts: Array<[number, number]>,
    label = '',
    labelAt = 0.5,
  ): EdgeSpec => ({ id, n, kind, from, to, label, labelAt, badge, pts })
  return [
    edge(1, 'web-api', 'req', 'web', 'api', [0, 0.5], [[B.web.r, B.web.cy], [B.api.l, B.api.cy]]),
    edge(2, 'api-claude', 'ext', 'api', 'claude', [0, 0.12], [[B.api.r, B.api.cy - 14], [B.claude.l, B.api.cy - 14]], m().edges.messagesApi, 0.55),
    edge(3, 'api-crm', 'req', 'api', 'crm', [1, 0.55], [[B.api.l + 26, B.api.b], [B.api.l + 26, gy - 6], [B.crm.cx, gy - 6], [B.crm.cx, B.crm.t]]),
    edge(4, 'api-pg', 'req', 'api', 'postgres', [0, 0.5], [[B.api.cx - 8, B.api.b], [B.api.cx - 8, B.postgres.t]]),
    edge(5, 'pg-worker', 'req', 'postgres', 'worker', [0, 0.5], [[B.postgres.r, B.postgres.cy], [B.worker.l, B.postgres.cy]]),
    edge(6, 'worker-crm', 'req', 'worker', 'crm', [1, 0.12], [[B.worker.cx - 24, B.worker.b], [B.worker.cx - 24, under], [B.crm.cx + 24, under], [B.crm.cx + 24, B.crm.b]], m().edges.consent, 0.5),
    edge(7, 'worker-sms', 'send', 'worker', 'sms', [0, 0.5], [[B.worker.r, B.sms.cy - 10], [B.sms.l, B.sms.cy - 10]]),
    edge(8, 'worker-email', 'send', 'worker', 'email', [1, 0.55], [[B.worker.r - 34, B.worker.b], [B.worker.r - 34, B.email.cy - 10], [B.email.l, B.email.cy - 10]]),
    edge(9, 'sms-api', 'cb', 'sms', 'api', [1, 0.2], [[B.sms.cx - 22, B.sms.t], [B.sms.cx - 22, gy + 4], [B.api.r - 34, gy + 4], [B.api.r - 34, B.api.b]], m().edges.reports, 0.5),
    edge(10, 'email-api', 'cb', 'email', 'api', [1, 0.62], [[B.email.l, B.email.cy + 14], [gx, B.email.cy + 14], [gx, gy + 4], [B.api.r - 34, gy + 4], [B.api.r - 34, B.api.b]]),
    edge(11, 'sms-twilio', 'prod', 'sms', 'twilio', [0, 0.5], [[B.sms.r, B.twilio.cy], [B.twilio.l, B.twilio.cy]]),
    edge(12, 'email-resend', 'prod', 'email', 'resend', [0, 0.5], [[B.email.r, B.resend.cy], [B.resend.l, B.resend.cy]]),
  ]
}

export const NODE_IDS: readonly NodeId[] = ['web', 'api', 'claude', 'crm', 'postgres', 'worker', 'sms', 'email', 'twilio', 'resend']

/** Which two stations each flow joins. It does not depend on where the boxes are, so it is read off a layout of empty ones. */
export const EDGE_ENDS: ReadonlyArray<Pick<EdgeSpec, 'id' | 'from' | 'to'>> = edgeSpecs(Object.fromEntries(NODE_IDS.map((id) => [id, boxOf(0, 0, 0, 0)])) as Boxes).map(({ id, from, to }) => ({ id, from, to }))
