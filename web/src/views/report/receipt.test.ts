import { describe, expect, it } from 'vitest'
import { channelStats } from '@/test/fixtures'
import { channelRun, reasonOf } from '@/test/liveFixtures'
import { emailRun, smsRun } from '@/test/reportFixtures'
import { clockTime } from '@/utils/time'
import { receiptOf, type ReceiptInput, type ReceiptRow } from './receipt'

// FE7 row 3: the print run, the mock's receipt for one channel. Its funnel arithmetic equals the states; its failures
// by reason carry the server's labels; its retries by cause and replays, its pacing and its latency are the server's.

const APPROVED = '2026-11-27T14:02:05Z'
const input = (over: Partial<ReceiptInput> = {}): ReceiptInput => ({
  channel: 'sms',
  index: 1,
  run: smsRun(),
  provider: channelStats({ max_in_any_second: 100 }),
  cap: 100,
  approvedBy: 'Elif K.',
  approvedAt: APPROVED,
  service: 'sms-service · mock',
  finished: true,
  ...over,
})
/** The receipt as lines of text: "label ··· value", a section as "== label (tag)", a note as "# text". */
const lines = (over: Partial<ReceiptInput> = {}) =>
  receiptOf(input(over)).map((r: ReceiptRow) => {
    switch (r.kind) {
      case 'head':
        return r.text
      case 'kv':
        return `${r.label} ··· ${r.value}`
      case 'sec':
        return `== ${r.label} (${r.tag})`
      case 'note':
        return `# ${r.text}`
    }
  })
const section = (all: string[], title: string) => {
  const from = all.findIndex((l) => l.startsWith(`== ${title}`))
  const rest = all.slice(from + 1)
  const to = rest.findIndex((l) => l.startsWith('=='))
  return rest.slice(0, to === -1 ? undefined : to)
}

describe('FE7 row 3: the SMS print run of the approved mock', () => {
  it('starts with its head, who approved it and when, and the service that took it', () => {
    expect(lines().slice(0, 3)).toEqual(['SMS · print run 01', `approved ··· Elif K. · ${clockTime(APPROVED)}`, 'provider ··· sms-service · mock'])
  })

  it('the funnel is the states: 1,102 queued, 3 skipped, 9 failed at send, 1,090 sent, 14 undelivered, 1,076 delivered, 98.7 %', () => {
    expect(section(lines(), 'Funnel')).toEqual([
      'queued at approval ··· 1,102',
      'skipped · consent ··· − 3',
      'failed at send · invalid_recipient ··· − 9',
      'sent · accepted by a provider ··· 1,090',
      'undelivered ··· − 14',
      'delivered ··· 1,076',
      'delivery rate ··· 98.7 %',
      '# 1,076 of 1,090 sent · every one of 1,102 has a final state',
    ])
  })

  it('the funnel steps are marked as the receipt of the mock marks them: drops, the delivered total, the rate', () => {
    const rows = receiptOf(input())
    const styled = (label: string) => rows.find((r) => r.kind === 'kv' && r.label === label)
    expect(styled('skipped · consent')).toMatchObject({ style: 'drop' })
    expect(styled('failed at send · invalid_recipient')).toMatchObject({ style: 'drop' })
    expect(styled('delivered')).toMatchObject({ style: 'total', ok: true })
    expect(styled('delivery rate')).toMatchObject({ style: 'big' })
  })

  it('lists the failures by reason with the server\'s words, and how many in all', () => {
    const all = lines()
    expect(all).toContain('== Failures by reason (26)')
    expect(section(all, 'Failures by reason')).toEqual([
      'undelivered · Phone unreachable (switched off or out of coverage) ··· 14',
      'failed · Invalid phone number or email address ··· 9',
      'skipped · Consent withdrawn before sending ··· 3',
    ])
  })

  it('lists the retries by cause, the replays, and the duplicates measured at the provider as a zero to circle', () => {
    const all = lines()
    expect(all).toContain('== Retries by cause (37)')
    expect(section(all, 'Retries by cause')).toEqual([
      '429 · channel paused ··· 1',
      '5xx or unreadable answer ··· 31',
      'timeout ··· 5',
      'no connection ··· 0',
      'replayed · answer lost ··· 0',
      'duplicates ··· 0',
    ])
    expect(receiptOf(input()).find((r) => r.kind === 'kv' && r.label === 'duplicates')).toMatchObject({ style: 'total', zero: true })
  })

  it('has its pacing: time to drain, the average and what it is, the peak at the provider against the limit', () => {
    expect(section(lines(), 'Pacing')).toEqual([
      'time to drain ··· 12.0 s',
      'average rate ··· 90.8/s',
      '# 1,090 sent ÷ 12.0 s · includes the pause after each 429',
      'peak at the provider · limit 100/s ··· 100/s',
      'peak in our records ··· 100/s',
    ])
  })

  it('has its latency from the server\'s percentiles, in the unit a person reads', () => {
    expect(section(lines(), 'Latency')).toEqual([
      '# p50 / p95 / max',
      'queued → accepted ··· 140 ms / 620 ms / 1.8 s',
      'accepted → delivered ··· 1.1 s / 2.4 s / 3.9 s',
    ])
  })
})

