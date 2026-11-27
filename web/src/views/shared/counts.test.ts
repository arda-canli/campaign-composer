import { describe, expect, it } from 'vitest'
import { stateCounts } from '@/test/fixtures'
import { deliveredPercent, sentOf, totalOf } from './counts'

describe('what counts as sent (FE3b row 1)', () => {
  it('is what the provider took: accepted, delivered and undelivered; never queued, sending, failed or skipped', () => {
    const t = stateCounts({ queued: 5, sending: 4, accepted: 3, delivered: 20, undelivered: 2, failed: 7, skipped: 9 })
    expect(sentOf(t)).toBe(25)
    expect(totalOf(t)).toBe(50)
  })
  it('delivered percent is delivered over sent, one decimal; none when nothing was sent', () => {
    expect(deliveredPercent(stateCounts({ delivered: 4117, accepted: 93 }))).toBe('97.8%')
    expect(deliveredPercent(stateCounts({ delivered: 1, accepted: 0 }))).toBe('100.0%')
    expect(deliveredPercent(stateCounts({ skipped: 3 }))).toBeNull()
  })
})
