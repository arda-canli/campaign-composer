import { describe, expect, it } from 'vitest'
import { channelRun, perSecond } from '@/test/liveFixtures'
import { plotOf, tableOf, type PlotInput } from './chart'

// FE6 row 5: the geometry of the throughput chart. The bars are the server's own series, in true time;
// the height of a bar is messages a second (a labelled ratio when a bucket is wider than a second).

const T0 = '2026-11-27T14:02:06Z'
const input = (over: Partial<PlotInput> = {}): PlotInput => ({
  runs: {
    sms: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 100, series: perSecond(T0, [0, 60, 100, 100, 40]) } }),
    email: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 90, series: perSecond(T0, [0, 90, 90, 90, 90, 90, 12]) } }),
  },
  channels: ['sms', 'email'],
  cap: { sms: 100, email: 100 },
  target: { sms: 90, email: 90 },
  width: 640,
  ...over,
})

describe('FE6 row 5: plotOf', () => {
  it('has a row per channel with one bar per bucket of the series', () => {
    const p = plotOf(input())
    expect(p.rows.map((r) => [r.channel, r.bars.length])).toEqual([['sms', 5], ['email', 7]])
  })

  it('a bar\'s rate is the bucket\'s count over its width in seconds', () => {
    const p = plotOf(input({ runs: { sms: channelRun({ rate: { bucket_seconds: 5, peak_per_second: 80, series: perSecond(T0, [400, 250, 10], 5) } }) }, channels: ['sms'] }))
    expect(p.rows[0]!.bars.map((b) => [b.n, b.rate])).toEqual([[400, 80], [250, 50], [10, 2]])
    expect(p.bucketSeconds).toBe(5)
  })

  it('both channels share one scale, so a bar means the same height in each', () => {
    const p = plotOf(input())
    const sms = p.rows[0]!.bars[2]! // 100 a second
    const email = p.rows[1]!.bars[2]! // 90 a second
    expect(sms.h).toBeGreaterThan(email.h)
    expect(sms.h / email.h).toBeCloseTo(100 / 90, 5)
    expect(p.rows[0]!.height).toBe(p.rows[1]!.height)
  })

  it('stands on its baseline and grows up: the top of a bar is the baseline less its height', () => {
    const r = plotOf(input()).rows[0]!
    for (const b of r.bars) expect(b.y + b.h).toBeCloseTo(r.baseline, 5)
    expect(r.bars[0]!.h).toBe(0)
  })

  it('draws the limit and the target as lines at their own height on the same scale, the limit above the target', () => {
    const r = plotOf(input()).rows[0]!
    expect(r.cap).toMatchObject({ value: 100 })
    expect(r.target).toMatchObject({ value: 90 })
    expect(r.cap!.y).toBeLessThan(r.target!.y)
    // a bar at the limit reaches the limit line
    expect(r.bars[2]!.y).toBeCloseTo(r.cap!.y, 5)
  })

  it('has no line for a limit it was not given, and gives each channel its own', () => {
    const p = plotOf(input({ cap: { sms: 100 }, target: {} }))
    expect(p.rows[1]!.cap).toBeNull()
    expect(p.rows[1]!.target).toBeNull()
    expect(p.rows[0]!.target).toBeNull()
    const own = plotOf(input({ cap: { sms: 100, email: 80 } }))
    expect(own.rows[1]!.cap).toMatchObject({ value: 80 })
  })

  it('marks a bar over the limit, and only that bar', () => {
    const p = plotOf(input({ runs: { sms: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 104, series: perSecond(T0, [100, 104, 99]) } }) }, channels: ['sms'] }))
    expect(p.rows[0]!.bars.map((b) => b.over)).toEqual([false, true, false])
  })

  it('makes room above the highest of the bars and the limits', () => {
    // A run that stays far below the limit still shows the limit line on the chart, not off the top of it.
    const quiet = plotOf(input({ runs: { sms: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 10, series: perSecond(T0, [10, 8]) } }) }, channels: ['sms'] }))
    expect(quiet.yMax).toBeGreaterThanOrEqual(100)
    expect(quiet.rows[0]!.cap!.y).toBeGreaterThanOrEqual(quiet.rows[0]!.top)
    const over = plotOf(input({ runs: { sms: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 250, series: perSecond(T0, [250]) } }) }, channels: ['sms'] }))
    expect(over.yMax).toBeGreaterThanOrEqual(250)
    expect(over.rows[0]!.bars[0]!.y).toBeGreaterThanOrEqual(over.rows[0]!.top)
  })

  it('puts the buckets on one time axis in true time: a channel that starts later starts further right', () => {
    const p = plotOf(input({ runs: { sms: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 50, series: perSecond(T0, [50, 50]) } }), email: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 50, series: perSecond('2026-11-27T14:02:08Z', [50, 50]) } }) } }))
    expect(p.rows[1]!.bars[0]!.x).toBeGreaterThan(p.rows[0]!.bars[0]!.x)
    expect(p.rows[1]!.bars[0]!.x - p.rows[0]!.bars[0]!.x).toBeCloseTo(2 * (p.rows[0]!.bars[1]!.x - p.rows[0]!.bars[0]!.x), 5)
    expect(p.start).toBe('2026-11-27T14:02:06.000Z')
    expect(p.end).toBe('2026-11-27T14:02:10.000Z')
  })

  it('keeps every bar inside the plot, and no bar thinner than a pixel', () => {
    const many = perSecond(T0, Array.from({ length: 900 }, (_, i) => i % 100))
    const p = plotOf(input({ runs: { sms: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 99, series: many } }) }, channels: ['sms'], width: 600 }))
    const r = p.rows[0]!
    expect(Math.min(...r.bars.map((b) => b.x))).toBeGreaterThanOrEqual(p.left)
    expect(Math.max(...r.bars.map((b) => b.x + b.w))).toBeLessThanOrEqual(p.width - p.right + 0.001)
    expect(Math.min(...r.bars.map((b) => b.w))).toBeGreaterThanOrEqual(1)
  })

  it('a channel with nothing sent (null) has no row, and no series at all has no rows or axis', () => {
    expect(plotOf(input({ runs: { sms: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 5, series: perSecond(T0, [5]) } }), email: null } })).rows.map((r) => r.channel)).toEqual(['sms'])
    const none = plotOf(input({ runs: { sms: channelRun(), email: channelRun() } }))
    expect(none.rows).toEqual([])
    expect(none.ticks).toEqual([])
    expect(none.start).toBeNull()
  })

  it('labels the axis in real times, first and last at the ends of the data', () => {
    const p = plotOf(input())
    expect(p.ticks[0]).toMatchObject({ t: '2026-11-27T14:02:06.000Z' })
    expect(p.ticks[0]!.x).toBeCloseTo(p.left, 5)
    expect(p.ticks.at(-1)!.x).toBeCloseTo(p.width - p.right, 5)
    expect(p.ticks.length).toBeLessThanOrEqual(7)
  })
})

