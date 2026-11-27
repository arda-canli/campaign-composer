import { describe, expect, it } from 'vitest'
import type { RetriesByCause } from '@/api'
import { channelRun } from '@/test/liveFixtures'
import { emailRun, smsRun } from '@/test/reportFixtures'
import { retryBars, retryLegend, retryNotes } from './retries'

// FE7 row 3: retries by cause. A retry is an attempt that another followed; its cause is what went wrong with it. A
// replay is a success (the service had already accepted the key), so it is counted apart and never drawn as a retry.

const both = () => [{ channel: 'sms' as const, run: smsRun() }, { channel: 'email' as const, run: emailRun() }]
const run = (causes: Partial<RetriesByCause>) => {
  const by = { rate_limited: 0, unavailable: 0, timeout: 0, network: 0, replays: 0, ...causes }
  return channelRun({ retries: by.rate_limited + by.unavailable + by.timeout + by.network, retries_by_cause: by })
}

describe('FE7 row 3: retryBars', () => {
  it('is one bar per channel with a segment for each cause that happened, in the order the screens list them', () => {
    const [sms, email] = retryBars(both())
    expect(sms).toMatchObject({ channel: 'sms', total: 37, segments: [{ cause: 'rate_limited', n: 1 }, { cause: 'unavailable', n: 31 }, { cause: 'timeout', n: 5 }] })
    expect(email).toMatchObject({ channel: 'email', total: 12, segments: [{ cause: 'unavailable', n: 11 }, { cause: 'timeout', n: 1 }] })
  })

  it('says each bar in words, for a screen reader, with every cause that is in it', () => {
    expect(retryBars(both()).map((b) => b.label)).toEqual([
      'SMS retries: 1 after a 429, 31 after a 5xx or unreadable answer, 5 after a timeout',
      'Email retries: 11 after a 5xx or unreadable answer, 1 after a timeout',
    ])
    expect(retryBars([{ channel: 'sms', run: run({ network: 2 }) }])[0]?.label).toBe('SMS retries: 2 after no connection')
  })

  it('a channel with no retries is a bar of nothing that says so', () => {
    const [bar] = retryBars([{ channel: 'sms', run: run({}) }])
    expect(bar).toMatchObject({ total: 0, segments: [], label: 'SMS retries: none' })
  })
})

describe('FE7 row 3: the legend', () => {
  it('adds the channels up by cause, and leaves out a cause that did not happen', () => {
    expect(retryLegend(both())).toEqual([
      { cause: 'rate_limited', label: '429', n: 1 },
      { cause: 'unavailable', label: '5xx or unreadable answer', n: 42 },
      { cause: 'timeout', label: 'timeout', n: 6 },
    ])
  })

  it('is empty when nothing was retried', () => {
    expect(retryLegend([{ channel: 'sms', run: run({}) }])).toEqual([])
  })
})

describe('FE7 row 3: the words under the bars', () => {
  it('say what a 429 does, what a retry waited for and carried, and how many were replayed', () => {
    expect(retryNotes(both())).toEqual([
      'A 429 pauses the whole channel until the provider says it may go on, instead of letting every queued message bounce off it.',
      "Each retry waited a jittered backoff and carried its message's key.",
      '1 came back as a replay: the service had already accepted the key, so nothing was sent twice.',
    ])
  })

  it('say nothing of a 429 or a replay that did not happen', () => {
    expect(retryNotes([{ channel: 'sms', run: run({ unavailable: 3 }) }])).toEqual(["Each retry waited a jittered backoff and carried its message's key."])
  })

  it('count several replays in the plural', () => {
    expect(retryNotes([{ channel: 'sms', run: run({ timeout: 4, replays: 3 }) }]).at(-1)).toBe('3 came back as replays: the service had already accepted the key, so nothing was sent twice.')
  })

  it('say no retries were needed when there were none', () => {
    expect(retryNotes([{ channel: 'sms', run: run({}) }])).toEqual(['No retries were needed.'])
  })
})
