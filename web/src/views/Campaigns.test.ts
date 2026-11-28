import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CampaignList, CampaignSummary } from '@/api'
import { audience, channelCounts, channelStats, providerStats, queue, service, snapshot, stateCounts, sumCounts, summary, system } from '@/test/fixtures'
import { installFakeEventSource, jsonResponse, problemResponse } from '@/test/helpers'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { testRouter } from '@/test/router'
import { serve, type Served } from '@/test/serve'
import { absoluteTime, clockTime, relativeTime } from '@/utils/time'
import Campaigns from './Campaigns.vue'
import { EXAMPLE_BRIEFS } from './campaigns/examples'

useFrameClock()

const NOW = new Date('2026-11-27T12:00:00Z')
const DAY = 86_400_000
const ago = (days: number) => new Date(NOW.getTime() - days * DAY).toISOString()
const id = (n: number) => `0190e000-0000-7000-8000-${String(n).padStart(12, '0')}`
// A bigger n is a newer campaign, as with the backend's UUIDv7 ids.
const camp = (n: number, over: Partial<CampaignSummary> = {}): CampaignSummary =>
  summary({ id: id(n), name: `Campaign ${n}`, created_at: ago(1), updated_at: ago(0.01), ...over })
const sendingRow = (n: number, over: Partial<CampaignSummary> = {}) =>
  camp(n, { status: 'sending', audience: audience(1284), totals: stateCounts({ queued: 400, delivered: 100 }), ...over })

let ES: ReturnType<typeof installFakeEventSource>
let mounted: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  // Dates and timeouts are the test's: polling and "3 min ago" move only when it says. Promises stay real.
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(NOW)
  // Numbers paint at once, so a test reads the value and not a frame of the count.
  setReduced(true)
  ES = installFakeEventSource()
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
})

type Page = Pick<CampaignList, 'campaigns' | 'next'>

/** The backend of the screen: the list by cursor, /v1/system, and whatever else a test adds. */
function backend(pages: Record<string, Page | Response> | CampaignSummary[], extra: Parameters<typeof serve>[0] = {}): Served {
  const byCursor = Array.isArray(pages) ? { '': { campaigns: pages, next: null } } : pages
  return serve({
    '/v1/campaigns': (url) => {
      const got = byCursor[url.searchParams.get('before') ?? '']
      if (!got) throw new Error('no such page')
      return got
    },
    '/v1/system': () => system(),
    ...extra,
  })
}

async function open(path = '/app') {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = testRouter(path)
  await router.isReady()
  const w = mount(Campaigns, { global: { plugins: [pinia, router] }, attachTo: document.body })
  mounted = w
  await flushPromises()
  return { w, router }
}

const rowOf = (w: VueWrapper, n: number) => w.get(`tr[data-id="${id(n)}"]`)
const cell = (w: VueWrapper, n: number, label: string) => rowOf(w, n).get(`td[data-label="${label}"]`)
const flapText = (el: { get(sel: string): { text(): string } }) => el.get('.dp-flap .dp-sr').text()
const names = (w: VueWrapper) => w.findAll('tbody tr[data-id] .dp-table__link').map((a) => a.text())
const tiles = (w: VueWrapper) =>
  Object.fromEntries(
    w.findAll('.dp-tally__item').map((t) => [t.get('.dp-tally__label').text(), { value: t.find('.dp-flap .dp-sr').text(), sub: t.find('.dp-tally__sub').text() }]),
  )
/** One tile by its label; a missing tile is the failure, so it throws rather than returning undefined. */
const tile = (w: VueWrapper, label: string) => {
  const t = tiles(w)[label]
  if (!t) throw new Error(`no tile "${label}" among ${Object.keys(tiles(w)).join(', ')}`)
  return t
}
const filterButtons = (w: VueWrapper) => w.findAll('.pg-filter button')
/** Presses a filter and lets the route it writes settle. */
const pick = async (w: VueWrapper, label: string) => {
  await filterButton(w, label).trigger('click')
  await flushPromises()
}
/** Types in the search box and lets the route it writes settle. */
const type = async (w: VueWrapper, text: string) => {
  await w.get('input[type="search"]').setValue(text)
  await flushPromises()
}
const filterButton = (w: VueWrapper, label: string) => {
  const b = filterButtons(w).find((x) => x.text().startsWith(label))
  if (!b) throw new Error(`no filter ${label}`)
  return b
}

