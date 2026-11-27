import { describe, expect, it } from 'vitest'
import type { RunChannelStats } from '@/api'
import { channelCounts } from '@/test/fixtures'
import { channelRun, COMPLETED_AT, liveSnapshot, MATERIALIZED_AT, paused, running, runStats } from '@/test/liveFixtures'
import { clockTimeMs } from '@/utils/time'
import { pauseEntries, pausedOf, retryEntries, skipEntries, statusEntries } from './log'

// FE6 row 6: the event log is made of changes this page watched happen, each stamped with the server's own
// time for it. There is no entry for a message: a per-message event would be invented.

const AT = '2026-11-27T14:02:13Z'
const snap = (over: Parameters<typeof liveSnapshot>[1] = {}, counts = channelCounts({ queued: 10 }, { queued: 5 })) => liveSnapshot(counts, { at: AT, ...over })
const causes = (c: Partial<RunChannelStats['retries_by_cause']>) => ({ rate_limited: 0, unavailable: 0, timeout: 0, network: 0, replays: 0, ...c })

describe('FE6 row 6: statusEntries', () => {
  it('says nothing while the status stays the same', () => {
    expect(statusEntries('sending', snap())).toEqual([])
    expect(statusEntries('approving', snap({ status: 'approving' }))).toEqual([])
  })

  it('the messages being queued and the press starting is one entry, at the time they were queued', () => {
    expect(statusEntries('approving', snap({ status: 'sending' }, channelCounts({ queued: 1102 }, { queued: 968 })))).toEqual([
      { at: MATERIALIZED_AT, channel: 'campaign', kind: '', text: 'sending started · 2,070 messages queued' },
    ])
  })

  it('a finished run is an entry at the time the server says it finished, with what was delivered', () => {
    const next = snap({ status: 'completed', completed_at: COMPLETED_AT }, channelCounts({ delivered: 1076, undelivered: 14, failed: 9, skipped: 3 }, { delivered: 957, undelivered: 7, failed: 4 }))
    expect(statusEntries('sending', next)).toEqual([{ at: COMPLETED_AT, channel: 'campaign', kind: 'ok', text: 'campaign completed · 2,033 delivered of 2,054 sent' }])
  })

  it('a run with nobody to send to says so', () => {
    expect(statusEntries('approving', snap({ status: 'completed', completed_at: COMPLETED_AT }, channelCounts()))[0]).toMatchObject({ text: 'campaign completed · there was nobody to send to' })
  })

  it('a failed run is an error with the reason as the server gave it, or says that it gave none', () => {
    expect(statusEntries('approving', snap({ status: 'failed', failure_reason: 'the audience rule was rejected: city: not a known field' }, channelCounts()))).toEqual([
      { at: AT, channel: 'campaign', kind: 'err', text: 'campaign failed · the audience rule was rejected: city: not a known field' },
    ])
    expect(statusEntries('sending', snap({ status: 'failed' }, channelCounts()))[0]!.text).toBe('campaign failed · the server did not say why')
  })

  it('falls back to the time of the snapshot when the server has not stamped the moment', () => {
    expect(statusEntries('approving', snap({ status: 'sending', materialized_at: null }))[0]!.at).toBe(AT)
    expect(statusEntries('sending', snap({ status: 'completed', completed_at: null }, channelCounts({ delivered: 1 })))[0]!.at).toBe(AT)
  })
})

describe('FE6 row 6: pauseEntries', () => {
  const none = { sms: false, email: false }

  it('a channel turning paused is an error that says until when, to the millisecond', () => {
    const until = '2026-11-27T14:02:14.120Z'
    expect(pauseEntries(none, snap({ pacing: { sms: paused(until), email: running } }))).toEqual([
      { at: AT, channel: 'sms', kind: 'err', text: `sms · paused · the provider asked us to slow down (429) · until ${clockTimeMs(until)}` },
    ])
  })

  it('a channel turning back is an entry that says so', () => {
    expect(pauseEntries({ sms: true, email: false }, snap({ pacing: { sms: running, email: running } }))).toEqual([{ at: AT, channel: 'sms', kind: 'ok', text: 'sms · resumed' }])
  })

  it('says nothing about a pause that goes on, or is extended, and nothing about a channel that never paused', () => {
    expect(pauseEntries({ sms: true, email: false }, snap({ pacing: { sms: paused('2026-11-27T14:02:15Z'), email: running } }))).toEqual([])
    expect(pauseEntries(none, snap({ pacing: { sms: running, email: running } }))).toEqual([])
  })

  it('a snapshot without a throttle says nothing about pauses: the throttle could not be read, or the run is over, and neither is a resume', () => {
    expect(pauseEntries(none, snap({ pacing: null }))).toEqual([])
    expect(pauseEntries({ sms: true, email: false }, snap({ pacing: null }))).toEqual([])
    expect(pauseEntries({ sms: true, email: false }, snap({ pacing: { email: running } }))).toEqual([])
  })

  it('what it knows afterwards is what the snapshot said, and what it knew before for a channel the snapshot did not mention', () => {
    expect(pausedOf({ sms: false, email: false }, snap({ pacing: { sms: paused('2026-11-27T14:02:14Z'), email: running } }))).toEqual({ sms: true, email: false })
    expect(pausedOf({ sms: true, email: false }, snap({ pacing: null }))).toEqual({ sms: true, email: false })
    expect(pausedOf({ sms: true, email: true }, snap({ pacing: { sms: running } }))).toEqual({ sms: false, email: true })
  })

  it('both channels at once give one entry each', () => {
    const e = pauseEntries(none, snap({ pacing: { sms: paused('2026-11-27T14:02:14Z'), email: paused('2026-11-27T14:02:15Z') } }))
    expect(e.map((x) => x.channel)).toEqual(['sms', 'email'])
  })
})