describe('FE7 row 3: the email print run of the mock', () => {
  const email = () => lines({ channel: 'email', index: 2, run: emailRun(), service: 'email-service · mock' })

  it('is print run 02 with no skipped message and no 429 on this channel', () => {
    const all = email()
    expect(all[0]).toBe('Email · print run 02')
    expect(section(all, 'Funnel').slice(0, 4)).toEqual(['queued at approval ··· 968', 'skipped · consent ··· − 0', 'failed at send · invalid_recipient ··· − 4', 'sent · accepted by a provider ··· 964'])
    expect(section(all, 'Funnel').at(-2)).toBe('delivery rate ··· 99.3 %')
    expect(section(all, 'Pacing')[2]).toBe('# 964 sent ÷ 9.7 s')
  })

  it('says one lost acknowledgement was replayed', () => {
    expect(section(email(), 'Retries by cause')).toContain('replayed · answer lost ··· 1')
  })
})

describe('FE7 row 3: what the receipt does not claim', () => {
  it('says "partial" on its head and counts what is still waiting, while the campaign sends', () => {
    const run = channelRun({ total: 100, states: { queued: 20, sending: 5, accepted: 10, delivered: 55, undelivered: 4, failed: 3, skipped: 3 }, reasons: [reasonOf('failed', 'invalid_recipient', 'Invalid phone number or email address', 3)] })
    const all = lines({ run, finished: false })
    expect(all[0]).toBe('SMS · print run 01 · partial')
    expect(section(all, 'Funnel')).toEqual([
      'queued at approval ··· 100',
      'skipped · consent ··· − 3',
      'still waiting ··· − 25',
      'failed at send · invalid_recipient ··· − 3',
      'sent · accepted by a provider ··· 69',
      'undelivered ··· − 4',
      'awaiting a report ··· − 10',
      'delivered ··· 55',
      'delivery rate ··· 79.7 %',
      '# 55 of 69 sent so far · 65 of 100 have a final state',
    ])
  })

  it('duplicates are not a zero to circle when the provider did not say', () => {
    const rows = receiptOf(input({ provider: null }))
    expect(rows.find((r) => r.kind === 'kv' && r.label === 'duplicates')).toMatchObject({ value: 'not reported', zero: false })
    expect(section(lines({ provider: null }), 'Pacing').slice(-2)).toEqual(['peak at the provider · limit 100/s ··· not reported', 'peak in our records ··· 100/s'])
  })

  it('a duplicate the provider counted is a number, not a zero', () => {
    const rows = receiptOf(input({ provider: channelStats({ duplicate_recipients: 2 }) }))
    expect(rows.find((r) => r.kind === 'kv' && r.label === 'duplicates')).toMatchObject({ value: '2', zero: false })
  })

  it('says "none" under the failures when nothing failed, and has no time to drain yet before the first acceptance', () => {
    const idle = channelRun({ total: 5, states: { queued: 5 }, timing: { first_queued: '2026-11-27T14:02:06Z', first_accepted: null, last_accepted: null, last_finished: null } })
    const all = lines({ run: idle, finished: false, provider: null })
    expect(section(all, 'Failures by reason')).toEqual(['# none'])
    expect(section(all, 'Pacing').slice(0, 3)).toEqual(['time to drain ··· —', 'average rate ··· —', '# no time to drain yet'])
  })

  it('names a failure with no recorded code as such, and a funnel with no failure as "none"', () => {
    const noCode = channelRun({ total: 2, states: { delivered: 1, failed: 1 }, reasons: [reasonOf('failed', '', 'No reason was recorded', 1)] })
    expect(section(lines({ run: noCode }), 'Funnel')).toContain('failed at send · no code recorded ··· − 1')
    expect(section(lines({ run: channelRun({ total: 1, states: { delivered: 1 } }) }), 'Funnel')).toContain('failed at send · none ··· − 0')
  })

  it('the delivery rate is unknown (a dash) when nothing was sent', () => {
    const all = lines({ run: channelRun({ total: 5, states: { skipped: 5 } }) })
    expect(section(all, 'Funnel')).toContain('delivery rate ··· —')
  })
})