describe('the list (FE3b row 1)', () => {
  const rows = () => [
    camp(7, { name: 'Sepet hatırlatma · %30', status: 'sending', audience: audience(1284), totals: stateCounts({ queued: 400, delivered: 100 }) }),
    camp(6, { name: 'Doğum günü hediye çeki', status: 'approving', audience: audience(398) }),
    camp(5, { name: 'Yeni üyelere hoş geldin', status: 'draft', audience: audience(612) }),
    camp(4, { name: 'Taslak', status: 'draft' }),
    camp(3, { name: 'Çalışan taslak', status: 'draft', composing: true, audience: audience(5) }),
    camp(2, { name: 'Fiyat alarmı', status: 'failed', audience: audience(900), totals: stateCounts({ failed: 12 }), updated_at: ago(1) }),
    camp(1, { name: 'Black Friday', status: 'completed', audience: audience(4210), totals: stateCounts({ delivered: 4117, undelivered: 93, skipped: 3 }), updated_at: ago(3) }),
  ]

  it('renders the row of the mock: name, the sentence of its status, the pill, sent, delivered and the update time', async () => {
    backend(rows())
    const { w } = await open()
    expect(names(w)).toEqual(['Sepet hatırlatma · %30', 'Doğum günü hediye çeki', 'Yeni üyelere hoş geldin', 'Taslak', 'Çalışan taslak', 'Fiyat alarmı', 'Black Friday'])
    const sub = (n: number) => rowOf(w, n).get('.pg-sub').text()
    expect(sub(7)).toBe('1,284 people · on the press now')
    expect(sub(6)).toBe('398 people · signed off, queuing the messages')
    expect(sub(5)).toBe("612 people · Claude's proposal is ready to review")
    expect(sub(4)).toBe('no audience yet · open it to write the brief')
    expect(sub(3)).toBe('composing…')
    expect(sub(2)).toBe('stopped before it finished · open it to see what happened')
    expect(rowOf(w, 2).get('.pg-sub').classes()).toContain('pg-sub--bad')
    expect(sub(1)).toBe('4,210 people · finished')
    expect(rowOf(w, 1).get('.pg-sub').classes()).not.toContain('pg-sub--bad')
    expect(['sending', 'approving', 'draft', 'draft', 'draft', 'failed', 'completed']).toEqual([7, 6, 5, 4, 3, 2, 1].map((n) => cell(w, n, 'Status').text()))
    expect(cell(w, 1, 'Status').get('.dp-status').classes()).toContain('dp-status--completed')
  })

  it('shows sent and delivered from the totals: delivered percent when settled, "–" for a draft, "callbacks arriving" while it runs', async () => {
    backend(rows())
    const { w } = await open()
    // Black Friday: 4,117 delivered + 93 undelivered = 4,210 sent.
    expect(cell(w, 1, 'Sent').text()).toBe('4,210')
    expect(cell(w, 1, 'Delivered').text()).toBe('4,117 97.8%')
    expect(cell(w, 2, 'Sent').text()).toBe('0')
    expect(cell(w, 2, 'Delivered').text()).toBe('–')
    expect(cell(w, 5, 'Sent').text()).toBe('–')
    expect(cell(w, 5, 'Delivered').text()).toBe('–')
    // Sending: 100 delivered of 500 messages.
    expect(flapText(cell(w, 7, 'Sent'))).toBe('100')
    expect(cell(w, 7, 'Sent').text()).toContain('/ 500')
    expect(flapText(cell(w, 7, 'Delivered'))).toBe('100')
    expect(cell(w, 7, 'Delivered').text()).toContain('callbacks arriving')
  })

  it('writes the update time relative, with the absolute moment in a title', async () => {
    backend(rows())
    const { w } = await open()
    const t = cell(w, 1, 'Updated').get('time')
    expect(t.text()).toBe(relativeTime(ago(3), NOW))
    expect(t.attributes('title')).toBe(absoluteTime(ago(3)))
    expect(t.attributes('datetime')).toBe(ago(3))
    expect(cell(w, 6, 'Updated').get('time').text()).toBe('14 min ago')
  })

  it('has no Duplicates column and no Scheduled status: the list cannot say them truthfully', async () => {
    backend(rows())
    const { w } = await open()
    expect(w.findAll('thead th').map((th) => th.text())).toEqual(['Campaign', 'Status', 'Progress per channel', 'Sent', 'Delivered', 'Updated'])
  })

  it.each([
    [5, 'review', 'a draft with a proposal goes to review'],
    [4, 'compose', 'a draft without one goes to compose'],
    [6, 'live', 'an approving campaign goes to live'],
    [7, 'live', 'a sending campaign goes to live'],
    [1, 'report', 'a completed campaign goes to the report'],
    [2, 'report', 'a failed campaign goes to the report'],
  ])('row %i: %s', async (n, name, _why) => {
    backend(rows())
    const { w, router } = await open()
    expect(rowOf(w, n).get('a.dp-table__link').attributes('href')).toBe(`/app/c/${id(n)}/${name}`)
    await rowOf(w, n).trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe(name)
    expect(router.currentRoute.value.params.id).toBe(id(n))
  })

  it('"Show more" loads the next page with its cursor and appends it, and goes away on the last page', async () => {
    const old = (n: number) => camp(n, { created_at: ago(30) })
    const s = backend({ '': { campaigns: [old(4), old(3)], next: id(3) }, [id(3)]: { campaigns: [old(2), old(1)], next: null } })
    const { w } = await open()
    const more = () => w.findAll('button').find((b) => b.text() === 'Show more')
    expect(more()).toBeDefined()
    await more()!.trigger('click')
    await flushPromises()
    expect(s.to('/v1/campaigns').at(-1)).toBe(`GET /v1/campaigns?limit=50&before=${id(3)}`)
    expect(names(w)).toEqual(['Campaign 4', 'Campaign 3', 'Campaign 2', 'Campaign 1'])
    expect(more()).toBeUndefined()
  })

  it('a failed "Show more" says so and can be tried again', async () => {
    const old = (n: number) => camp(n, { created_at: ago(30) })
    backend({ '': { campaigns: [old(2)], next: id(2) }, [id(2)]: problemResponse(503, { code: 'unavailable', detail: 'the database is busy; try again' }) })
    const { w } = await open()
    await w.findAll('button').find((b) => b.text() === 'Show more')!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('the database is busy; try again')
    expect(names(w)).toEqual(['Campaign 2'])
    expect(w.findAll('button').some((b) => b.text() === 'Show more')).toBe(true)
  })
})

