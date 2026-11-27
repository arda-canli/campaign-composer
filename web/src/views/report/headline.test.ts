import { describe, expect, it } from 'vitest'
import type { Channel, ProviderStats, RunChannelStats } from '@/api'
import { channelStats } from '@/test/fixtures'
import { channelRun } from '@/test/liveFixtures'
import { emailRun, providerOf, smsRun } from '@/test/reportFixtures'
import { headlineOf, type HeadlineInput, type Tile } from './headline'

// FE7 row 2: the headline figures. Each is a number the server sent, or a sum or ratio of two of them that the tile says
// outright: delivered of sent, time to drain, the provider's peak and the average, retries by cause, duplicates.

const runs = (sms: RunChannelStats | null = smsRun(), email: RunChannelStats | null = emailRun()): HeadlineInput['runs'] => [
  ...(sms ? [{ channel: 'sms' as Channel, run: sms }] : []),
  ...(email ? [{ channel: 'email' as Channel, run: email }] : []),
]
const tiles = (over: Partial<HeadlineInput> = {}) => Object.fromEntries(headlineOf({ runs: runs(), provider: providerOf(), finished: true, ...over }).map((t) => [t.key, t])) as Record<string, Tile>

describe('FE7 row 2: the five tiles of the mock', () => {
  it('are delivered, time to drain, rate, retries and duplicates, in that order, with the mock\'s labels', () => {
    expect(headlineOf({ runs: runs(), provider: providerOf(), finished: true }).map((t) => [t.key, t.label])).toEqual([
      ['delivered', 'Delivered'],
      ['drain', 'Time to drain'],
      ['rate', 'Rate'],
      ['retries', 'Retries'],
      ['duplicates', 'Duplicates'],
    ])
  })
})

describe('FE7 row 2: delivered of sent', () => {
  it('is the delivered of both channels out of what was sent, with the share overall and per channel', () => {
    expect(tiles().delivered).toMatchObject({ value: 2033, unit: 'of 2,054 sent', sub: '99.0% · SMS 98.7% · Email 99.3%' })
  })

  it('with one channel has no per-channel split to repeat', () => {
    expect(tiles({ runs: runs(smsRun(), null) }).delivered).toMatchObject({ value: 1076, unit: 'of 1,090 sent', sub: '98.7%' })
  })

  it('says nothing was sent rather than showing a share of nothing', () => {
    const none = channelRun({ total: 5, states: { skipped: 5 } })
    expect(tiles({ runs: runs(none, null) }).delivered).toMatchObject({ value: 0, unit: 'of 0 sent', sub: 'nothing was sent' })
  })

  it('says "so far" while the campaign is still sending', () => {
    expect(tiles({ finished: false }).delivered?.unit).toBe('of 2,054 sent so far')
  })
})

describe('FE7 row 2: time to drain', () => {
  it('is from the first acceptance of any channel to the last, with each channel\'s own below', () => {
    expect(tiles().drain).toMatchObject({ value: '12.0', unit: 's', sub: 'SMS 12.0 s · Email 9.7 s' })
  })

  it('moves to minutes when it is long', () => {
    const slow = smsRun({ timing: { first_queued: null, first_accepted: '2026-11-27T14:00:00Z', last_accepted: '2026-11-27T14:01:30Z', last_finished: null } })
    expect(tiles({ runs: runs(slow, null) }).drain).toMatchObject({ value: '1.5', unit: 'min', sub: 'SMS 1.5 min' })
  })

  it('is unknown until a message has been accepted', () => {
    const idle = channelRun({ timing: { first_queued: '2026-11-27T14:02:06Z', first_accepted: null, last_accepted: null, last_finished: null } })
    expect(tiles({ runs: runs(idle, null) }).drain).toMatchObject({ value: null, sub: 'no message has been accepted yet' })
  })

  it('says "so far" while the campaign is still sending', () => {
    expect(tiles({ finished: false }).drain?.sub).toBe('so far · SMS 12.0 s · Email 9.7 s')
  })
})

describe('FE7 row 2: rate', () => {
  it('is the provider\'s own busiest second, with the average of each channel and what that average is', () => {
    expect(tiles().rate).toMatchObject({ value: 100, unit: '/s peak at the provider', tag: 'S1', sub: 'average SMS 90.8/s · Email 99.4/s · sent ÷ time to drain' })
  })

  it('is the highest of the providers\' peaks', () => {
    const provider: ProviderStats = { sms: channelStats({ max_in_any_second: 88 }), email: channelStats({ max_in_any_second: 97 }), checked_at: '2026-11-27T14:02:21Z' }
    expect(tiles({ provider }).rate?.value).toBe(97)
  })

  it('falls back to our own records when no provider could say, and says so', () => {
    expect(tiles({ provider: null }).rate).toMatchObject({ value: 100, unit: '/s peak in our records' })
    const provider: ProviderStats = { sms: null, email: channelStats({ max_in_any_second: 70 }), checked_at: '2026-11-27T14:02:21Z' }
    expect(tiles({ provider }).rate).toMatchObject({ value: 70, unit: '/s peak at the provider' })
  })

  it('has no average for a channel with no time to drain', () => {
    const idle = channelRun({ total: 5, states: { failed: 5 }, timing: { first_queued: null, first_accepted: null, last_accepted: null, last_finished: null } })
    expect(tiles({ runs: runs(idle, emailRun()) }).rate?.sub).toBe('average Email 99.4/s · sent ÷ time to drain')
  })
})

describe('FE7 row 2: retries by cause', () => {
  it('is the retries of both channels, each cause named, the replays counted apart', () => {
    expect(tiles().retries).toMatchObject({ value: 49, sub: '1 × 429 · 42 × 5xx or unreadable answer · 6 × timeout · 1 replayed' })
  })

  it('says none were needed, or none so far', () => {
    const calm = (r: RunChannelStats) => ({ ...r, retries: 0, retries_by_cause: { rate_limited: 0, unavailable: 0, timeout: 0, network: 0, replays: 0 } })
    expect(tiles({ runs: runs(calm(smsRun()), calm(emailRun())) }).retries).toMatchObject({ value: 0, sub: 'none needed' })
    expect(tiles({ runs: runs(calm(smsRun()), calm(emailRun())), finished: false }).retries?.sub).toBe('none so far')
  })
})

describe('FE7 row 2: duplicates', () => {
  it('is the providers\' own count, and says what the retries were under: nobody got a message twice', () => {
    expect(tiles().duplicates).toMatchObject({
      value: 0,
      sub: 'measured at the provider',
      note: 'Nobody got the same message twice. 49 retries and 1 replayed acknowledgement, all under the same keys.',
    })
  })

  it('is a number that is not zero when a provider counted duplicates, and says what that means', () => {
    const provider: ProviderStats = { sms: channelStats({ duplicate_recipients: 2 }), email: channelStats({ duplicate_recipients: 1 }), checked_at: '2026-11-27T14:02:21Z' }
    expect(tiles({ provider }).duplicates).toMatchObject({ value: 3, note: '3 recipients received the same message more than once, measured at the provider.' })
  })

  it('is unknown, not zero, when the providers did not answer', () => {
    expect(tiles({ provider: null }).duplicates).toMatchObject({ value: null, sub: 'SMS and Email not reported', note: 'The providers did not say, so nothing was measured.' })
  })

  it('is unknown when one provider did not answer, because half of the run was not measured', () => {
    const provider: ProviderStats = { sms: channelStats(), email: null, checked_at: '2026-11-27T14:02:21Z' }
    expect(tiles({ provider }).duplicates).toMatchObject({ value: null, sub: 'Email not reported' })
  })
})
