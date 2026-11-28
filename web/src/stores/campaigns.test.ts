import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CampaignList, CampaignSummary } from '@/api'
import { audience, channelCounts, providerStats, channelStats, snapshot, stateCounts, sumCounts, summary } from '@/test/fixtures'
import { type FakeEventSource, installFakeEventSource, jsonResponse, problemResponse, stubFetch } from '@/test/helpers'
import { MAX_LIVE, useCampaignsStore } from './campaigns'

const NOW = new Date('2026-11-27T12:00:00Z')
const DAY = 86_400_000
const ago = (days: number) => new Date(NOW.getTime() - days * DAY).toISOString()

// n orders campaigns like the backend's UUIDv7 ids: a bigger n is a newer campaign.
const id = (n: number) => `0190e000-0000-7000-8000-${String(n).padStart(12, '0')}`
const camp = (n: number, over: Partial<CampaignSummary> = {}): CampaignSummary => summary({ id: id(n), name: `C${n}`, created_at: ago(1), updated_at: ago(1), ...over })
const delivered = (n: number) => stateCounts({ delivered: n })

let ES: ReturnType<typeof installFakeEventSource>
beforeEach(() => {
  setActivePinia(createPinia())
  // Only the date is faked: promises and microtasks stay real.
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
  ES = installFakeEventSource()
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

type Page = Pick<CampaignList, 'campaigns' | 'next'>
/** Answers the list by its `before` cursor and everything else by path; records what was asked. */
function serve(pages: Record<string, Page | Response>, others: Record<string, () => Response> = {}) {
  const asked: string[] = []
  const mock = stubFetch((input) => {
    const url = String(input)
    asked.push(url)
    const u = new URL(url, 'http://x')
    if (u.pathname === '/v1/campaigns') {
      const got = pages[u.searchParams.get('before') ?? '']
      if (!got) throw new Error(`no page for ${url}`)
      return got instanceof Response ? got : jsonResponse(got)
    }
    const other = others[u.pathname]
    if (!other) throw new Error(`unexpected ${url}`)
    return other()
  })
  return { asked, mock, lists: () => asked.filter((u) => u.startsWith('/v1/campaigns?')) }
}

describe('paging the list (FE3b row 1)', () => {
  it('loads the first page, 50 at a time, and keeps next for "Show more"', async () => {
    // Older than a week, so the headline has no reason to read further than this page.
    const old = (n: number) => camp(n, { created_at: ago(10) })
    const { lists } = serve({ '': { campaigns: [old(3), old(2)], next: id(2) } })
    const store = useCampaignsStore()
    await store.load()
    expect(lists()).toEqual(['/v1/campaigns?limit=50'])
    expect(store.rows.map((r) => r.name)).toEqual(['C3', 'C2'])
    expect(store.next).toBe(id(2))
    expect(store.status).toBe('ready')
  })

  it('loadMore asks with the cursor and appends, never twice for one cursor', async () => {
    const { lists } = serve({
      '': { campaigns: [camp(4), camp(3)], next: id(3) },
      [id(3)]: { campaigns: [camp(2), camp(1)], next: null },
    })
    const store = useCampaignsStore()
    await store.load()
    await Promise.all([store.loadMore(), store.loadMore()])
    expect(store.rows.map((r) => r.name)).toEqual(['C4', 'C3', 'C2', 'C1'])
    expect(store.next).toBeNull()
    await store.loadMore() // nothing left
    expect(lists()).toEqual(['/v1/campaigns?limit=50', `/v1/campaigns?limit=50&before=${id(3)}`])
  })

  it('an answer that is not a list is an error the screen can show, not a crash', async () => {
    stubFetch(new Response(null, { status: 204 }))
    const store = useCampaignsStore()
    await expect(store.load()).resolves.toBeUndefined()
    expect(store.status).toBe('error')
    expect(store.error).toMatchObject({ code: 'unexpected_response' })
  })

  it('a failed first load is an error with no rows; a failed "Show more" keeps what is shown and says so', async () => {
    serve({ '': problemResponse(503, { code: 'unavailable', detail: 'the database is busy' }) })
    const store = useCampaignsStore()
    await store.load()
    expect(store.status).toBe('error')
    expect(store.error).toMatchObject({ status: 503, code: 'unavailable' })
    expect(store.rows).toEqual([])

    serve({ '': { campaigns: [camp(2)], next: id(2) }, [id(2)]: problemResponse(503, { code: 'unavailable' }) })
    await store.load()
    expect(store.error).toBeNull()
    await store.loadMore()
    expect(store.rows).toHaveLength(1)
    expect(store.moreError).toMatchObject({ status: 503 })
    expect(store.next).toBe(id(2)) // and it can be tried again
  })
})

describe('the headline: sent in the last 7 days (FE3b row 4)', () => {
  it('sums sent (accepted, delivered, undelivered) over campaigns created in the last 7 days, and names how many', async () => {
    serve({
      '': {
        campaigns: [
          camp(4, { created_at: ago(1), totals: stateCounts({ delivered: 100, accepted: 20, skipped: 9, queued: 5 }) }),
          camp(3, { created_at: ago(6.9), totals: stateCounts({ undelivered: 7 }) }),
          camp(2, { created_at: ago(7.1), totals: delivered(5000) }), // older than a week: not counted
          camp(1, { created_at: ago(30), totals: delivered(9999) }),
        ],
        next: null,
      },
    })
    const store = useCampaignsStore()
    await store.load()
    expect(store.week).toEqual({ sent: 127, campaigns: 2, capped: false })
  })

  it('stops paging at the first campaign older than 7 days: no request past that page', async () => {
    const { lists } = serve({
      '': { campaigns: [camp(5), camp(4)], next: id(4) },
      [id(4)]: { campaigns: [camp(3), camp(2, { created_at: ago(8) })], next: id(2) },
      [id(2)]: { campaigns: [camp(1, { created_at: ago(9) })], next: null },
    })
    const store = useCampaignsStore()
    await store.load()
    expect(lists()).toHaveLength(2)
    expect(store.week?.campaigns).toBe(3)
  })

  it('stops at 200 campaigns and says it was capped when there are more', async () => {
    const all = Array.from({ length: 260 }, (_, i) => camp(1000 - i, { totals: delivered(1) }))
    const pages: Record<string, Page> = {}
    for (let p = 0; p < 6; p++) {
      const slice = all.slice(p * 50, p * 50 + 50)
      pages[p === 0 ? '' : all[p * 50 - 1]!.id] = { campaigns: slice, next: p < 5 ? slice.at(-1)!.id : null }
    }
    const { lists } = serve(pages)
    const store = useCampaignsStore()
    await store.load()
    expect(lists()).toHaveLength(4)
    expect(store.week).toEqual({ sent: 200, campaigns: 200, capped: true })
  })

  it('exactly 200 in the window and nothing after is not capped', async () => {
    const all = Array.from({ length: 200 }, (_, i) => camp(1000 - i, { totals: delivered(1) }))
    const pages: Record<string, Page> = {}
    for (let p = 0; p < 4; p++) {
      const slice = all.slice(p * 50, p * 50 + 50)
      pages[p === 0 ? '' : all[p * 50 - 1]!.id] = { campaigns: slice, next: p < 3 ? slice.at(-1)!.id : null }
    }
    serve(pages)
    const store = useCampaignsStore()
    await store.load()
    expect(store.week).toEqual({ sent: 200, campaigns: 200, capped: false })
  })

  it('has no number at all when a page it needed could not be read (a short count would be a false one)', async () => {
    serve({
      '': { campaigns: [camp(3)], next: id(3) },
      [id(3)]: problemResponse(503, { code: 'unavailable' }),
    })
    const store = useCampaignsStore()
    await store.load()
    expect(store.status).toBe('ready') // the list is fine
    expect(store.week).toBeNull()
  })

  it('reuses what it fetched: the list\'s first page is the headline\'s first page, and "Show more" finds the second one cached', async () => {
    const { lists } = serve({
      '': { campaigns: [camp(3)], next: id(3) },
      [id(3)]: { campaigns: [camp(2, { created_at: ago(9) })], next: null },
    })
    const store = useCampaignsStore()
    await store.load()
    await store.loadMore()
    expect(lists()).toHaveLength(2)
    expect(store.rows.map((r) => r.name)).toEqual(['C3', 'C2'])
  })
})

describe('the headline: duplicates on the last completed campaign (FE3b row 4)', () => {
  const stats = (id: string) => `/v1/campaigns/${id}/provider-stats`
  it('asks the provider about the most recent completed campaign, once, and adds both channels up', async () => {
    const { asked } = serve(
      { '': { campaigns: [camp(5, { status: 'sending' }), camp(4, { status: 'completed', name: 'Black Friday' }), camp(3, { status: 'completed' })], next: null } },
      { [stats(id(4))]: () => jsonResponse(providerStats({ sms: channelStats({ duplicate_recipients: 0 }), email: channelStats({ duplicate_recipients: 2 }) })) },
    )
    const store = useCampaignsStore()
    await store.load()
    expect(asked.filter((u) => u.includes('provider-stats'))).toEqual([stats(id(4))])
    expect(store.duplicates).toEqual({ value: 2, missing: [] })
  })

  it('lists a channel its provider could not report, and has no tile when neither could', async () => {
    serve(
      { '': { campaigns: [camp(4, { status: 'completed' })], next: null } },
      { [stats(id(4))]: () => jsonResponse(providerStats({ sms: channelStats(), email: null })) },
    )
    const store = useCampaignsStore()
    await store.load()
    expect(store.duplicates).toMatchObject({ value: 0, missing: ['email'] })

    serve(
      { '': { campaigns: [camp(4, { status: 'completed' })], next: null } },
      { [stats(id(4))]: () => jsonResponse(providerStats({ sms: null, email: null })) },
    )
    setActivePinia(createPinia())
    const fresh = useCampaignsStore()
    await fresh.load()
    expect(fresh.duplicates).toBeNull()
  })

  it('makes no call and shows nothing when no campaign has completed, or when the call fails', async () => {
    const { asked } = serve({ '': { campaigns: [camp(2, { status: 'sending' }), camp(1, { status: 'draft' })], next: null } })
    const store = useCampaignsStore()
    await store.load()
    expect(asked.some((u) => u.includes('provider-stats'))).toBe(false)
    expect(store.duplicates).toBeNull()

    serve({ '': { campaigns: [camp(4, { status: 'completed' })], next: null } }, { [stats(id(4))]: () => problemResponse(503, { code: 'unavailable' }) })
    setActivePinia(createPinia())
    const failing = useCampaignsStore()
    await failing.load()
    expect(failing.duplicates).toBeNull()
  })
})

describe('refreshing the list (FE3b row 2)', () => {
  it('re-reads the first page and merges: statuses update, new campaigns appear on top, rows loaded further down stay', async () => {
    const first = { '': { campaigns: [camp(4), camp(3, { status: 'sending' })], next: id(3) }, [id(3)]: { campaigns: [camp(2), camp(1)], next: null } }
    serve(first)
    const store = useCampaignsStore()
    await store.load()
    await store.loadMore()

    const { lists } = serve({ '': { campaigns: [camp(5), camp(4), camp(3, { status: 'completed' })], next: id(3) } })
    await store.refresh()
    expect(lists()).toEqual(['/v1/campaigns?limit=50']) // one request, not a re-walk
    expect(store.rows.map((r) => `${r.name}:${r.status}`)).toEqual(['C5:draft', 'C4:draft', 'C3:completed', 'C2:draft', 'C1:draft'])
    expect(store.next).toBeNull() // the end of what had been loaded
  })

  it('does nothing before the first load has answered: a refresh must not race it', async () => {
    const { lists } = serve({ '': { campaigns: [camp(2)], next: null } })
    const store = useCampaignsStore()
    await store.refresh()
    expect(lists()).toEqual([])
    expect(store.rows).toEqual([])
  })

  it('a failed refresh keeps the rows and says it failed; the next good one clears that', async () => {
    serve({ '': { campaigns: [camp(2)], next: null } })
    const store = useCampaignsStore()
    await store.load()
    serve({ '': problemResponse(503, { code: 'unavailable' }) })
    await store.refresh()
    expect(store.rows).toHaveLength(1)
    expect(store.refreshFailed).toBe(true)
    expect(store.status).toBe('ready')
    serve({ '': { campaigns: [camp(2)], next: null } })
    await store.refresh()
    expect(store.refreshFailed).toBe(false)
  })
})

describe('live rows (FE3b row 2)', () => {
  const liveOf = (n: number): FakeEventSource | undefined => ES.instances.find((s) => s.url === `/v1/campaigns/${id(n)}/live`)
  const sending = (n: number) => camp(n, { status: 'sending', audience: audience(1284), totals: stateCounts({ queued: 1000 }) })

  it(`opens a stream for each id it is told, at most ${MAX_LIVE}, and no more`, async () => {
    serve({ '': { campaigns: [sending(5), sending(4), sending(3), sending(2)], next: null } })
    const store = useCampaignsStore()
    await store.load()
    store.syncLive([id(5), id(4), id(3), id(2)])
    expect(ES.instances.map((s) => s.url)).toEqual([id(5), id(4), id(3)].map((n) => `/v1/campaigns/${n}/live`))
    expect(MAX_LIVE).toBe(3)
  })

  it('a snapshot updates its row: status, per-channel counts, sums, and when it was read', async () => {
    serve({ '': { campaigns: [sending(5)], next: null } })
    const store = useCampaignsStore()
    await store.load()
    store.syncLive([id(5)])
    const counts = channelCounts({ queued: 419, delivered: 683 }, { queued: 368, delivered: 600 })
    liveOf(5)!.emit('status', JSON.stringify(snapshot(id(5), { counts, totals: sumCounts(counts), at: '2026-11-27T11:59:59Z' })))
    const row = store.rows[0]!
    expect(row.counts).toEqual(counts)
    expect(row.totals.delivered).toBe(1283)
    expect(row.live_at).toBe('2026-11-27T11:59:59Z')
    expect(row.status).toBe('sending')

    const done = channelCounts({ delivered: 1102 }, { delivered: 968 })
    liveOf(5)!.emit('status', JSON.stringify(snapshot(id(5), { status: 'completed', counts: done, totals: sumCounts(done), completed_at: '2026-11-27T12:00:00Z' })))
    expect(store.rows[0]!.status).toBe('completed')
  })

  it('carries the reason of a campaign that failed under the stream', async () => {
    serve({ '': { campaigns: [sending(5)], next: null } })
    const store = useCampaignsStore()
    await store.load()
    store.syncLive([id(5)])
    liveOf(5)!.emit('status', JSON.stringify(snapshot(id(5), { status: 'failed', failure_reason: 'the audience could not be loaded after 8 attempts' })))
    expect(store.rows[0]).toMatchObject({ status: 'failed', failure_reason: 'the audience could not be loaded after 8 attempts' })
  })

  it('closes the streams of ids it is no longer told (a row left the view), keeps the rest, opens the new, and closes all on stop', async () => {
    serve({ '': { campaigns: [sending(5), sending(4), sending(3)], next: null } })
    const store = useCampaignsStore()
    await store.load()
    store.syncLive([id(5), id(4)])
    const [five, four] = [liveOf(5)!, liveOf(4)!]
    store.syncLive([id(4), id(3)])
    expect(five.closed).toBe(true)
    expect(four.closed).toBe(false)
    expect(ES.instances).toHaveLength(3) // 4 was kept, not reopened
    store.stopLive()
    expect(ES.instances.every((s) => s.closed)).toBe(true)
  })

  it('a snapshot counts toward the headline sent total, so the number moves with the row', async () => {
    serve({ '': { campaigns: [sending(5)], next: null } })
    const store = useCampaignsStore()
    await store.load()
    expect(store.week?.sent).toBe(0)
    store.syncLive([id(5)])
    const counts = channelCounts({ delivered: 50 }, { accepted: 25 })
    liveOf(5)!.emit('status', JSON.stringify(snapshot(id(5), { counts, totals: sumCounts(counts) })))
    expect(store.week?.sent).toBe(75)
  })

  it('a refresh that finds the row finished hands the row back to the list; one that still finds it sending keeps the live numbers', async () => {
    serve({ '': { campaigns: [sending(5), sending(4)], next: null } })
    const store = useCampaignsStore()
    await store.load()
    store.syncLive([id(5), id(4)])
    const counts = channelCounts({ delivered: 60 })
    for (const n of [5, 4]) liveOf(n)!.emit('status', JSON.stringify(snapshot(id(n), { counts, totals: sumCounts(counts) })))

    serve({ '': { campaigns: [camp(5, { status: 'completed', totals: delivered(70) }), sending(4)], next: null } })
    await store.refresh()
    expect(store.rows[0]).toMatchObject({ status: 'completed', counts: null })
    expect(store.rows[0]!.totals.delivered).toBe(70)
    expect(store.rows[1]!.counts).toEqual(counts)
  })

  it('tracks whether each stream is connected, so a row can say it is reconnecting', async () => {
    serve({ '': { campaigns: [sending(5)], next: null } })
    const store = useCampaignsStore()
    await store.load()
    store.syncLive([id(5)])
    liveOf(5)!.open()
    expect(store.liveState[id(5)]).toBe('open')
    liveOf(5)!.fail()
    liveOf(5)!.fail()
    liveOf(5)!.fail()
    expect(store.liveState[id(5)]).toBe('lost')
  })
})

describe('scheduled campaigns (FE9)', () => {
  const sched = (n: number, over: Partial<CampaignSummary> = {}) => camp(n, { status: 'scheduled', audience: audience(100), send_at: '2026-11-27T12:30:00Z', ...over })
  const asCampaign = (n: number, over: Record<string, unknown> = {}) => ({ id: id(n), status: 'scheduled', version: 5, send_at: '2026-11-27T12:30:00Z', ...over })

  it('a draft keeps the reason its schedule could not start, which the list itself carries', async () => {
    serve({ '': { campaigns: [camp(1, { status: 'draft', failure_reason: 'schedule_audience_empty' })], next: null } })
    const store = useCampaignsStore()
    await store.load()
    expect(store.rows[0]!.failure_reason).toBe('schedule_audience_empty')
  })

  it('cancelling reads the campaign for its version, sends it, and the row is a draft at once, with no schedule', async () => {
    const calls: Array<[string, unknown]> = []
    stubFetch((input, init) => {
      const u = new URL(String(input), 'http://x')
      if (u.pathname === '/v1/campaigns') return jsonResponse({ campaigns: [sched(1)], next: null })
      if (u.pathname === `/v1/campaigns/${id(1)}` && init?.method !== 'POST') return jsonResponse(asCampaign(1, { version: 7 }))
      if (u.pathname === `/v1/campaigns/${id(1)}/unschedule`) {
        calls.push([u.pathname, JSON.parse(String(init?.body))])
        return jsonResponse(asCampaign(1, { status: 'draft', version: 8, send_at: null }))
      }
      throw new Error(`unexpected ${u.pathname}`)
    })
    const store = useCampaignsStore()
    await store.load()
    await store.cancelSchedule(id(1))
    expect(calls).toEqual([[`/v1/campaigns/${id(1)}/unschedule`, { version: 7 }]])
    expect(store.rows[0]!.status).toBe('draft')
    expect(store.rows[0]!.send_at).toBeNull()
    expect(store.cancelling[id(1)]).toBeUndefined()
    expect(store.notes[id(1)]).toBeUndefined()
  })

  it('while the cancel is out the row says so, and a second press does nothing', async () => {
    let release: (r: Response) => void = () => undefined
    let posts = 0
    stubFetch((input, init) => {
      const u = new URL(String(input), 'http://x')
      if (u.pathname === '/v1/campaigns') return jsonResponse({ campaigns: [sched(1)], next: null })
      if (init?.method === 'POST') {
        posts++
        return new Promise<Response>((r) => (release = r)) as unknown as Response
      }
      return jsonResponse(asCampaign(1))
    })
    const store = useCampaignsStore()
    await store.load()
    const first = store.cancelSchedule(id(1))
    await vi.waitFor(() => expect(posts).toBe(1))
    expect(store.cancelling[id(1)]).toBe(true)
    await store.cancelSchedule(id(1))
    expect(posts).toBe(1)
    release(jsonResponse(asCampaign(1, { status: 'draft', send_at: null })))
    await first
    expect(store.cancelling[id(1)]).toBeUndefined()
  })

  it('a 409 refreshes the list, says it changed, and does not pretend it was cancelled', async () => {
    let listed = 0
    stubFetch((input, init) => {
      const u = new URL(String(input), 'http://x')
      if (u.pathname === '/v1/campaigns') return jsonResponse({ campaigns: [++listed === 1 ? sched(1) : sched(1, { status: 'sending', send_at: null })], next: null })
      if (init?.method === 'POST') return problemResponse(409, { code: 'conflict' })
      return jsonResponse(asCampaign(1, listed > 1 ? { status: 'sending', send_at: null } : {}))
    })
    const store = useCampaignsStore()
    await store.load()
    await store.cancelSchedule(id(1))
    expect(store.notes[id(1)]).toBe('It changed while you were looking: the list is up to date now.')
    expect(store.rows[0]!.status).toBe('sending')
  })

  it('any other failure leaves the row scheduled and says what went wrong', async () => {
    stubFetch((input, init) => {
      const u = new URL(String(input), 'http://x')
      if (u.pathname === '/v1/campaigns') return jsonResponse({ campaigns: [sched(1)], next: null })
      if (init?.method === 'POST') return problemResponse(503, { code: 'unavailable', detail: 'The database is busy.' })
      return jsonResponse(asCampaign(1))
    })
    const store = useCampaignsStore()
    await store.load()
    await store.cancelSchedule(id(1))
    expect(store.rows[0]!.status).toBe('scheduled')
    expect(store.notes[id(1)]).toBe('The schedule was not cancelled. The database is busy.')
  })
})