describe('live rows (FE3b row 2)', () => {
  const liveOf = (n: number) => ES.instances.find((s) => s.url === `/v1/campaigns/${id(n)}/live`)
  const open4 = () => backend([sendingRow(9), sendingRow(8), sendingRow(7), sendingRow(6), camp(5, { status: 'completed', audience: audience(10), totals: stateCounts({ delivered: 10 }) })])

  it('opens at most three streams for the approving and sending rows, newest first', async () => {
    open4()
    await open()
    expect(ES.instances.map((s) => s.url).sort()).toEqual([9, 8, 7].map((n) => `/v1/campaigns/${id(n)}/live`).sort())
  })

  it('shows SMS and email progress from the snapshot, "683 / 1,102", and the bars follow', async () => {
    backend([sendingRow(9)])
    const { w } = await open()
    const counts = channelCounts({ queued: 400, sending: 19, delivered: 683 }, { queued: 368, delivered: 600 })
    liveOf(9)!.emit('status', JSON.stringify(snapshot(id(9), { counts, totals: sumCounts(counts), at: '2026-11-27T12:00:13Z' })))
    await flushPromises()
    const bars = rowOf(w, 9).findAll('.pg-prog__row')
    expect(bars.map((b) => [b.get('.pg-prog__ch').text(), b.get('.pg-prog__val').text()])).toEqual([
      ['SMS', '683 / 1,102'],
      ['Email', '600 / 968'],
    ])
    expect(bars[0]!.get('.dp-progress').classes()).toContain('dp-progress--sms')
    expect(bars[1]!.get('.dp-progress').classes()).toContain('dp-progress--email')
    expect(bars[0]!.get('.dp-progress').attributes('style')).toMatch(/--p:\s*0\.62/)
    expect(flapText(cell(w, 9, 'Sent'))).toBe('1,283')
  })

  it('says live, with the time of the snapshot, while the stream delivers; says reconnecting when it is lost', async () => {
    backend([sendingRow(9)])
    const { w } = await open()
    liveOf(9)!.open()
    liveOf(9)!.emit('status', JSON.stringify(snapshot(id(9), { at: ago(0) })))
    await flushPromises()
    expect(cell(w, 9, 'Updated').text()).toMatch(/^live · /)
    expect(flapText(cell(w, 9, 'Updated'))).toBe(clockTime(ago(0)))
    expect(cell(w, 9, 'Updated').find('time').exists()).toBe(false)
    for (let i = 0; i < 3; i++) liveOf(9)!.fail()
    await flushPromises()
    expect(cell(w, 9, 'Updated').text()).toContain('reconnecting')
  })

  it('a snapshot that says completed turns the row over and its stream is closed', async () => {
    backend([sendingRow(9)])
    const { w } = await open()
    const done = channelCounts({ delivered: 1102 }, { delivered: 968 })
    liveOf(9)!.emit('status', JSON.stringify(snapshot(id(9), { status: 'completed', counts: done, totals: sumCounts(done) })))
    await flushPromises()
    expect(cell(w, 9, 'Status').text()).toBe('completed')
    expect(rowOf(w, 9).get('a.dp-table__link').attributes('href')).toBe(`/app/c/${id(9)}/report`)
    expect(liveOf(9)!.closed).toBe(true)
  })

  it('closes every stream when the page goes', async () => {
    open4()
    const { w } = await open()
    expect(ES.instances.filter((s) => !s.closed)).toHaveLength(3)
    w.unmount()
    mounted = undefined
    expect(ES.instances.every((s) => s.closed)).toBe(true)
  })

  it('closes the stream of a row the filter takes out of view, and opens it again when it returns', async () => {
    open4()
    const { w } = await open()
    await pick(w, 'Completed')
    expect(ES.instances.every((s) => s.closed)).toBe(true)
    const before = ES.instances.length
    await pick(w, 'Sending')
    expect(ES.instances.slice(before).filter((s) => !s.closed)).toHaveLength(3)
  })

  it('rows past the third have no stream; they catch up with the list refresh every 10 s', async () => {
    const s = open4()
    const { w } = await open()
    expect(ES.instances.some((i) => i.url.includes(id(6)))).toBe(false)
    expect(cell(w, 6, 'Status').text()).toBe('sending')

    const before = s.to('/v1/campaigns').length
    serve({
      '/v1/campaigns': () => ({ campaigns: [sendingRow(9), sendingRow(8), sendingRow(7), camp(6, { status: 'completed', audience: audience(1284), totals: stateCounts({ delivered: 500 }) })], next: null }),
      '/v1/system': () => system(),
    })
    await vi.advanceTimersByTimeAsync(9999)
    expect(s.to('/v1/campaigns').length).toBe(before)
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(cell(w, 6, 'Status').text()).toBe('completed')
  })
})

