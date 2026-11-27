import { describe, expect, it } from 'vitest'
import type { Channel, StateCounts } from '@/api'
import { format } from '@/motion'
import { channelCounts, summary, sumCounts } from '@/test/fixtures'
import { channelRun } from '@/test/liveFixtures'
import { progressNote, type Row } from '../campaigns/rows'
import { tallyItems } from '../live/tallies'
import { headlineOf } from '../report/headline'
import { deliveredPercent, sentOf } from './counts'

// FE7 ruling: "sent" is one number on every screen: what a provider accepted (accepted + delivered + undelivered). A
// failed message was never sent, and a skipped one never reached a provider. The Campaigns list, the live screen and the
// report all read it through views/shared/counts.ts, so they cannot say different things about one campaign. The campaign
// here has failures and skips, which is exactly where a screen with a definition of its own would part from the others.

const SMS: Partial<StateCounts> = { accepted: 5, delivered: 70, undelivered: 5, failed: 9, skipped: 3 }
const EMAIL: Partial<StateCounts> = { accepted: 2, delivered: 40, undelivered: 2, failed: 4 }
const counts = channelCounts(SMS, EMAIL)
const total = sumCounts(counts)
const sent = sentOf(total)

const runOf = (channel: Channel, states: Partial<StateCounts>) => ({ channel, run: channelRun({ total: Object.values(states).reduce((n, v) => n + (v ?? 0), 0), states }) })

describe('FE7: one definition of sent on every screen', () => {
  it('the campaign has failed and skipped messages, which are not sent: 5 + 70 + 5 + 2 + 40 + 2', () => {
    expect(sent).toBe(124)
    expect(sent).not.toBe(sent + total.failed)
  })

  it('the live screen\'s "Sent to providers" is that number', () => {
    const tiles = tallyItems({ counts, stats: null, provider: null, finished: true })
    expect(tiles.find((t) => t.key === 'sent')?.value).toBe(sent)
  })

  it('the campaigns list says that number for a campaign that stopped', () => {
    const row: Row = { ...summary({ status: 'failed', totals: total }), counts: null, failure_reason: null, live_at: null }
    expect(progressNote(row)).toContain(`${format(sent)} sent of`)
  })

  it('the report divides delivered by that number', () => {
    const tiles = headlineOf({ runs: [runOf('sms', SMS), runOf('email', EMAIL)], provider: null, finished: true })
    expect(tiles.find((t) => t.key === 'delivered')).toMatchObject({ value: 110, unit: `of ${format(sent)} sent` })
  })

  it('and the three screens give the same share of it', () => {
    const share = deliveredPercent(total)
    expect(share).toBe('88.7%')
    expect(tallyItems({ counts, stats: null, provider: null, finished: true }).find((t) => t.key === 'delivered')?.sub).toContain(`${share} of sent`)
    expect(headlineOf({ runs: [runOf('sms', SMS), runOf('email', EMAIL)], provider: null, finished: true })[0]?.sub).toMatch(new RegExp(`^${share}`))
  })

  it('and per channel the report gives deliveredPercent of that channel\'s own counts', () => {
    const sub = headlineOf({ runs: [runOf('sms', SMS), runOf('email', EMAIL)], provider: null, finished: true })[0]?.sub
    expect(sub).toContain(`SMS ${deliveredPercent(counts.sms)}`)
    expect(sub).toContain(`Email ${deliveredPercent(counts.email)}`)
  })
})