describe('FE6 row 5: tableOf', () => {
  it('has a row for every second any channel has, with each channel\'s rate in it', () => {
    const rows = tableOf(input().runs)
    expect(rows).toHaveLength(7)
    expect(rows[1]).toEqual({ t: '2026-11-27T14:02:07.000Z', sms: 60, email: 90 })
    expect(rows[6]).toEqual({ t: '2026-11-27T14:02:12.000Z', sms: null, email: 12 })
  })

  it('divides a wide bucket into its per-second rate, one decimal at most', () => {
    const rows = tableOf({ sms: channelRun({ rate: { bucket_seconds: 5, peak_per_second: 80, series: perSecond(T0, [400, 251], 5) } }) })
    expect(rows.map((r) => r.sms)).toEqual([80, 50.2])
    expect(tableOf({ sms: channelRun({ rate: { bucket_seconds: 3, peak_per_second: 34, series: perSecond(T0, [100], 3) } }) })[0]!.sms).toBe(33.3)
  })

  it('lists the seconds in time order whichever channel started first', () => {
    const rows = tableOf({
      sms: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 5, series: perSecond('2026-11-27T14:02:08Z', [5, 5]) } }),
      email: channelRun({ rate: { bucket_seconds: 1, peak_per_second: 5, series: perSecond(T0, [5, 5]) } }),
    })
    expect(rows.map((r) => r.t)).toEqual(['2026-11-27T14:02:06.000Z', '2026-11-27T14:02:07.000Z', '2026-11-27T14:02:08.000Z', '2026-11-27T14:02:09.000Z'])
  })

  it('is empty without series', () => {
    expect(tableOf({ sms: null, email: channelRun() })).toEqual([])
  })
})