describe('filters and search (FE3b row 3)', () => {
  const mixed = () => [
    camp(8, { name: 'Sepet hatırlatma', status: 'sending', audience: audience(10) }),
    camp(7, { name: 'Hoş geldin', status: 'approving' }),
    camp(6, { name: 'Doğum günü', status: 'draft', audience: audience(398) }),
    camp(5, { name: 'Yeni üyeler', status: 'draft', audience: audience(612) }),
    camp(4, { name: 'Boş taslak', status: 'draft' }),
    camp(3, { name: 'Black Friday', status: 'completed', audience: audience(10), totals: stateCounts({ delivered: 10 }) }),
    camp(2, { name: 'Kış koleksiyonu', status: 'completed', audience: audience(10), totals: stateCounts({ delivered: 10 }) }),
    camp(1, { name: 'Fiyat alarmı', status: 'failed' }),
  ]

  it('offers All, Sending, Scheduled, Needs you, Completed and Failed with counts over the loaded rows', async () => {
    backend(mixed())
    const { w } = await open()
    expect(filterButtons(w).map((b) => [b.text().replace(/\d+$/, ''), b.get('b').text()])).toEqual([
      ['All', '8'],
      ['Sending', '2'],
      ['Scheduled', '0'],
      ['Needs you', '2'],
      ['Completed', '2'],
      ['Failed', '1'],
    ])
    expect(filterButton(w, 'All').attributes('aria-pressed')).toBe('true')
  })

  it('a filter shows its rows only, and presses its button; "Needs you" is a draft with a proposal, never an approving campaign', async () => {
    backend(mixed())
    const { w } = await open()
    await pick(w, 'Needs you')
    expect(names(w)).toEqual(['Doğum günü', 'Yeni üyeler'])
    expect(filterButton(w, 'Needs you').attributes('aria-pressed')).toBe('true')
    expect(filterButton(w, 'All').attributes('aria-pressed')).toBe('false')
    await pick(w, 'Sending')
    expect(names(w)).toEqual(['Sepet hatırlatma', 'Hoş geldin'])
    await pick(w, 'Failed')
    expect(names(w)).toEqual(['Fiyat alarmı'])
  })

  it('keeps the filter and the search in the URL, so a reload or a shared link shows the same view', async () => {
    backend(mixed())
    const { w, router } = await open()
    await pick(w, 'Completed')
    expect(router.currentRoute.value.query).toEqual({ filter: 'completed' })
    await type(w, 'kış')
    expect(router.currentRoute.value.query).toEqual({ filter: 'completed', q: 'kış' })
    await pick(w, 'All')
    expect(router.currentRoute.value.query).toEqual({ q: 'kış' })
  })

  it('opens at a filter and a search taken from the URL', async () => {
    backend(mixed())
    const { w } = await open('/app?filter=completed&q=black')
    expect(filterButton(w, 'Completed').attributes('aria-pressed')).toBe('true')
    expect((w.get('input[type="search"]').element as HTMLInputElement).value).toBe('black')
    expect(names(w)).toEqual(['Black Friday'])
  })

  it('an unknown filter in the URL is All, not an empty page', async () => {
    backend(mixed())
    const { w } = await open('/app?filter=archived')
    expect(filterButton(w, 'All').attributes('aria-pressed')).toBe('true')
    expect(names(w)).toHaveLength(8)
  })

  it('searches names the Turkish way: "dogum" finds Doğum, "KIS" finds Kış', async () => {
    backend(mixed())
    const { w } = await open()
    await type(w, 'dogum')
    expect(names(w)).toEqual(['Doğum günü'])
    await type(w, 'KIS')
    expect(names(w)).toEqual(['Kış koleksiyonu'])
  })

  it('counts stay those of the loaded rows while a search narrows the list', async () => {
    backend(mixed())
    const { w } = await open()
    await type(w, 'dogum')
    expect(names(w)).toEqual(['Doğum günü'])
    expect(filterButton(w, 'All').get('b').text()).toBe('8')
  })

  it('says nothing matches, and "Show all" clears the filter and the search', async () => {
    backend(mixed())
    const { w, router } = await open('/app?filter=failed&q=black')
    expect(names(w)).toEqual([])
    expect(w.get('tr.pg-none').text()).toContain('No campaigns match')
    await w.get('tr.pg-none button').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query).toEqual({})
    expect(names(w)).toHaveLength(8)
  })
})

