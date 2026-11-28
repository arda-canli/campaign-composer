import { flushPromises } from '@vue/test-utils'
import type { Snapshot } from '@/api'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { channelCounts } from '@/test/fixtures'
import { FakeEventSource, installFakeEventSource, jsonResponse, problemResponse } from '@/test/helpers'
import { channelRun, CID, completedCampaign, failedCampaign, LIVE, liveBackend, liveSnapshot, paused, PATH, PROVIDER, provider, running, runStats, sendingCampaign, STATS } from '@/test/liveFixtures'
import { campaignOf, savedCampaign } from '@/test/composeFixtures'
import { scheduledCampaign } from '@/test/draftFixtures'
import { useVisibility } from '@/test/visibility'
import { useLiveStore } from './live'

// FE6 row 1, the data flow of the live screen: one stream of snapshots; the run's statistics every 3 s and
// the providers' own counts every 5 s, only while the campaign is being sent and the page is visible; one
// final read of each when the run ends; everything stopped when the screen goes. Fetch and EventSource are
// in-memory and only the timers are faked, so nothing here waits on a real clock.

const page = useVisibility()
let sources: typeof FakeEventSource
let store: ReturnType<typeof useLiveStore>

beforeEach(() => {
  setActivePinia(createPinia())
  sources = installFakeEventSource()
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  store = useLiveStore()
})
afterEach(() => {
  store.leave()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const SYSTEM = '/v1/system'
const counts = (be: { served: { to(path: string): string[] } }) => ({
  stats: be.served.to(STATS).length,
  provider: be.served.to(PROVIDER).length,
  system: be.served.to(SYSTEM).length,
})

async function opened(campaign = sendingCampaign(), extra: Parameters<typeof liveBackend>[1] = {}) {
  const be = liveBackend({ campaign }, extra)
  await store.open(CID)
  await flushPromises()
  return be
}

/** The server says the campaign is now in this status: a snapshot arrives on the stream. */
async function say(status: 'approving' | 'sending' | 'completed' | 'failed') {
  const [source] = sources.instances
  expect(source, 'a live stream').toBeDefined()
  source!.emit('status', JSON.stringify(liveSnapshot(channelCounts({ delivered: 10 }, { delivered: 5 }), { status })))
  await flushPromises()
}

describe('FE6 row 1: one stream of snapshots', () => {
  it('a campaign being sent opens exactly one stream, its own, and no more however many snapshots arrive', async () => {
    await opened()
    expect(sources.instances.map((s) => s.url)).toEqual([LIVE])
    await say('sending')
    await say('sending')
    await say('sending')
    expect(sources.instances).toHaveLength(1)
    expect(store.snapshot?.status).toBe('sending')
  })

  it('the numbers before the first snapshot are the campaign\'s own; the snapshot then takes over', async () => {
    await opened(sendingCampaign({ counts: channelCounts({ delivered: 7 }) }))
    expect(store.counts?.sms.delivered).toBe(7)
    await say('sending')
    expect(store.counts?.sms.delivered).toBe(10)
  })

  it('a campaign that cannot be read has an error and follows nothing', async () => {
    liveBackend({}, { [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'campaign not found' }) })
    await store.open(CID)
    await flushPromises()
    expect(store.loadStatus).toBe('error')
    expect(store.loadError?.status).toBe(404)
    expect(sources.instances).toHaveLength(0)
  })

  it('a draft has nothing to follow: no stream and no reads', async () => {
    const be = await opened(campaignOf({ status: 'draft' }))
    await vi.advanceTimersByTimeAsync(60_000)
    expect(sources.instances).toHaveLength(0)
    expect(counts(be)).toEqual({ stats: 0, provider: 0, system: 0 })
  })
})

describe('FE6 row 1: the statistics and the providers are read only while the campaign is being sent and the page is visible', () => {
  it('the statistics are read at once and then every 3 s, the providers at once and then every 5 s', async () => {
    const be = await opened()
    expect(counts(be)).toMatchObject({ stats: 1, provider: 1 })
    await vi.advanceTimersByTimeAsync(2999)
    expect(counts(be)).toMatchObject({ stats: 1, provider: 1 })
    await vi.advanceTimersByTimeAsync(1)
    expect(counts(be)).toMatchObject({ stats: 2, provider: 1 })
    await vi.advanceTimersByTimeAsync(2000) // 5 s
    expect(counts(be)).toMatchObject({ stats: 2, provider: 2 })
    await vi.advanceTimersByTimeAsync(10_000) // 15 s
    expect(counts(be)).toMatchObject({ stats: 6, provider: 4 })
  })

  it('the services strip is read at once and then every 15 s, so health is as fresh as the run', async () => {
    const be = await opened()
    expect(counts(be).system).toBe(1)
    await vi.advanceTimersByTimeAsync(14_999)
    expect(counts(be).system).toBe(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(counts(be).system).toBe(2)
  })

  it('a campaign that is still being queued (approving) is read the same way, and going on to sending changes nothing', async () => {
    const be = await opened(sendingCampaign({ status: 'approving', materialized_at: null }))
    expect(counts(be)).toMatchObject({ stats: 1, provider: 1 })
    await say('sending')
    expect(counts(be)).toMatchObject({ stats: 1, provider: 1 })
    expect(sources.instances).toHaveLength(1)
  })

  it('a hidden page reads nothing; when it is seen again the statistics and the providers are read at once', async () => {
    const be = await opened()
    page.set('hidden')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(counts(be)).toMatchObject({ stats: 1, provider: 1, system: 1 })
    page.set('visible')
    await flushPromises()
    expect(counts(be)).toMatchObject({ stats: 2, provider: 2, system: 2 })
  })

  it('a read that fails keeps the last good numbers and the polling going; the next good one clears the failure', async () => {
    let n = 0
    const answer = runStats(channelRun({ retries: 4 }), null)
    const be = await opened(sendingCampaign(), {
      [STATS]: () => (++n === 2 ? problemResponse(503, { code: 'unavailable', detail: 'try again' }) : jsonResponse(answer)),
    })
    const first = store.stats
    expect(first).not.toBeNull()
    expect(store.statsFailed).toBe(false)
    await vi.advanceTimersByTimeAsync(3000)
    expect(store.stats).toEqual(first)
    expect(store.statsFailed).toBe(true)
    await vi.advanceTimersByTimeAsync(3000)
    expect(store.statsFailed).toBe(false)
    expect(counts(be).stats).toBe(3)
  })
})

describe('FE6 row 1: when the run ends, polling stops after one last read of each', () => {
  it.each(['completed', 'failed'] as const)('becoming %s stops the polling and reads the statistics and the providers once more', async (end) => {
    const be = await opened()
    await vi.advanceTimersByTimeAsync(3000)
    const before = counts(be)
    await say(end)
    expect(counts(be)).toMatchObject({ stats: before.stats + 1, provider: before.provider + 1 })
    await vi.advanceTimersByTimeAsync(120_000)
    expect(counts(be)).toMatchObject({ stats: before.stats + 1, provider: before.provider + 1, system: before.system + 1 })
    expect(vi.getTimerCount()).toBe(0)
  })

  it('the stream is closed with the last snapshot: a finished run has nothing more to say', async () => {
    await opened()
    expect(sources.instances[0]!.closed).toBe(false)
    await say('completed')
    expect(sources.instances[0]!.closed).toBe(true)
  })

  it('a snapshot that repeats the end does not read again', async () => {
    const be = await opened()
    await say('completed')
    const after = counts(be)
    await say('completed')
    await say('completed')
    expect(counts(be)).toEqual(after)
  })

  it('a campaign opened already finished is read once, not followed', async () => {
    const be = await opened(completedCampaign())
    await vi.advanceTimersByTimeAsync(120_000)
    expect(counts(be)).toEqual({ stats: 1, provider: 1, system: 1 })
    expect(sources.instances).toHaveLength(0)
    expect(store.status).toBe('completed')
  })

  it('a campaign opened already failed is read once too', async () => {
    const be = await opened(failedCampaign())
    await vi.advanceTimersByTimeAsync(120_000)
    expect(counts(be)).toEqual({ stats: 1, provider: 1, system: 1 })
    expect(store.status).toBe('failed')
  })
})

describe('FE6 row 1: everything is stopped when the screen goes', () => {
  it('leaving closes the stream, clears every timer and ends the requests in flight', async () => {
    let seen: AbortSignal | undefined
    const be = await opened(sendingCampaign(), {
      [STATS]: (_u, init) => {
        seen = init?.signal ?? undefined
        return new Promise<Response>(() => {})
      },
    })
    expect(seen?.aborted).toBe(false)
    store.leave()
    expect(sources.instances[0]!.closed).toBe(true)
    expect(seen?.aborted).toBe(true)
    expect(vi.getTimerCount()).toBe(0)
    const after = counts(be)
    await vi.advanceTimersByTimeAsync(120_000)
    expect(counts(be)).toEqual(after)
  })

  it('the last reads of a finished run are ended too when the screen goes before they answer', async () => {
    const seen: AbortSignal[] = []
    await opened(completedCampaign(), {
      [STATS]: (_u, init) => {
        if (init?.signal) seen.push(init.signal)
        return new Promise<Response>(() => {})
      },
    })
    expect(seen).toHaveLength(1)
    expect(seen[0]!.aborted).toBe(false)
    store.leave()
    expect(seen[0]!.aborted).toBe(true)
  })

  it('a snapshot or an answer that arrives after leaving changes nothing and starts nothing', async () => {
    const be = await opened()
    store.leave()
    sources.instances[0]!.emit('status', JSON.stringify(liveSnapshot(channelCounts({ delivered: 99 }), { status: 'completed' })))
    await flushPromises()
    expect(store.snapshot).toBeNull()
    expect(counts(be)).toMatchObject({ stats: 1, provider: 1 })
    expect(vi.getTimerCount()).toBe(0)
  })

  it('opening another campaign lets go of the first: its stream is closed and it is no longer polled', async () => {
    const other = '0190e000-0000-7000-8000-0000000000c2'
    const be = await opened(sendingCampaign(), {
      [`/v1/campaigns/${other}`]: () => sendingCampaign({ id: other }),
      [`/v1/campaigns/${other}/stats`]: () => runStats(channelRun(), null),
      [`/v1/campaigns/${other}/provider-stats`]: () => provider(),
    })
    await store.open(other)
    await flushPromises()
    expect(sources.instances[0]!.closed).toBe(true)
    expect(sources.instances.map((s) => s.url)).toEqual([LIVE, `/v1/campaigns/${other}/live`])
    expect(sources.instances[1]!.closed).toBe(false)
    expect(store.campaignId).toBe(other)
    // The first campaign is no longer asked about, only the second.
    const asked = be.served.asked.length
    await vi.advanceTimersByTimeAsync(3000)
    const since = be.served.asked.slice(asked)
    expect(since.length).toBeGreaterThan(0)
    expect(since.every((a) => a.includes(other) || a.includes('/v1/system'))).toBe(true)
  })
})

async function snap0(source: FakeEventSource, pacing: Snapshot['pacing']) {
  source.emit('status', JSON.stringify(liveSnapshot(channelCounts({ queued: 10 }, { queued: 5 }), { pacing })))
  await flushPromises()
}

describe('FE6 row 6: the event log is only what this page watched change', () => {
  const snap = async (status: 'approving' | 'sending' | 'completed' | 'failed', over: Parameters<typeof liveSnapshot>[1] = {}, counts = channelCounts({ queued: 10 }, { queued: 5 })) => {
    sources.instances[0]!.emit('status', JSON.stringify(liveSnapshot(counts, { status, ...over })))
    await flushPromises()
  }
  const texts = () => store.log.map((l) => l.text)

  it('starts empty, however much had already happened: nothing is made up for the time before the page was open', async () => {
    await opened(sendingCampaign({ counts: channelCounts({ skipped: 3, delivered: 50 }) }))
    expect(store.log).toEqual([])
    await snap('sending', {}, channelCounts({ skipped: 3, delivered: 60 }))
    expect(store.log).toEqual([])
  })

  it('a message moving on from one state to another is not an event: only the changes that were listed are', async () => {
    await opened()
    await snap('sending', {}, channelCounts({ queued: 590, delivered: 500 }, { queued: 400, delivered: 560 }))
    await snap('sending', {}, channelCounts({ queued: 300, delivered: 800, failed: 3 }, { queued: 100, delivered: 880 }))
    expect(store.log).toEqual([])
  })

  it('keeps the entries newest first, each with the time the server stamped, and numbers them apart', async () => {
    await opened(sendingCampaign({ status: 'approving', materialized_at: null, counts: channelCounts() }))
    await snap('sending', { at: '2026-11-27T14:02:07Z' })
    await snap('sending', { at: '2026-11-27T14:02:09Z', pacing: { sms: paused('2026-11-27T14:02:10.120Z'), email: running } })
    await snap('sending', { at: '2026-11-27T14:02:12Z', pacing: { sms: running, email: running } })
    expect(texts()).toEqual([
      'sms · resumed',
      expect.stringContaining('sms · paused · the provider asked us to slow down (429) · until'),
      'sending started · 15 messages queued',
    ])
    expect(store.log.map((l) => l.at)).toEqual(['2026-11-27T14:02:12Z', '2026-11-27T14:02:09Z', '2026-11-27T14:02:06Z'])
    expect(new Set(store.log.map((l) => l.id)).size).toBe(3)
  })

  it('does not say a change twice when the stream repeats a snapshot (a heartbeat does)', async () => {
    await opened()
    await snap('sending', { pacing: { sms: paused('2026-11-27T14:02:10Z'), email: running } })
    await snap('sending', { pacing: { sms: paused('2026-11-27T14:02:10Z'), email: running } })
    await snap('sending', { pacing: { sms: paused('2026-11-27T14:02:10Z'), email: running } })
    expect(store.log).toHaveLength(1)
  })

  it('a rise in the skipped count is an entry, and a throttle that could not be read is not a resume', async () => {
    await opened(sendingCampaign({ counts: channelCounts({ skipped: 1 }) }))
    await snap('sending', { pacing: { sms: paused('2026-11-27T14:02:10Z'), email: running } }, channelCounts({ skipped: 4 }))
    await snap('sending', { pacing: null }, channelCounts({ skipped: 4 }))
    expect(texts()).toEqual([expect.stringContaining('sms · +3 skipped'), expect.stringContaining('sms · paused')])
  })

  it('the first read of the statistics is the baseline; a rise in the retries after it is an entry stamped with that read\'s time', async () => {
    let current = runStats(channelRun({ retries: 2, retries_by_cause: { rate_limited: 0, unavailable: 2, timeout: 0, network: 0, replays: 0 } }), null, '2026-11-27T14:02:10Z')
    await opened(sendingCampaign(), { [STATS]: () => current })
    expect(store.log).toEqual([])
    current = runStats(channelRun({ retries: 5, retries_by_cause: { rate_limited: 0, unavailable: 4, timeout: 1, network: 0, replays: 1 } }), null, '2026-11-27T14:02:13Z')
    await vi.advanceTimersByTimeAsync(3000)
    expect(texts()).toEqual([expect.stringContaining('sms · +1 replay'), 'sms · +3 retries · 2 × 5xx or unreadable answer · 1 × timeout'])
    expect(store.log.map((l) => l.at)).toEqual(['2026-11-27T14:02:13Z', '2026-11-27T14:02:13Z'])
    // The next read is measured against this one, not against the first.
    current = runStats(channelRun({ retries: 6, retries_by_cause: { rate_limited: 0, unavailable: 5, timeout: 1, network: 0, replays: 1 } }), null, '2026-11-27T14:02:16Z')
    await vi.advanceTimersByTimeAsync(3000)
    expect(texts()[0]).toBe('sms · +1 retry · 5xx or unreadable answer')
  })

  it('the log of one campaign is not measured against another: opening a different campaign starts from nothing', async () => {
    const other = '0190e000-0000-7000-8000-0000000000c2'
    const five = runStats(channelRun({ retries_by_cause: { rate_limited: 0, unavailable: 5, timeout: 0, network: 0, replays: 0 } }), null)
    const seven = runStats(channelRun({ retries_by_cause: { rate_limited: 0, unavailable: 7, timeout: 0, network: 0, replays: 0 } }), null)
    await opened(sendingCampaign(), {
      [STATS]: () => five,
      [`/v1/campaigns/${other}`]: () => sendingCampaign({ id: other }),
      [`/v1/campaigns/${other}/stats`]: () => seven,
      [`/v1/campaigns/${other}/provider-stats`]: () => provider(),
    })
    await snap0(sources.instances[0]!, { sms: paused('2026-11-27T14:02:10Z'), email: running })
    expect(store.log).toHaveLength(1)
    await store.open(other)
    await flushPromises()
    sources.instances[1]!.emit('status', JSON.stringify(liveSnapshot(channelCounts(), { pacing: { sms: running, email: running } })))
    await flushPromises()
    expect(store.log).toEqual([])
  })

  it('keeps the newest 200 and no more', async () => {
    await opened()
    for (let i = 0; i < 250; i++) {
      await snap('sending', { pacing: { sms: i % 2 === 0 ? paused('2026-11-27T14:02:10Z') : running, email: running } })
    }
    expect(store.log).toHaveLength(200)
    expect(texts()[0]).toBe('sms · resumed')
  })

  it('forgets the log when the screen goes', async () => {
    await opened()
    await snap('sending', { pacing: { sms: paused('2026-11-27T14:02:10Z'), email: running } })
    expect(store.log).toHaveLength(1)
    store.leave()
    expect(store.log).toEqual([])
  })
})

describe('FE9: a scheduled campaign waits for its time (D-023)', () => {
  const waiting = () => scheduledCampaign({ send_at: '2026-11-27T14:00:00Z', counts: channelCounts() })

  it('is followed on its own stream, so the start is seen when it comes, and nothing else is read: there is no run yet', async () => {
    const be = await opened(waiting())
    expect(sources.instances.map((s) => s.url)).toEqual([LIVE])
    expect(store.status).toBe('scheduled')
    expect(store.scheduled).toBe(true)
    expect(store.sendAt).toBe('2026-11-27T14:00:00Z')
    expect(store.active).toBe(false)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(counts(be)).toEqual({ stats: 0, provider: 0, system: 0 })
  })

  it('when the stream says it is approving, the page becomes the live one by itself: reads begin, and the log says the time came', async () => {
    const be = await opened(waiting())
    await say('approving')
    expect(store.scheduled).toBe(false)
    expect(store.active).toBe(true)
    await vi.advanceTimersByTimeAsync(0)
    expect(counts(be).stats).toBeGreaterThan(0)
    expect(store.log.map((l) => l.text)).toEqual(['its time came: the audience was counted again and the messages are being queued'])
  })

  it('and sending, straight after, says the send started', async () => {
    await opened(waiting())
    await say('approving')
    await say('sending')
    expect(store.log.map((l) => l.text)[0]).toMatch(/^sending started/)
    expect(store.log).toHaveLength(2)
  })

  it('cancelling sends the version, closes the stream, and the page is a draft', async () => {
    const be = await opened(waiting(), { [`POST ${PATH}/unschedule`]: () => savedCampaign({ status: 'draft', version: 4, send_at: null }) })
    await store.cancelSchedule()
    expect(JSON.parse(String(be.served.mock.mock.calls.find(([u]) => String(u).endsWith('/unschedule'))![1]!.body))).toEqual({ version: 3 })
    expect(store.status).toBe('draft')
    expect(store.scheduled).toBe(false)
    expect(sources.instances[0]!.closed).toBe(true)
    expect(store.cancelling).toBe(false)
  })

  it('a cancel that lost to the start takes the campaign as it is now and follows it', async () => {
    await opened(waiting(), { [`POST ${PATH}/unschedule`]: () => problemResponse(409, { code: 'conflict' }) })
    const [first] = sources.instances
    // The server has moved on by the time the page reads it again.
    liveBackend({ campaign: sendingCampaign() }, { [`POST ${PATH}/unschedule`]: () => problemResponse(409, { code: 'conflict' }) })
    await store.cancelSchedule()
    expect(store.status).toBe('sending')
    expect(store.active).toBe(true)
    expect(first!.closed).toBe(false)
  })

  it('a cancel that failed leaves it scheduled and says why', async () => {
    await opened(waiting(), { [`POST ${PATH}/unschedule`]: () => problemResponse(503, { code: 'unavailable', detail: 'try later' }) })
    await store.cancelSchedule()
    expect(store.scheduled).toBe(true)
    expect(store.cancelError).toBe('try later')
    expect(store.cancelling).toBe(false)
  })
})
