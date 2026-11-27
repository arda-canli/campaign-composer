import { describe, expect, it } from 'vitest'
import type { CampaignStatus, ChannelPacing, StateCounts } from '@/api'
import { stateCounts } from '@/test/fixtures'
import { paused, running } from '@/test/liveFixtures'
import { clockTimeMs } from '@/utils/time'
import { pressOf, ticketState } from './press'

// FE6 row 3: what each conveyor of the press is told, from one channel's counts and its throttle.

const press = (counts: Partial<StateCounts>, o: { pacing?: ChannelPacing; status?: CampaignStatus; reach?: number } = {}) =>
  pressOf('sms', { counts: stateCounts(counts), pacing: o.pacing ?? running, status: o.status ?? 'sending', reach: o.reach ?? 0 })

describe('FE6 row 3: pressOf', () => {
  it('total is every message of the channel, whatever state it is in', () => {
    expect(press({ queued: 5, sending: 1, accepted: 2, delivered: 3, undelivered: 4, failed: 6, skipped: 7 }).total).toBe(28)
  })

  it('sent is what is handled: accepted, delivered, undelivered, failed and skipped, and not what still waits or is in flight to the provider', () => {
    expect(press({ queued: 5, sending: 1, accepted: 2, delivered: 3, undelivered: 4, failed: 6, skipped: 7 }).sent).toBe(2 + 3 + 4 + 6 + 7)
  })

  it('delivered is the delivered count', () => {
    expect(press({ delivered: 12, undelivered: 1 }).delivered).toBe(12)
  })

  it('a channel with no message yet (the campaign is still being queued) is as long as the audience it will reach', () => {
    const p = press({}, { status: 'approving', reach: 1102 })
    expect(p).toMatchObject({ total: 1102, sent: 0, done: false })
  })

  it('a pause is the throttle\'s: the text says until when, to the millisecond', () => {
    const until = '2026-11-27T14:02:07.120Z'
    const p = press({ queued: 10 }, { pacing: paused(until) })
    expect(p.paused).toBe(true)
    expect(p.pauseText).toBe(`PAUSED · until ${clockTimeMs(until)}`)
  })

  it('a throttle that says paused with no end still says paused', () => {
    expect(press({ queued: 1 }, { pacing: { paused: true, paused_until: null } })).toMatchObject({ paused: true, pauseText: 'PAUSED · 429' })
  })

  it('a campaign that is over has no jam, whatever its last throttle said', () => {
    expect(press({ delivered: 3 }, { status: 'completed', pacing: paused('2026-11-27T14:02:07Z') }).paused).toBe(false)
  })

  it('a missing throttle (it could not be read, or the campaign is over) is not a pause', () => {
    expect(press({ queued: 1 }, { pacing: undefined })).toMatchObject({ paused: false })
  })

  it('is done when nothing is queued, sending or accepted any more', () => {
    expect(press({ delivered: 9, undelivered: 1, failed: 2, skipped: 1 }).done).toBe(true)
    expect(press({ delivered: 9, queued: 1 }).done).toBe(false)
    expect(press({ delivered: 9, sending: 1 }).done).toBe(false)
    expect(press({ delivered: 9, accepted: 1 }).done).toBe(false)
  })

  it('a channel with no messages at all is not done: there is nothing yet to be done with', () => {
    expect(press({}, { status: 'sending' }).done).toBe(false)
  })

  it('a campaign that is over is done on every channel, even one that never got its messages', () => {
    expect(press({}, { status: 'failed', reach: 500 }).done).toBe(true)
    expect(press({ delivered: 3 }, { status: 'completed' }).done).toBe(true)
  })

  it('says in a word what the channel is doing', () => {
    expect(press({ queued: 10 }).word).toEqual({ text: 'queued', kind: 'queued' })
    expect(press({ queued: 5, accepted: 5 }).word).toEqual({ text: 'sending', kind: 'sending' })
    expect(press({ sending: 1, accepted: 9 }).word).toEqual({ text: 'sending', kind: 'sending' })
    expect(press({ queued: 9, sending: 1 }).word).toEqual({ text: 'sending', kind: 'sending' })
    expect(press({ accepted: 3, delivered: 7 }).word).toEqual({ text: 'drained', kind: 'accepted' })
    expect(press({ delivered: 10 }).word).toEqual({ text: 'done', kind: 'delivered' })
    expect(press({ queued: 10 }, { pacing: paused('2026-11-27T14:02:07Z') }).word).toEqual({ text: 'paused', kind: 'failed' })
  })

  it('a campaign that failed says its channels stopped, not that they are done', () => {
    expect(press({ failed: 4 }, { status: 'failed' }).word).toEqual({ text: 'stopped', kind: 'failed' })
  })

  it('a pause outranks drained, and the end outranks a pause', () => {
    expect(press({ accepted: 3 }, { pacing: paused('2026-11-27T14:02:07Z') }).word.text).toBe('paused')
    expect(press({ delivered: 3 }, { pacing: paused('2026-11-27T14:02:07Z') }).word.text).toBe('done')
  })
})

describe('FE6 row 3: which messages a ticket opens', () => {
  it('a ticket that is sent opens the delivered, one that is filling the accepted, and one held by a 429 the queued', () => {
    expect(ticketState('sent')).toBe('delivered')
    expect(ticketState('sending')).toBe('accepted')
    expect(ticketState('held')).toBe('queued')
  })
})
