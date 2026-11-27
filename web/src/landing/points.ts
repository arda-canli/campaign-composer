// The audience cloud's data (D-019): the customer base as points on a disc, and which of them
// the rule reaches. The mock's 2D field and this three.js scene draw the same layout, from the
// same seed, so it does not matter to the numbers which one a visitor gets.
//
// A customer is a point on the unit disc (a sunflower spread with a little noise). The audience is
// the points nearest a focus, with noise, so it gathers in one part of the disc and a wider rule
// visibly spreads it. The points are ranked once by that nearness: the audience of any size is the
// first n of the ranking, so each narrower audience is inside the wider one, as a rule that only
// ever removes people must be. The final audience's channels are assigned once and kept: a
// customer's channel does not change when the count does.
import { EXAMPLE } from './example'
import { FOCUS } from './focus'

export const POINT_COUNT = EXAMPLE.population

/** Class codes: what a point is, which the shader maps to a colour. */
export const CLASS = { ground: 0, sms: 1, email: 2, both: 3, lit: 4 } as const

export interface Cloud {
  count: number
  /** Position on the unit disc. */
  x: Float32Array
  z: Float32Array
  /** Customer ids, nearest the focus first: the audience of size n is order[0..n). */
  order: Uint16Array
  /** Inverse of order: a customer's place in it. */
  rank: Uint16Array
  /** Of the final audience, each one's channel: 0 not in it, else CLASS.sms (SMS only), CLASS.email (email only) or CLASS.both. */
  channel: Uint8Array
  /** Seconds a customer waits before its change shows, so a re-count ripples out from the focus. */
  delay: Float32Array
}

// A small seeded generator (mulberry32), so the picture is reproducible and a test can pin it.
function mulberry(seed: number): () => number {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

const GOLDEN_ANGLE = 2.39996323

export function buildCloud(seed = 20261125): Cloud {
  const n = POINT_COUNT
  const rnd = mulberry(seed)
  const x = new Float32Array(n)
  const z = new Float32Array(n)
  const key = new Float32Array(n)
  const u = new Float32Array(n)
  const delay = new Float32Array(n)
  for (let i = 0; i < n; i++) {
    const angle = i * GOLDEN_ANGLE + (rnd() - 0.5) * 0.35
    const r = Math.sqrt((i + 0.5) / n) * (0.96 + rnd() * 0.06)
    x[i] = Math.cos(angle) * r
    z[i] = Math.sin(angle) * r
    const dist = Math.hypot(x[i]! - FOCUS[0], z[i]! - FOCUS[1])
    key[i] = dist * 0.7 + rnd() * 0.62
    u[i] = rnd()
    delay[i] = dist * 0.35 + u[i]! * 0.06
  }
  const ids = Array.from({ length: n }, (_, i) => i).sort((p, q) => key[p]! - key[q]!)
  const order = Uint16Array.from(ids)
  const rank = new Uint16Array(n)
  order.forEach((id, r) => (rank[id] = r))

  // The final audience: both, SMS only, email only, in a random order within it.
  const { both, smsOnly } = EXAMPLE.audience
  const channel = new Uint8Array(n)
  Array.from(order.subarray(0, EXAMPLE.audience.people))
    .sort((p, q) => u[p]! - u[q]!)
    .forEach((id, k) => {
      channel[id] = k < both ? CLASS.both : k < both + smsOnly ? CLASS.sms : CLASS.email
    })
  return { count: n, x, z, order, rank, channel, delay }
}

/** What customer `id` is when the audience is the first `lit` of the ranking, and the channel split is shown or not. */
export function classOf(cloud: Cloud, id: number, lit: number, coloured: boolean): number {
  if (cloud.rank[id]! >= lit) return CLASS.ground
  return coloured ? cloud.channel[id]! || CLASS.lit : CLASS.lit
}

/** How many points are of each class, for the legend to check against. */
export function litCounts(cloud: Cloud, lit: number, coloured: boolean): { ground: number; lit: number; sms: number; email: number; both: number } {
  const out = { ground: 0, lit: 0, sms: 0, email: 0, both: 0 }
  for (let id = 0; id < cloud.count; id++) {
    const c = classOf(cloud, id, lit, coloured)
    if (c === CLASS.ground) out.ground++
    else if (c === CLASS.sms) out.sms++
    else if (c === CLASS.email) out.email++
    else if (c === CLASS.both) out.both++
    else out.lit++
  }
  return out
}

/**
 * The order the final audience leaves in, per channel: -1 for a customer who is not sent to on it,
 * else 0, 1, 2 from the side of the disc that faces the gates (the right), as the mock's queue drains.
 */
export function sendRanks(cloud: Cloud, channel: 'sms' | 'email'): Int16Array {
  const ranks = new Int16Array(cloud.count).fill(-1)
  const mine = channel === 'sms' ? [CLASS.sms, CLASS.both] : [CLASS.email, CLASS.both]
  const ids: number[] = []
  for (let id = 0; id < cloud.count; id++) if ((mine as number[]).includes(cloud.channel[id]!)) ids.push(id)
  ids.sort((p, q) => cloud.x[q]! - cloud.x[p]!)
  ids.forEach((id, r) => (ranks[id] = r))
  return ranks
}