describe('the headline tiles (FE3b row 4)', () => {
  const stats = (cid: string) => `/v1/campaigns/${cid}/provider-stats`

  it('Sending now counts the campaigns in flight and names the one that is; Waiting for you counts proposals to review', async () => {
    backend([
      camp(4, { name: 'Sepet hatırlatma', status: 'sending', audience: audience(10) }),
      camp(3, { status: 'draft', audience: audience(10) }),
      camp(2, { status: 'draft', audience: audience(10), composing: true }),
      camp(1, { status: 'draft' }),
    ])
    const { w } = await open()
    expect(tile(w, 'Sending now')).toEqual({ value: '1', sub: 'Sepet hatırlatma' })
    expect(tile(w, 'Waiting for you')).toEqual({ value: '1', sub: 'proposals ready to review' })
  })

  it('Sending now says how many when more than one, and that nothing is sending when none is', async () => {
    backend([sendingRow(3, { name: 'A' }), sendingRow(2, { name: 'B' }), sendingRow(1, { name: 'C' })])
    const { w } = await open()
    expect(tile(w, 'Sending now')).toEqual({ value: '3', sub: 'A and 2 more' })
    mounted?.unmount()
    backend([camp(1, { status: 'completed', created_at: ago(30) })], { [stats(id(1))]: () => providerStats() })
    const second = await open()
    expect(tile(second.w, 'Sending now')).toEqual({ value: '0', sub: 'nothing sending' })
  })

  it('Sent, last 7 days sums what was sent over the campaigns created in the week, and says how many', async () => {
    backend([
      camp(3, { created_at: ago(1), totals: stateCounts({ delivered: 100, accepted: 20, skipped: 9 }) }),
      camp(2, { created_at: ago(6), totals: stateCounts({ delivered: 7 }) }),
      camp(1, { created_at: ago(8), totals: stateCounts({ delivered: 5000 }) }),
    ])
    const { w } = await open()
    expect(tile(w, 'Sent, last 7 days')).toEqual({ value: '127', sub: 'SMS and email · 2 campaigns' })
  })

  it('Sent, last 7 days says "of the last 200" when it stopped at 200 campaigns', async () => {
    const all = Array.from({ length: 260 }, (_, i) => camp(1000 - i, { totals: stateCounts({ delivered: 1 }) }))
    const pages: Record<string, Page> = {}
    for (let p = 0; p < 6; p++) {
      const slice = all.slice(p * 50, p * 50 + 50)
      pages[p === 0 ? '' : all[p * 50 - 1]!.id] = { campaigns: slice, next: p < 5 ? slice.at(-1)!.id : null }
    }
    const s = backend(pages)
    const { w } = await open()
    expect(s.to('/v1/campaigns')).toHaveLength(4)
    expect(tile(w, 'Sent, last 7 days')).toEqual({ value: '200', sub: 'SMS and email · of the last 200 campaigns' })
  })

  it('Duplicates comes from one provider-stats call for the most recent completed campaign, and is worded as that', async () => {
    const s = backend(
      [camp(4, { status: 'sending', audience: audience(10) }), camp(3, { name: 'Black Friday', status: 'completed' }), camp(2, { status: 'completed' })],
      { [stats(id(3))]: () => providerStats({ sms: channelStats({ duplicate_recipients: 0 }), email: channelStats({ duplicate_recipients: 0 }) }) },
    )
    const { w } = await open()
    const dup = tile(w, 'Duplicates')
    expect(dup.value).toBe('0')
    // One short line under the number: the tile is narrow, and a campaign's name can be long.
    expect(dup.sub).toBe('on the last completed campaign · measured at the provider')
    expect(w.text()).not.toMatch(/every campaign/i)
    expect(s.asked.filter((a) => a.includes('provider-stats'))).toEqual([`GET ${stats(id(3))}`])
    expect(w.find('.dp-tally__item--leaf .dp-circle').exists()).toBe(true)
  })

  it('a duplicate is shown as a number in the alarm tone, never circled as fine', async () => {
    backend([camp(3, { status: 'completed' })], { [stats(id(3))]: () => providerStats({ sms: channelStats({ duplicate_recipients: 2 }), email: channelStats() }) })
    const { w } = await open()
    expect(tile(w, 'Duplicates').value).toBe('2')
    expect(w.get('.dp-tally__item--leaf .dp-flap').classes()).toContain('dp-flap--alarm')
  })

  it('names a channel whose provider could not report', async () => {
    backend([camp(3, { status: 'completed' })], { [stats(id(3))]: () => providerStats({ sms: channelStats(), email: null }) })
    const { w } = await open()
    expect(tile(w, 'Duplicates').sub).toContain('email not reported')
  })

  it('shows no tile for a number the API did not give: no completed campaign, a failed measurement, a page it could not read', async () => {
    backend([sendingRow(2), camp(1, { status: 'draft' })])
    const { w } = await open()
    expect(Object.keys(tiles(w))).toEqual(['Sending now', 'Sent, last 7 days', 'Waiting for you'])
    mounted?.unmount()

    const old = (n: number) => camp(n, { created_at: ago(1) })
    backend(
      { '': { campaigns: [old(3), camp(2, { status: 'completed', created_at: ago(2) })], next: id(2) }, [id(2)]: problemResponse(503, { code: 'unavailable' }) },
      { [stats(id(2))]: () => problemResponse(503, { code: 'unavailable' }) },
    )
    const second = await open()
    expect(Object.keys(tiles(second.w))).toEqual(['Sending now', 'Waiting for you'])
    expect(names(second.w)).toHaveLength(2) // and the list itself is fine
  })
})

