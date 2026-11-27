import { describe, expect, it } from 'vitest'
import { channelRun } from '@/test/liveFixtures'
import { emailRun, smsRun } from '@/test/reportFixtures'
import { averagePerSecond, drainMs, durationText, figuresOf, latencyText, rateText, statesOf, totalDrainMs } from './figures'

// FE7 rows 2 and 3: the arithmetic of the report, every figure a server number or a labelled sum or ratio of two.

describe('FE7 row 3: figuresOf, the funnel of one channel', () => {
  it('reads the funnel of the approved mock: 1,102 queued, 3 skipped, 9 failed at send, 1,090 sent, 14 undelivered, 1,076 delivered', () => {
    expect(figuresOf(smsRun())).toEqual({
      total: 1102, skipped: 3, waiting: 0, failed: 9, sent: 1090, awaiting: 0, delivered: 1076, undelivered: 14, final: 1102, consistent: true,
    })
  })

  it('sent is what a provider accepted (accepted + delivered + undelivered): never a failed message, never a skipped one', () => {
    const f = figuresOf(channelRun({ total: 100, states: { queued: 30, sending: 5, accepted: 10, delivered: 40, undelivered: 4, failed: 6, skipped: 5 } }))
    expect(f.sent).toBe(10 + 40 + 4)
    expect(f.waiting).toBe(35)
    expect(f.awaiting).toBe(10)
    expect(f.final).toBe(40 + 4 + 6 + 5)
  })

  it('the funnel sums: what was queued is the skipped, the waiting, the failed and the sent', () => {
    const f = figuresOf(channelRun({ total: 100, states: { queued: 30, sending: 5, accepted: 10, delivered: 40, undelivered: 4, failed: 6, skipped: 5 } }))
    expect(f.skipped + f.waiting + f.failed + f.sent).toBe(f.total)
    const mock = figuresOf(smsRun())
    expect(mock.skipped + mock.waiting + mock.failed + mock.sent).toBe(mock.total)
  })

  it('has the states of the server with a zero for each it left out', () => {
    expect(statesOf(channelRun({ total: 3, states: { delivered: 3 } }))).toEqual({ queued: 0, sending: 0, accepted: 0, delivered: 3, undelivered: 0, failed: 0, skipped: 0 })
  })

  it('a state the server left out is zero, not missing', () => {
    const f = figuresOf(channelRun({ total: 3, states: { delivered: 3 } }))
    expect(f).toMatchObject({ skipped: 0, waiting: 0, sent: 3, failed: 0, final: 3, consistent: true })
  })

  it('says when the states do not add up to the total, so a claim can refuse to call that "every message has a final state"', () => {
    expect(figuresOf(channelRun({ total: 10, states: { delivered: 9 } })).consistent).toBe(false)
  })
})

describe('FE7 row 2: time to drain, the average and the peak', () => {
  it('drains from the first acceptance to the last', () => {
    expect(drainMs(smsRun())).toBe(12000)
    expect(drainMs(emailRun())).toBe(9700)
  })

  it('has no drain until there are two moments to take it between', () => {
    expect(drainMs(channelRun({ timing: { first_queued: null, first_accepted: null, last_accepted: null, last_finished: null } }))).toBeNull()
    expect(drainMs(channelRun({ timing: { first_queued: null, first_accepted: '2026-11-27T14:02:06Z', last_accepted: null, last_finished: null } }))).toBeNull()
  })

  it('the whole campaign drains from the first acceptance of any channel to the last of any', () => {
    expect(totalDrainMs([smsRun(), emailRun()])).toBe(12000)
    const later = emailRun({ timing: { first_queued: null, first_accepted: '2026-11-27T14:02:07.2Z', last_accepted: '2026-11-27T14:02:21.2Z', last_finished: null } })
    expect(totalDrainMs([smsRun(), later])).toBe(15000)
    expect(totalDrainMs([])).toBeNull()
  })

  it('is written the way a person reads it: seconds to a tenth, then minutes, then hours', () => {
    expect([12000, 9700, 450, 0].map(durationText)).toEqual(['12.0 s', '9.7 s', '0.5 s', '0.0 s'])
    expect([60000, 90000, 3_540_000].map(durationText)).toEqual(['1.0 min', '1.5 min', '59.0 min'])
    expect(durationText(5_400_000)).toBe('1.5 h')
  })

  it('the average is what was sent over the time it took, and is unknown without a time', () => {
    expect(averagePerSecond(1099, 12000)).toBeCloseTo(91.58, 2)
    expect(averagePerSecond(968, 9700)).toBeCloseTo(99.79, 2)
    expect(averagePerSecond(10, null)).toBeNull()
    expect(averagePerSecond(10, 0)).toBeNull()
  })

  it('a rate is whole when it is whole and to a tenth when it is not', () => {
    expect([100, 91.58, 99.79, 0.04, 1234.56].map(rateText)).toEqual(['100/s', '91.6/s', '99.8/s', '0/s', '1,234.6/s'])
  })
})

describe('FE7 row 3: latency', () => {
  it('names the median, the 95th percentile and the slowest, in milliseconds up to a second and seconds after', () => {
    expect(latencyText({ n: 1090, p50: 140, p95: 620, max: 1840 })).toBe('p50 140 ms · p95 620 ms · max 1.8 s')
  })

  it('says there is nothing to measure rather than showing a zero', () => {
    expect(latencyText({ n: 0, p50: null, p95: null, max: null })).toBe('none yet')
  })
})
