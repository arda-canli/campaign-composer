// The audience constellation in follow mode (FE2c row 4). The picture itself (the layout, the
// ripple of setLit, the stats) is the replay's and is covered, frame by frame against the
// approved source, in constellation.test.ts. What follow adds is the translation from the real
// numbers of an `audience` event to what the picture can show: it represents the audience, it
// does not enumerate it, and the legend keeps the real numbers.
import { describe, expect, it } from 'vitest'
import { audienceDots, CONSTELLATION_MAX_DOTS } from './constellation'

describe('audienceDots: the real numbers become dots (row 4)', () => {
  it('the gallery audience on the gallery plane: one dot a customer, the numbers exact', () => {
    const d = audienceDots({ total: 1284, sms: 1102, email: 968, both: 786, population: 5000 })
    expect(d).toEqual({
      dots: 5000,
      lit: 1284,
      sms: 1102,
      email: 968,
      both: 786,
      legend: { sms: 1102, email: 968, both: 786, smsOnly: 316, emailOnly: 182, noConsent: 0, out: 3716 },
    })
  })

  it('without a population the plane is the default 5,000 and the legend has no "not in audience"', () => {
    const d = audienceDots({ total: 1284, sms: 1102, email: 968, both: 786 })
    expect(d.dots).toBe(CONSTELLATION_MAX_DOTS)
    expect(d.lit).toBe(1284)
    expect(d.legend.out).toBeNull()
    expect(d.legend).toMatchObject({ both: 786, smsOnly: 316, emailOnly: 182 })
  })

  it('a population bigger than the plane is represented, not enumerated: dots are capped, the share is kept, the legend stays real', () => {
    const d = audienceDots({ total: 30_000, sms: 24_000, email: 15_000, both: 9000, population: 120_000 })
    expect(d.dots).toBe(5000)
    expect(d.lit).toBe(1250) // 30,000 of 120,000 is a quarter of the plane
    expect(d.sms).toBe(1000) // 24,000 of 30,000 is 80% of the lit dots
    expect(d.email).toBe(625)
    expect(d.both).toBe(375) // and 9,000 of 30,000 is 30% of them
    expect(d.legend).toEqual({ sms: 24_000, email: 15_000, both: 9000, smsOnly: 15_000, emailOnly: 6000, noConsent: 0, out: 90_000 })
  })

  it('a population smaller than the cap has one dot each', () => {
    const d = audienceDots({ total: 80, sms: 60, email: 50, population: 400 })
    expect(d).toMatchObject({ dots: 400, lit: 80, sms: 60, email: 50 })
  })

  it('a custom cap', () => {
    const d = audienceDots({ total: 500, sms: 500, email: 0, population: 2000 }, 1000)
    expect(d).toMatchObject({ dots: 1000, lit: 250, sms: 250, email: 0 })
  })

  it('people with no consent on either channel are a group of their own, in the legend', () => {
    const d = audienceDots({ total: 100, sms: 30, email: 20, both: 0, population: 1000 })
    expect(d.legend).toEqual({ sms: 30, email: 20, both: 0, smsOnly: 30, emailOnly: 20, noConsent: 50, out: 900 })
    expect(d.lit).toBe(100)
  })

  it('a count that drops lights fewer dots, and one that rises lights more, with the shares kept', () => {
    const a = audienceDots({ total: 1284, sms: 1102, email: 968, population: 5000 })
    const fewer = audienceDots({ total: 590, sms: 506, email: 445, population: 5000 })
    const more = audienceDots({ total: 4650, sms: 3990, email: 3506, population: 5000 })
    expect(fewer.lit).toBeLessThan(a.lit)
    expect(more.lit).toBeGreaterThan(a.lit)
    expect(more.legend.out).toBe(350)
  })

  it('a tiny audience still lights one dot, so it does not look empty; an empty one lights none', () => {
    expect(audienceDots({ total: 3, sms: 3, email: 1, population: 1_000_000 })).toMatchObject({ dots: 5000, lit: 1 })
    expect(audienceDots({ total: 0, sms: 0, email: 0, both: 0, population: 5000 })).toMatchObject({ lit: 0, sms: 0, email: 0, both: 0, legend: { both: 0, smsOnly: 0, emailOnly: 0, noConsent: 0, out: 5000 } })
  })

  it('cleans numbers that cannot be: fractions, negatives, NaN, a channel bigger than the audience, an audience bigger than the population', () => {
    expect(audienceDots({ total: 10.9, sms: 99, email: -4, both: 0, population: 100 })).toMatchObject({ lit: 10, sms: 10, email: 0, legend: { both: 0, smsOnly: 10, emailOnly: 0, noConsent: 0, out: 90 } })
    expect(audienceDots({ total: Number.NaN, sms: Number.NaN, email: Number.NaN })).toMatchObject({ lit: 0, sms: 0, email: 0 })
    // The audience cannot be more people than there are: the population is at least the audience.
    expect(audienceDots({ total: 700, sms: 100, email: 100, population: 500 })).toMatchObject({ dots: 700, lit: 700, legend: { out: 0 } })
  })

  it('the dots of each channel never add up to more than the lit ones', () => {
    for (const [total, sms, email, population] of [[1284, 1102, 968, 5000], [7, 7, 7, 9], [30_000, 29_999, 29_999, 77_777], [1, 1, 1, 100_000]] as const) {
      const d = audienceDots({ total, sms, email, population })
      expect(d.sms).toBeLessThanOrEqual(d.lit)
      expect(d.email).toBeLessThanOrEqual(d.lit)
      expect(d.lit).toBeLessThanOrEqual(d.dots)
    }
  })

})