describe('the first-run empty state (FE3b row 5)', () => {
  it('invites the first campaign instead of showing an empty table', async () => {
    backend([])
    const { w } = await open()
    expect(w.find('.pg-camps').exists()).toBe(false)
    expect(w.find('.pg-filter').exists()).toBe(false)
    expect(w.get('.dp-empty .dp-empty__title').text()).toBe('No campaigns yet')
    const create = w.get('.dp-empty a.dp-btn--primary')
    expect(create.text()).toContain('New campaign')
    expect(create.attributes('href')).toBe('/app/new')
  })

  it('offers the three example briefs, each a link to /app/new?brief=<text>', async () => {
    backend([])
    const { w, router } = await open()
    expect(EXAMPLE_BRIEFS).toHaveLength(3)
    expect(EXAMPLE_BRIEFS[0]).toBe("Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder.")
    const links = w.findAll('.pg-starts a')
    expect(links.map((a) => a.text())).toEqual([...EXAMPLE_BRIEFS])
    // The router writes a space as "+", so the href is read back the way the browser reads it, not compared as text.
    const hrefs = links.map((a) => new URL(a.attributes('href')!, 'http://app.test'))
    expect(hrefs.map((u) => u.pathname)).toEqual(['/app/new', '/app/new', '/app/new'])
    expect(hrefs.map((u) => u.searchParams.get('brief'))).toEqual([...EXAMPLE_BRIEFS])
    expect(links.every((a) => a.attributes('lang') === 'tr')).toBe(true)
    await links[1]!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('new')
    expect(router.currentRoute.value.query.brief).toBe(EXAMPLE_BRIEFS[1])
  })

  it('is not shown while campaigns exist, nor when the list could not be read', async () => {
    backend([camp(1)])
    const { w } = await open()
    expect(w.find('.dp-empty').exists()).toBe(false)
    mounted?.unmount()
    backend({ '': problemResponse(503, { code: 'unavailable', detail: 'busy' }) })
    const failed = await open()
    expect(failed.w.find('.dp-empty').exists()).toBe(false)
  })
})

