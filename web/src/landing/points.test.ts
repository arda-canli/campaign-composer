// FE8 rows 2 and 4: the audience cloud's data. 5,000 customers as points on a disc, the audience
// the nearest ones to a focus, narrowing in nested steps, and the channel split of the final
// audience exactly the example's. All of it from a seed, so the picture is the same every time.
import { describe, expect, it } from 'vitest'
import { EXAMPLE } from './example'
import { buildCloud, CLASS, classOf, litCounts, POINT_COUNT, sendRanks } from './points'

const cloud = buildCloud()
const { audience: a, levels } = EXAMPLE

describe('the cloud is the whole customer base, on a disc', () => {
  it('has a point per customer, the 5,000 of the example', () => {
    expect(POINT_COUNT).toBe(EXAMPLE.population)
    expect(cloud.count).toBe(POINT_COUNT)
    expect(cloud.x).toHaveLength(POINT_COUNT)
    expect(cloud.z).toHaveLength(POINT_COUNT)
  })

  it('keeps every point inside the unit disc (a little over at the rim, which is the mock\'s jitter), none stacked at the centre', () => {
    let far = 0
    for (let i = 0; i < cloud.count; i++) {
      const r = Math.hypot(cloud.x[i]!, cloud.z[i]!)
      expect(r).toBeLessThanOrEqual(1.1)
      if (r > 0.5) far++
    }
    // an even spread has three quarters of its points beyond half the radius
    expect(far / cloud.count).toBeGreaterThan(0.65)
  })

  it('is the same picture every time from the same seed, and another one from another', () => {
    const again = buildCloud()
    expect(Array.from(again.x.slice(0, 20))).toEqual(Array.from(cloud.x.slice(0, 20)))
    expect(Array.from(buildCloud(7).x.slice(0, 20))).not.toEqual(Array.from(cloud.x.slice(0, 20)))
  })

  it('ranks every customer once: order and rank are inverse permutations', () => {
    const seen = new Set<number>()
    for (let r = 0; r < cloud.count; r++) {
      const id = cloud.order[r]!
      expect(cloud.rank[id]).toBe(r)
      seen.add(id)
    }
    expect(seen.size).toBe(cloud.count)
  })
})

describe('the audience narrows in nested steps', () => {
  it('lights as many points as the level says, whatever level', () => {
    for (const n of levels) expect(litCounts(cloud, n, false).lit).toBe(n)
  })

  it('every smaller audience is inside the bigger one: a rule only ever removes people', () => {
    for (let i = 1; i < levels.length; i++) {
      for (let id = 0; id < cloud.count; id += 7) {
        if (cloud.rank[id]! < levels[i]!) expect(cloud.rank[id]!, `customer ${id}`).toBeLessThan(levels[i - 1]!)
      }
    }
  })

  it('the audience gathers around a focus: its points are nearer the centre of the audience than the rest are', () => {
    const lit = (id: number) => cloud.rank[id]! < a.people
    let near = 0
    let nearN = 0
    let far = 0
    let farN = 0
    for (let id = 0; id < cloud.count; id++) {
      const d = Math.hypot(cloud.x[id]! - 0.16, cloud.z[id]! - 0.3)
      if (lit(id)) {
        near += d
        nearN++
      } else {
        far += d
        farN++
      }
    }
    expect(near / nearN).toBeLessThan((far / farN) * 0.75)
  })
})

describe('the final audience is split by channel as the example says', () => {
  it('the legend\'s groups: 786 both, 316 SMS only, 182 email only, 3,716 outside', () => {
    const c = litCounts(cloud, a.people, true)
    expect(c).toEqual({ both: a.both, sms: a.smsOnly, email: a.emailOnly, lit: 0, ground: a.outside })
    expect(c.both + c.sms + c.email + c.ground).toBe(EXAMPLE.population)
  })

  it('before the consent chip the audience is one colour (lit, not yet split)', () => {
    const c = litCounts(cloud, levels[3]!, false)
    expect(c).toEqual({ both: 0, sms: 0, email: 0, lit: levels[3], ground: EXAMPLE.population - levels[3]! })
  })

  it('a customer keeps its channel: the class of a point is its own, not its place in a count', () => {
    const id = cloud.order[0]!
    expect(classOf(cloud, id, a.people, true)).toBe(classOf(cloud, id, a.people, true))
    expect([CLASS.sms, CLASS.email, CLASS.both]).toContain(classOf(cloud, id, a.people, true))
    expect(classOf(cloud, id, a.people, false)).toBe(CLASS.lit)
    expect(classOf(cloud, cloud.order[cloud.count - 1]!, a.people, true)).toBe(CLASS.ground)
  })

  it('send order: SMS has 1,102 customers to send to and email 968, each ranked once, from the side facing the gates', () => {
    for (const [channel, n] of [['sms', a.sms], ['email', a.email]] as const) {
      const ranks = sendRanks(cloud, channel)
      const taken = Array.from(ranks).filter((r) => r >= 0).sort((p, q) => p - q)
      expect(taken).toEqual(Array.from({ length: n }, (_, i) => i))
    }
    const smsRanks = sendRanks(cloud, 'sms')
    const first = smsRanks.indexOf(0)
    const last = smsRanks.indexOf(a.sms - 1)
    expect(cloud.x[first]!).toBeGreaterThan(cloud.x[last]!)
  })
})