// T15: the legend of an audience is exact only with the overlap the CRM counted. Without it,
// sms + email - total is a lower bound, which says nothing about how many have only one channel.
describe('audienceDots: the exact overlap (T15)', () => {
  it('splits the audience into four exact groups that add up to the audience', () => {
    // 1,000 people, 800 on SMS, 900 on email, 750 on both: 50 SMS only, 150 email only, 50 neither.
    // The lower bound would have said 700 on both.
    const d = audienceDots({ total: 1000, sms: 800, email: 900, both: 750, population: 5000 })
    expect(d.legend).toEqual({ sms: 800, email: 900, both: 750, smsOnly: 50, emailOnly: 150, noConsent: 50, out: 4000 })
    expect(d.legend.both! + d.legend.smsOnly! + d.legend.emailOnly! + d.legend.noConsent!).toBe(1000)
  })

  it('splits the dots in proportion to the exact groups, whatever share of the audience is drawn', () => {
    // A quarter of 120,000 customers is lit: each exact group keeps its share of the lit dots.
    const d = audienceDots({ total: 30_000, sms: 24_000, email: 21_000, both: 18_000, population: 120_000 })
    expect([d.lit, d.sms, d.email, d.both]).toEqual([1250, 1000, 875, 750])
    // 750 both, 250 SMS only, 125 email only, and 125 of the 1,250 with neither: exactly the shares of the real groups.
    const both = d.both!
    expect([both, d.sms - both, d.email - both, d.lit - d.sms - d.email + both]).toEqual([750, 250, 125, 125])
  })

  it('an overlap of zero is an overlap, not an unknown one', () => {
    const d = audienceDots({ total: 100, sms: 30, email: 20, both: 0, population: 1000 })
    expect(d.both).toBe(0)
    expect(d.legend).toMatchObject({ both: 0, smsOnly: 30, emailOnly: 20, noConsent: 50 })
  })

  it('holds an overlap that cannot be to what sms, email and the audience allow', () => {
    // 100 people, 60 on SMS, 70 on email: between 30 and 60 have both.
    expect(audienceDots({ total: 100, sms: 60, email: 70, both: 5 }).legend).toMatchObject({ both: 30, smsOnly: 30, emailOnly: 40, noConsent: 0 })
    expect(audienceDots({ total: 100, sms: 60, email: 70, both: 99 }).legend).toMatchObject({ both: 60, smsOnly: 0, emailOnly: 10, noConsent: 30 })
  })

  it('without the overlap the legend has the audience, SMS, email and who is out, and no derived count', () => {
    for (const both of [undefined, null]) {
      const d = audienceDots({ total: 1284, sms: 1102, email: 968, both, population: 5000 })
      expect(d.legend).toEqual({ sms: 1102, email: 968, both: null, smsOnly: null, emailOnly: null, noConsent: null, out: 3716 })
      expect(d.both).toBeNull()
    }
  })

  it('without the overlap the dots are still drawn, from the lower bound: it is a picture, and the legend shows no count of it', () => {
    const d = audienceDots({ total: 1284, sms: 1102, email: 968, population: 5000 })
    expect([d.lit, d.sms, d.email]).toEqual([1284, 1102, 968])
  })
})