describe('the services strip (FE3b "Services strip")', () => {
  const pill = (w: VueWrapper, name: string) => w.findAll('.pg-services .dp-health').find((p) => p.text().startsWith(name))

  it('shows crm up, the two services in their mode, and the queue depth, with a link to Health', async () => {
    backend([camp(1)], {
      '/v1/system': () => system({ queues: [queue('send_sms', { available: 5, running: 2 }), queue('send_email', { available: 1 }), queue('default')] }),
    })
    const { w } = await open()
    expect(pill(w, 'crm')!.text()).toBe('crm up')
    expect(pill(w, 'crm')!.classes()).toContain('dp-health--up')
    expect(pill(w, 'sms-service')!.text()).toBe('sms-service mock')
    expect(pill(w, 'sms-service')!.classes()).toContain('dp-health--mock')
    expect(pill(w, 'email-service')!.text()).toBe('email-service mock')
    expect(pill(w, 'queue')!.text()).toBe('queue 8 jobs')
    expect(w.get('.pg-services a').attributes('href')).toBe('/app/system')
  })

  it('shows a service that is down as down, and a service in prod mode as prod', async () => {
    backend([camp(1)], {
      '/v1/system': () => system({ services: [service('crm', { status: 'down', mode: 'mock' }), service('sms-service', { mode: 'prod' }), service('email-service', { mode: 'mock', status: 'down' })] }),
    })
    const { w } = await open()
    expect(pill(w, 'crm')!.classes()).toContain('dp-health--down')
    expect(pill(w, 'crm')!.text()).toBe('crm down')
    expect(pill(w, 'sms-service')!.classes()).toContain('dp-health--prod')
    expect(pill(w, 'email-service')!.text()).toBe('email-service down')
  })

  it('says the queue is not reported when the API could not read it, rather than 0 jobs', async () => {
    backend([camp(1)], { '/v1/system': () => system({ queues: null }) })
    const { w } = await open()
    expect(pill(w, 'queue')!.text()).toBe('queue not reported')
  })

  it('reads again every 15 s while the page is visible, and keeps the last values with a "last checked" when a read fails', async () => {
    let calls = 0
    const s = backend([camp(1)], {
      '/v1/system': () => {
        calls++
        return calls === 1 ? system({ checked_at: '2026-11-27T12:00:00Z' }) : problemResponse(503, { code: 'unavailable' })
      },
    })
    const { w } = await open()
    expect(s.to('/v1/system')).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(14_999)
    expect(s.to('/v1/system')).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(s.to('/v1/system')).toHaveLength(2)
    expect(pill(w, 'crm')!.text()).toBe('crm up')
    expect(w.get('.pg-services').text()).toContain('last checked')
  })
})

describe('errors (FE3b row 9)', () => {
  it('shows the problem\'s own sentence with Retry, not a status line, and Retry asks again', async () => {
    let fail = true
    const s = backend({ '': new Response() }, {})
    s.mock.mockImplementation(async (input) => {
      const url = String(input)
      if (url.startsWith('/v1/system')) return jsonResponse(system())
      return fail ? problemResponse(503, { code: 'unavailable', detail: 'the campaign database is busy; try again in a moment' }) : jsonResponse({ campaigns: [camp(1, { name: 'Back' })], next: null })
    })
    const { w } = await open()
    const banner = w.get('.dp-banner--error')
    expect(banner.attributes('role')).toBe('alert')
    expect(banner.text()).toContain('We could not load your campaigns')
    expect(banner.text()).toContain('the campaign database is busy; try again in a moment')
    expect(banner.text()).not.toMatch(/503|Service Unavailable/)
    expect(w.find('.pg-camps').exists()).toBe(false)

    fail = false
    await banner.get('button').trigger('click')
    await flushPromises()
    expect(w.find('.dp-banner--error').exists()).toBe(false)
    expect(names(w)).toEqual(['Back'])
  })

  it('an answer that is not a problem document (a proxy\'s HTML 502) reads as a sentence, without "Bad Gateway"', async () => {
    const s = backend([], {})
    s.mock.mockImplementation(async (input) => {
      if (String(input).startsWith('/v1/system')) return jsonResponse(system())
      return new Response('<html>Bad Gateway</html>', { status: 502, statusText: 'Bad Gateway', headers: { 'Content-Type': 'text/html' } })
    })
    const { w } = await open()
    const text = w.get('.dp-banner--error').text()
    expect(text).not.toMatch(/Bad Gateway|502/)
    expect(text).toMatch(/could not read/i)
  })

  it('a network failure says so in the banner', async () => {
    const s = backend([], {})
    s.mock.mockImplementation(async (input) => {
      if (String(input).startsWith('/v1/system')) return jsonResponse(system())
      throw new TypeError('Failed to fetch')
    })
    const { w } = await open()
    expect(w.get('.dp-banner--error').text()).toContain('We could not reach the server')
  })
})

