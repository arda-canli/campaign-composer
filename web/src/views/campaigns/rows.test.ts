import { describe, expect, it } from 'vitest'
import { audience, channelCounts, stateCounts, summary, sumCounts } from '@/test/fixtures'
import { deliveredPercent, destination, filterCounts, foldTr, inFilter, isInFlight, matchesSearch, needsYou, progressNote, progressOf, sentOf, statusPhrase, totalOf, type Row } from './rows'

const row = (over: Parameters<typeof summary>[0] = {}, extra: Partial<Row> = {}): Row => ({ ...summary(over), counts: null, failure_reason: null, live_at: null, ...extra })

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

describe('where a row leads (FE3b row 1)', () => {
  const id = '0190e000-0000-7000-8000-000000000042'
  it.each([
    ['draft without an audience goes to compose', { status: 'draft' as const, audience: null }, 'compose'],
    ['draft with an audience goes to review', { status: 'draft' as const, audience: audience(300) }, 'review'],
    ['approving goes to live', { status: 'approving' as const }, 'live'],
    ['sending goes to live', { status: 'sending' as const }, 'live'],
    ['completed goes to the report', { status: 'completed' as const }, 'report'],
    ['failed goes to the report', { status: 'failed' as const }, 'report'],
  ])('%s', (_name, over, name) => {
    expect(destination({ ...summary({ ...over }), id })).toEqual({ name, params: { id } })
  })
})

describe('the sentence under a campaign name (FE3b row 1)', () => {
  it('says composing… while a compose run holds the draft', () => {
    expect(statusPhrase(row({ status: 'draft', composing: true, audience: audience(10) }))).toEqual({ text: 'composing…', bad: false })
  })
  it('invites a draft without a proposal to start', () => {
    expect(statusPhrase(row({ status: 'draft' })).text).toBe('no audience yet · open it to write the brief')
  })
  it('tells the proposal is ready to review, with the audience', () => {
    expect(statusPhrase(row({ status: 'draft', audience: audience(612) }))).toEqual({ text: "612 people · Claude's proposal is ready to review", bad: false })
  })
  it('says a signed-off campaign is being queued, and not that it waits for a signature', () => {
    const p = statusPhrase(row({ status: 'approving', audience: audience(398) }))
    expect(p.text).toBe('398 people · signed off, queuing the messages')
    expect(p.text).not.toMatch(/signature|review/)
  })
  it('says a sending campaign is on the press, a finished one is finished; groups thousands; says person for one', () => {
    expect(statusPhrase(row({ status: 'sending', audience: audience(1284) })).text).toBe('1,284 people · on the press now')
    expect(statusPhrase(row({ status: 'completed', audience: audience(1) })).text).toBe('1 person · finished')
  })
  it('a failed campaign says stopped, with the reason when the live feed carried it, in the alarm tone', () => {
    expect(statusPhrase(row({ status: 'failed' }, { failure_reason: 'the audience could not be loaded after 8 attempts' }))).toEqual({
      text: 'stopped: the audience could not be loaded after 8 attempts',
      bad: true,
    })
  })
  it('a failed campaign whose reason the list does not carry still says stopped and where to look, never a raw status', () => {
    const p = statusPhrase(row({ status: 'failed' }))
    expect(p.bad).toBe(true)
    expect(p.text).toBe('stopped before it finished · open it to see what happened')
  })
})