describe('FE6 row 6: skipEntries', () => {
  it('a rise in the skipped count is one entry for the channel, as a warning, with why', () => {
    expect(skipEntries({ sms: 0, email: 0 }, snap({}, channelCounts({ skipped: 3 }, {})))).toEqual([
      { at: AT, channel: 'sms', kind: 'warn', text: 'sms · +3 skipped · consent withdrawn after approval' },
    ])
  })

  it('counts from what it saw last, so a skipped message is reported once', () => {
    expect(skipEntries({ sms: 3, email: 0 }, snap({}, channelCounts({ skipped: 3 }, {})))).toEqual([])
    expect(skipEntries({ sms: 3, email: 0 }, snap({}, channelCounts({ skipped: 4 }, { skipped: 1 })))).toHaveLength(2)
  })
})

describe('FE6 row 6: retryEntries', () => {
  const stats = (sms: Partial<RunChannelStats['retries_by_cause']> | null, email: Partial<RunChannelStats['retries_by_cause']> | null, at = '2026-11-27T14:02:16Z') =>
    runStats(sms ? channelRun({ retries_by_cause: causes(sms) }) : null, email ? channelRun({ retries_by_cause: causes(email) }) : null, at)

  it('says nothing when nothing rose', () => {
    expect(retryEntries(stats({ unavailable: 4 }, null), stats({ unavailable: 4 }, null))).toEqual([])
  })

  it('a rise in one cause is an entry with the rise and the cause, at the time the statistics were read', () => {
    expect(retryEntries(stats({ unavailable: 1 }, null), stats({ unavailable: 3 }, null))).toEqual([
      { at: '2026-11-27T14:02:16Z', channel: 'sms', kind: 'err', text: 'sms · +2 retries · 5xx or unreadable answer' },
    ])
  })

  it('names each cause that rose when several did, with how many of each', () => {
    const e = retryEntries(stats(null, { unavailable: 1 }), stats(null, { unavailable: 3, timeout: 1, rate_limited: 2, network: 1 }))
    expect(e).toEqual([{ at: '2026-11-27T14:02:16Z', channel: 'email', kind: 'err', text: 'email · +6 retries · 2 × 429 · 2 × 5xx or unreadable answer · 1 × timeout · 1 × no connection' }])
  })

  it('a single retry is a retry, not retries', () => {
    expect(retryEntries(stats({ timeout: 0 }, null), stats({ timeout: 1 }, null))[0]!.text).toBe('sms · +1 retry · timeout')
  })

  it('a replay is its own entry, a success: the service had the key already and nothing was sent twice', () => {
    const e = retryEntries(stats(null, { timeout: 1 }), stats(null, { timeout: 1, replays: 2 }))
    expect(e).toEqual([{ at: '2026-11-27T14:02:16Z', channel: 'email', kind: 'ok', text: 'email · +2 replays · the service had already accepted the key, nothing was sent twice' }])
  })

  it('a replay that was already counted is not counted again', () => {
    expect(retryEntries(stats(null, { replays: 2 }), stats(null, { replays: 2 }))).toEqual([])
  })

  it('a retry and its replay together are two entries, the retry first', () => {
    const e = retryEntries(stats({}, null), stats({ timeout: 1, replays: 1 }, null))
    expect(e.map((x) => x.kind)).toEqual(['err', 'ok'])
    expect(e[1]!.text).toContain('+1 replay ·')
  })

  it('a channel that had sent nothing before (null) counts from zero', () => {
    expect(retryEntries(stats({}, null), stats({}, { unavailable: 2 }))).toEqual([{ at: '2026-11-27T14:02:16Z', channel: 'email', kind: 'err', text: 'email · +2 retries · 5xx or unreadable answer' }])
  })

  it('never reports a fall', () => {
    expect(retryEntries(stats({ unavailable: 5 }, null), stats({ unavailable: 2 }, null))).toEqual([])
  })
})