describe('scheduled campaigns on the list (FE9)', () => {
  const IN_2H = new Date(NOW.getTime() + 2 * 3_600_000).toISOString()
  const scheduledRow = (n: number, over: Partial<CampaignSummary> = {}) =>
    camp(n, { name: `Planlı ${n}`, status: 'scheduled', audience: audience(1148), send_at: IN_2H, ...over })
  const CANCEL = (n: number) => `POST /v1/campaigns/${id(n)}/unschedule`
  const cancelButton = (w: VueWrapper, n: number) => rowOf(w, n).find('[data-pg="cancel-schedule"]')

  /** The campaign the cancel reads for its version, then cancels. */
  const cancelBackend = (rows: CampaignSummary[], n: number, extra: Parameters<typeof serve>[0] = {}) =>
    backend(rows, {
      [`/v1/campaigns/${id(n)}`]: () => ({ id: id(n), status: 'scheduled', version: 9, send_at: IN_2H }),
      [CANCEL(n)]: () => ({ id: id(n), status: 'draft', version: 10, send_at: null, failure_reason: null, updated_at: NOW.toISOString() }),
      ...extra,
    })

  it('says when it starts in the viewer\'s clock and how far off that is, and the pill says scheduled', async () => {
    backend([scheduledRow(1)])
    const { w } = await open()
    const sub = rowOf(w, 1).get('.pg-sub').text()
    expect(sub).toMatch(/^Scheduled · \d{1,2} [A-Z][a-z]{2} \d{2}:\d{2} · in 2 h$/)
    expect(cell(w, 1, 'Status').get('.dp-status').classes()).toContain('dp-status--scheduled')
    expect(cell(w, 1, 'Progress').get('.pg-note').text()).toBe('waiting for its time')
    expect(cell(w, 1, 'Sent').text()).toBe('–')
  })

  it('has a Cancel schedule action on a scheduled row and on no other', async () => {
    backend([scheduledRow(3), camp(2, { status: 'draft', audience: audience(5) }), sendingRow(1)])
    const { w } = await open()
    expect(cancelButton(w, 3).text()).toBe('Cancel schedule')
    expect(cancelButton(w, 2).exists()).toBe(false)
    expect(cancelButton(w, 1).exists()).toBe(false)
  })

  it('cancelling asks the campaign\'s version, sends it, and the row becomes a draft that needs you, without leaving the list', async () => {
    const s = cancelBackend([scheduledRow(1)], 1)
    const { w, router } = await open()
    expect(filterButton(w, 'Scheduled').get('b').text()).toBe('1')
    await cancelButton(w, 1).trigger('click')
    await flushPromises()
    expect(JSON.parse(String(s.mock.mock.calls.find(([u, i]) => String(u).endsWith('/unschedule') && i?.method === 'POST')![1]!.body))).toEqual({ version: 9 })
    expect(cell(w, 1, 'Status').text()).toBe('draft')
    expect(cancelButton(w, 1).exists()).toBe(false)
    expect(filterButton(w, 'Scheduled').get('b').text()).toBe('0')
    expect(filterButton(w, 'Needs you').get('b').text()).toBe('1')
    // The click on the button is the button's own, not the row's: the page did not navigate away.
    expect(router.currentRoute.value.name).not.toBe('live')
  })

  it('a cancel that lost to the start says the row changed instead of claiming success', async () => {
    let listed = 0
    backend([], {
      '/v1/campaigns': () => ({ campaigns: [++listed === 1 ? scheduledRow(1) : sendingRow(1, { send_at: null })], next: null }),
      [`/v1/campaigns/${id(1)}`]: () => ({ id: id(1), status: 'scheduled', version: 9, send_at: IN_2H }),
      [CANCEL(1)]: () => problemResponse(409, { code: 'conflict' }),
    })
    const { w } = await open()
    await cancelButton(w, 1).trigger('click')
    await flushPromises()
    expect(rowOf(w, 1).get('[data-pg="note"]').text()).toBe('It changed while you were looking: the list is up to date now.')
    expect(cell(w, 1, 'Status').text()).toBe('sending')
  })

  it('a cancel that failed leaves the row scheduled and says why', async () => {
    cancelBackend([scheduledRow(1)], 1, { [CANCEL(1)]: () => problemResponse(503, { code: 'unavailable', detail: 'The database is busy.' }) })
    const { w } = await open()
    await cancelButton(w, 1).trigger('click')
    await flushPromises()
    expect(cell(w, 1, 'Status').text()).toBe('scheduled')
    expect(rowOf(w, 1).get('[data-pg="note"]').text()).toBe('The schedule was not cancelled. The database is busy.')
    expect(cancelButton(w, 1).exists()).toBe(true)
  })

  it('a draft whose schedule could not start shows the reason in the alarm tone and is under Needs you', async () => {
    backend([camp(2, { name: 'Başlamadı', status: 'draft', failure_reason: 'schedule_crm_unavailable' }), camp(1, { name: 'Taslak', status: 'draft' })])
    const { w } = await open()
    const sub = rowOf(w, 2).get('.pg-sub')
    expect(sub.text()).toContain("Didn't start: the customer database didn't answer")
    expect(sub.classes()).toContain('pg-sub--bad')
    await pick(w, 'Needs you')
    expect(names(w)).toEqual(['Başlamadı'])
  })

  it('a click on the row of a scheduled campaign goes to its page, where it waits for its time', async () => {
    backend([scheduledRow(1)])
    const { w, router } = await open()
    await rowOf(w, 1).trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('live')
  })
})

describe('the first-run line points to Health (FE9, D-026)', () => {
  it('with a service down and nothing sent, it says to check Health', async () => {
    backend([], { '/v1/system': () => system({ services: [service('crm', { status: 'down' })] }) })
    const { w } = await open()
    expect(w.get('.dp-pagehead__sub').text()).toBe('Nothing sent yet. A service is down: check Health before your first send.')
  })
})
