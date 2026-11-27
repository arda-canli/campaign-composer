import { describe, expect, it } from 'vitest'
import type { Counts, ProviderStats, RunStats } from '@/api'
import { channelCounts } from '@/test/fixtures'
import { channelRun, channelStats, provider, runStats } from '@/test/liveFixtures'
import { tallyItems, type LiveTally } from './tallies'

// FE6 row 2: the four tallies of the live screen. Each figure is a number the server sent (or a ratio of two,
// labelled); a figure the server has not given yet is unknown, never zero.

const tallies = (o: { counts?: Counts | null; stats?: RunStats | null; provider?: ProviderStats | null; finished?: boolean } = {}) => {
  const items = tallyItems({ counts: channelCounts({ delivered: 8, accepted: 2 }, { delivered: 6 }), stats: null, provider: null, finished: false, ...o })
  return Object.fromEntries(items.map((i) => [i.key, i])) as Record<string, LiveTally>
}

describe('FE6 row 2: the tallies', () => {
  it('there are four, in the order of the mock, with the mock\'s names', () => {
    const items = tallyItems({ counts: channelCounts(), stats: null, provider: null, finished: false })
    expect(items.map((i) => [i.key, i.label])).toEqual([
      ['sent', 'Sent to providers'],
      ['delivered', 'Delivered'],
      ['retries', 'Retries'],
      ['duplicates', 'Duplicates'],
    ])
  })

  describe('sent to providers', () => {
    it('is accepted + delivered + undelivered over both channels, of every message of the campaign', () => {
      const t = tallies({ counts: channelCounts({ queued: 100, sending: 5, accepted: 10, delivered: 50, undelivered: 4, failed: 3, skipped: 2 }, { queued: 20, accepted: 7, delivered: 30, undelivered: 1 }) })
      expect(t.sent).toMatchObject({ value: 10 + 50 + 4 + 7 + 30 + 1, of: 100 + 5 + 10 + 50 + 4 + 3 + 2 + 20 + 7 + 30 + 1 })
    })

    it('names the failed and the skipped beside it, with why a skipped one was', () => {
      const t = tallies({ counts: channelCounts({ delivered: 10, failed: 9, skipped: 3 }, { delivered: 5, failed: 4 }) })
      expect(t.sent?.sub).toBe('13 failed · 3 skipped (consent withdrawn)')
    })

    it('says so when nothing failed or was skipped, and when nothing has been sent', () => {
      expect(tallies({ counts: channelCounts({ delivered: 10 }) }).sent?.sub).toBe('none failed or skipped')
      expect(tallies({ counts: channelCounts({ queued: 10 }) }).sent?.sub).toBe('nothing sent yet')
    })

    it('one failed and one skipped message are counted as one each', () => {
      const t = tallies({ counts: channelCounts({ delivered: 10, failed: 1, skipped: 1 }) })
      expect(t.sent?.sub).toBe('1 failed · 1 skipped (consent withdrawn)')
    })

    it('is zero of nothing before the campaign is read', () => {
      expect(tallies({ counts: null }).sent).toMatchObject({ value: 0, of: 0 })
    })
  })

  describe('delivered', () => {
    it('is the delivered count, as a share of what was sent, with the reports still to come', () => {
      const t = tallies({ counts: channelCounts({ delivered: 90, accepted: 10 }, { delivered: 100 }) })
      expect(t.delivered).toMatchObject({ value: 190, sub: '95.0% of sent · 10 reports pending' })
    })

    it('has no pending line when every report is in', () => {
      expect(tallies({ counts: channelCounts({ delivered: 98, undelivered: 2 }) }).delivered?.sub).toBe('98.0% of sent')
    })

    it('has no share before anything was sent', () => {
      expect(tallies({ counts: channelCounts({ queued: 4 }) }).delivered).toMatchObject({ value: 0, sub: 'no delivery reports yet' })
    })
  })

  describe('retries (S2)', () => {
    it('is unknown until the statistics have been read: not zero', () => {
      expect(tallies({ stats: null }).retries).toMatchObject({ unknown: true, sub: 'reading…' })
    })

    it('is the retries of both channels, with each cause named as the mock does', () => {
      const sms = channelRun({ retries: 37, retries_by_cause: { rate_limited: 1, unavailable: 30, timeout: 6, network: 0, replays: 0 } })
      const email = channelRun({ retries: 12, retries_by_cause: { rate_limited: 0, unavailable: 12, timeout: 0, network: 0, replays: 0 } })
      expect(tallies({ stats: runStats(sms, email) }).retries).toMatchObject({ value: 49, sub: '1 × 429 · 42 × 5xx or unreadable answer · 6 × timeout' })
    })

    it('counts the lost connections and the replays too, and leaves out a cause that did not happen', () => {
      const sms = channelRun({ retries: 4, retries_by_cause: { rate_limited: 0, unavailable: 0, timeout: 1, network: 3, replays: 1 } })
      expect(tallies({ stats: runStats(sms, null) }).retries?.sub).toBe('1 × timeout · 3 × no connection · 1 replayed')
    })

    it('says a replay is a retry that ended well, when that is all there was', () => {
      const email = channelRun({ retries: 1, retries_by_cause: { rate_limited: 0, unavailable: 0, timeout: 1, network: 0, replays: 1 } })
      expect(tallies({ stats: runStats(null, email) }).retries).toMatchObject({ value: 1, sub: '1 × timeout · 1 replayed' })
    })

    it('says none so far while it runs and none needed when it is over', () => {
      expect(tallies({ stats: runStats(channelRun(), channelRun()) }).retries).toMatchObject({ value: 0, sub: 'none so far' })
      expect(tallies({ stats: runStats(channelRun(), channelRun()), finished: true }).retries?.sub).toBe('none needed')
    })

    it('reads a channel with nothing sent (null) as no retries', () => {
      expect(tallies({ stats: runStats(null, null) }).retries).toMatchObject({ value: 0 })
    })
  })

  describe('duplicates (S2)', () => {
    it('is unknown until the providers have answered: not zero', () => {
      expect(tallies({ provider: null }).duplicates).toMatchObject({ unknown: true, sub: 'not read yet' })
    })

    it('is the duplicate recipients of both providers, measured at the provider', () => {
      const p = provider({ sms: channelStats({ duplicate_recipients: 0 }), email: channelStats({ duplicate_recipients: 0 }) })
      expect(tallies({ provider: p }).duplicates).toMatchObject({ value: 0, missing: [], sub: 'measured at the provider' })
      const q = provider({ sms: channelStats({ duplicate_recipients: 2 }), email: channelStats({ duplicate_recipients: 1 }) })
      expect(tallies({ provider: q }).duplicates?.value).toBe(3)
    })

    it('names the channel that was not reported, and still sums what was', () => {
      const p = provider({ sms: null, email: channelStats({ duplicate_recipients: 0 }) })
      const d = tallies({ provider: p }).duplicates
      expect(d).toMatchObject({ value: 0, missing: ['sms'], sub: 'measured at the provider · SMS not reported' })
      expect(tallies({ provider: provider({ sms: channelStats(), email: null }) }).duplicates).toMatchObject({ missing: ['email'], sub: 'measured at the provider · email not reported' })
      const both = tallies({ provider: provider({ sms: null, email: null }) }).duplicates
      expect(both).toMatchObject({ unknown: true, missing: ['sms', 'email'], sub: 'SMS and email not reported' })
    })

    it('a duplicate that does happen is a number, not a zero to circle', () => {
      const p = provider({ sms: channelStats({ duplicate_recipients: 4 }), email: channelStats() })
      expect(tallies({ provider: p }).duplicates?.value).toBe(4)
    })
  })
})