describe('progress (FE3b rows 1 and 2)', () => {
  it('per channel from a live snapshot: processed is everything but queued and sending, of the channel total', () => {
    const counts = channelCounts({ queued: 100, sending: 19, accepted: 300, delivered: 383 }, { queued: 300, delivered: 600, failed: 68 })
    const r = row({ status: 'sending', totals: sumCounts(counts) }, { counts })
    expect(progressOf(r)).toEqual([
      { channel: 'sms', done: 683, total: 802 },
      { channel: 'email', done: 668, total: 968 },
    ])
  })
  it('leaves out a channel with no messages', () => {
    const counts = channelCounts({}, { queued: 5, delivered: 5 })
    expect(progressOf(row({ status: 'sending', totals: sumCounts(counts) }, { counts }))).toEqual([{ channel: 'email', done: 5, total: 10 }])
  })
  it('without a snapshot (a row beyond the streamed three) it is one bar over both channels from the list totals', () => {
    expect(progressOf(row({ status: 'sending', totals: stateCounts({ queued: 40, delivered: 60 }) }))).toEqual([{ channel: 'all', done: 60, total: 100 }])
  })
  it('has no bar before any message exists, and says what is happening instead', () => {
    const r = row({ status: 'approving' })
    expect(progressOf(r)).toEqual([])
    expect(progressNote(r)).toBe('queuing…')
  })
  it('notes for the other statuses', () => {
    expect(progressNote(row({ status: 'draft', composing: true }))).toBe('composing…')
    expect(progressNote(row({ status: 'draft', audience: audience(5) }))).toBe('proposal ready')
    expect(progressNote(row({ status: 'draft' }))).toBe('no proposal yet')
    expect(progressNote(row({ status: 'completed', totals: stateCounts({ delivered: 2030, undelivered: 37, skipped: 3 }) }))).toBe('2,070 messages · 3 skipped')
    expect(progressNote(row({ status: 'completed', totals: stateCounts({ delivered: 10 }) }))).toBe('10 messages')
    expect(progressNote(row({ status: 'failed', totals: stateCounts({ failed: 12 }) }))).toBe('0 sent of 12')
    expect(progressNote(row({ status: 'failed' }))).toBe('0 sent')
  })
})

describe('filters and counts over the loaded rows (FE3b row 3)', () => {
  const rows = [
    row({ status: 'sending' }),
    row({ status: 'approving' }),
    row({ status: 'draft', audience: audience(10) }),
    row({ status: 'draft', audience: audience(10), composing: true }),
    row({ status: 'draft' }),
    row({ status: 'completed' }),
    row({ status: 'completed' }),
    row({ status: 'failed' }),
  ]
  it('in flight means approving or sending', () => {
    expect(isInFlight('approving')).toBe(true)
    expect(isInFlight('sending')).toBe(true)
    expect(isInFlight('draft')).toBe(false)
    expect(isInFlight('completed')).toBe(false)
  })
  it('needs you is a draft with a proposal that no compose run is holding', () => {
    expect(rows.map(needsYou)).toEqual([false, false, true, false, false, false, false, false])
  })
  it('counts every filter over the rows given; all is all of them', () => {
    expect(filterCounts(rows)).toEqual({ all: 8, sending: 2, 'needs-you': 1, completed: 2, failed: 1 })
    expect(filterCounts([])).toEqual({ all: 0, sending: 0, 'needs-you': 0, completed: 0, failed: 0 })
  })
  it('inFilter agrees with the counts', () => {
    expect(rows.filter((r) => inFilter(r, 'sending'))).toHaveLength(2)
    expect(rows.filter((r) => inFilter(r, 'all'))).toHaveLength(8)
  })
})

describe('search folds Turkish letters (FE3b row 3)', () => {
  it('ignores case, dots and diacritics: İstanbul, istanbul and ISTANBUL are one word; ı and i meet', () => {
    expect(foldTr('İSTANBUL')).toBe(foldTr('istanbul'))
    expect(foldTr('Kış')).toBe(foldTr('kis'))
    expect(foldTr('Sepet hatırlatma')).toBe(foldTr('SEPET HATIRLATMA'))
    expect(foldTr('Doğum')).toBe('dogum')
  })
  it('matches the name only, by substring; an empty search matches all', () => {
    const r = row({ name: 'Doğum günü hediye çeki · %15' })
    expect(matchesSearch(r, 'dogum')).toBe(true)
    expect(matchesSearch(r, 'GÜNÜ')).toBe(true)
    expect(matchesSearch(r, 'cart')).toBe(false)
    expect(matchesSearch(r, '')).toBe(true)
    expect(matchesSearch(r, '  ')).toBe(true)
  })
})
