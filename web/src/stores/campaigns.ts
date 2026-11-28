import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, liveStream, type CampaignList, type CampaignSummary, type Channel, type LiveHandle, type LiveState, type Snapshot } from '@/api'
import { problemText } from '@/utils/errors'
import { m } from '@/views/campaigns/messages'
import { isInFlight, type Row } from '@/views/campaigns/rows'
import { sentOf } from '@/views/shared/counts'
import { cancelSchedule as cancelScheduleOf } from './unschedule'

/** The most streams the list holds open: more would be a connection per row of a long list. */
export const MAX_LIVE = 3

// The backend's page ceiling. One size for the list and for the headline, so the first page is
// both's first page and "Show more" finds the headline's later pages already fetched.
const PAGE = 50
const WEEK_MS = 7 * 24 * 60 * 60 * 1000
/** Past this many campaigns the headline says "of the last 200" instead of paging on. */
const WEEK_CAP = 200

const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))

/**
 * The Campaigns screen's data: the list and its paging, the live overlay on the rows in flight,
 * and the two headline numbers that need more than the list (sent in the last week, duplicates
 * on the last completed campaign). Every number comes from the API; a number the API could not
 * give is null and its tile is left out.
 */
export const useCampaignsStore = defineStore('campaigns', () => {
  const list = ref<CampaignSummary[]>([])
  const next = ref<string | null>(null)
  const status = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const error = ref<ApiError | null>(null)
  const loadingMore = ref(false)
  const moreError = ref<ApiError | null>(null)
  /** The last silent refresh failed: what is on screen is the last list we could read. */
  const refreshFailed = ref(false)

  /** The campaigns created in the last 7 days, as far as the walk could read them; null when it could not read them all. */
  const weekRows = ref<CampaignSummary[] | null>(null)
  const weekCapped = ref(false)
  const duplicates = ref<{ value: number; missing: Channel[] } | null>(null)

  /** What each streamed campaign last said, laid over its list row. */
  const live = ref<Record<string, Snapshot>>({})
  const liveState = ref<Record<string, LiveState>>({})
  const handles = new Map<string, LiveHandle>()
  /** Rows whose schedule is being cancelled right now, and what a cancel that did not go through has to say. */
  const cancelling = ref<Record<string, true>>({})
  // What a cancel that did not go through has to say is kept as its cause and worded when read, so it follows a language switch.
  const causes = ref<Record<string, 'changed' | ApiError>>({})
  const notes = computed(() =>
    Object.fromEntries(
      Object.entries(causes.value).map(([id, cause]) => [id, cause === 'changed' ? m().notes.changed : m().notes.notCancelled(problemText(cause))]),
    ),
  )

  // Pages fetched since the last load, by cursor. A page is fetched once however many readers want it.
  const pages = new Map<string, Promise<CampaignList>>()
  let duplicatesFor: string | null = null
  // A load that starts while another is running must win, so a late answer of the old one is dropped.
  let generation = 0

  function fetchPage(before?: string): Promise<CampaignList> {
    const key = before ?? ''
    let page = pages.get(key)
    if (!page) {
      page = api.listCampaigns({ limit: PAGE, before }).then((got) => {
        // A 2xx that is not a list (a proxy's empty answer) is a failure to read, not a list of nothing.
        if (!got || !Array.isArray(got.campaigns)) {
          throw new ApiError({ status: 200, code: ClientCode.UnexpectedResponse, detail: 'The server sent an answer we could not read.' })
        }
        return got
      })
      pages.set(key, page)
      // A failure is not cached: asking again must ask the server again.
      page.catch(() => pages.delete(key))
    }
    return page
  }

  function rowOf(s: CampaignSummary): Row {
    const snap = live.value[s.id]
    if (!snap) return { ...s, counts: null, live_at: null }
    return { ...s, status: snap.status, totals: snap.totals, counts: snap.counts, failure_reason: snap.failure_reason ?? s.failure_reason, live_at: snap.at }
  }
  const rows = computed<Row[]>(() => list.value.map(rowOf))

  /** Sent over the campaigns created in the last 7 days, with the live numbers laid over; null when unknown. */
  const week = computed(() => {
    if (!weekRows.value) return null
    const cutoff = Date.now() - WEEK_MS
    const inWindow = weekRows.value.filter((r) => Date.parse(r.created_at) >= cutoff)
    const sent = inWindow.reduce((sum, r) => sum + sentOf(live.value[r.id]?.totals ?? r.totals), 0)
    return { sent, campaigns: inWindow.length, capped: weekCapped.value }
  })

  /** Pages from the newest campaign until one is older than 7 days or 200 have been counted. Throws if a page cannot be read. */
  async function walkWeek(first: CampaignList): Promise<void> {
    const cutoff = Date.now() - WEEK_MS
    const found: CampaignSummary[] = []
    let page = first
    for (;;) {
      for (const [i, row] of page.campaigns.entries()) {
        if (Date.parse(row.created_at) < cutoff) return settleWeek(found, false)
        found.push(row)
        if (found.length >= WEEK_CAP) return settleWeek(found, page.next !== null || i < page.campaigns.length - 1)
      }
      if (page.next === null) return settleWeek(found, false)
      page = await fetchPage(page.next)
    }
  }
  function settleWeek(found: CampaignSummary[], capped: boolean) {
    weekRows.value = found
    weekCapped.value = capped
  }

  async function loadDuplicates(): Promise<void> {
    const latest = rows.value.find((r) => r.status === 'completed')
    if (!latest) {
      duplicates.value = null
      duplicatesFor = null
      return
    }
    if (latest.id === duplicatesFor) return
    duplicatesFor = latest.id
    try {
      const stats = await api.getProviderStats(latest.id)
      const known = [stats.sms, stats.email]
      if (known.every((s) => s === null)) {
        duplicates.value = null
        return
      }
      const missing: Channel[] = []
      if (!stats.sms) missing.push('sms')
      if (!stats.email) missing.push('email')
      duplicates.value = { value: known.reduce((sum, s) => sum + (s?.duplicate_recipients ?? 0), 0), missing }
    } catch {
      // A measurement that failed is no measurement: the tile is left out, and the next refresh asks again.
      duplicates.value = null
      duplicatesFor = null
    }
  }

  async function load(): Promise<void> {
    const mine = ++generation
    pages.clear()
    status.value = 'loading'
    error.value = null
    moreError.value = null
    refreshFailed.value = false
    live.value = {}
    weekRows.value = null
    duplicates.value = null
    duplicatesFor = null
    let first: CampaignList
    try {
      first = await fetchPage()
    } catch (e) {
      if (mine !== generation) return
      error.value = asApiError(e)
      status.value = 'error'
      list.value = []
      next.value = null
      return
    }
    if (mine !== generation) return
    list.value = first.campaigns
    next.value = first.next
    status.value = 'ready'

    // The list is already on screen: the headline numbers follow, each on its own.
    await Promise.all([
      walkWeek(first).catch(() => undefined),
      loadDuplicates(),
    ])
  }

  async function loadMore(): Promise<void> {
    const cursor = next.value
    if (cursor === null || loadingMore.value) return
    loadingMore.value = true
    moreError.value = null
    try {
      const page = await fetchPage(cursor)
      const have = new Set(list.value.map((r) => r.id))
      list.value = [...list.value, ...page.campaigns.filter((r) => !have.has(r.id))]
      next.value = page.next
    } catch (e) {
      moreError.value = asApiError(e)
    } finally {
      loadingMore.value = false
    }
  }

  /**
   * Reads the first page again and folds it into what is shown: the rows it carries are replaced,
   * new campaigns land on top, rows loaded further down stay. Older pages are not read again.
   */
  async function refresh(): Promise<void> {
    // Before the first load has answered there is nothing to fold into, and a second reader would race it.
    if (status.value !== 'ready') return
    const mine = generation
    pages.delete('')
    let fresh: CampaignList
    try {
      fresh = await fetchPage()
    } catch {
      if (mine === generation) refreshFailed.value = true
      return
    }
    if (mine !== generation) return
    refreshFailed.value = false

    const freshIds = new Set(fresh.campaigns.map((r) => r.id))
    const overlaps = list.value.some((r) => freshIds.has(r.id))
    if (overlaps && fresh.campaigns.length > 0) {
      const oldest = fresh.campaigns[fresh.campaigns.length - 1]!.id
      // Ids are time-ordered, so what is older than the page's last row is what lies beyond it.
      const beyond = list.value.filter((r) => !freshIds.has(r.id) && r.id < oldest)
      list.value = [...fresh.campaigns, ...beyond]
      if (beyond.length === 0) next.value = fresh.next
      if (weekRows.value) {
        const known = new Set(weekRows.value.map((r) => r.id))
        const cutoff = Date.now() - WEEK_MS
        const kept = weekRows.value.map((r) => fresh.campaigns.find((f) => f.id === r.id) ?? r)
        const added = fresh.campaigns.filter((r) => !known.has(r.id) && Date.parse(r.created_at) >= cutoff)
        weekRows.value = [...added, ...kept]
      }
    } else {
      // Nothing in common: more than a page of campaigns appeared. Start over rather than show a list with a hole.
      pages.clear()
      pages.set('', Promise.resolve(fresh))
      list.value = fresh.campaigns
      next.value = fresh.next
      weekRows.value = null
      await walkWeek(fresh).catch(() => undefined)
    }
    // The list is the authority on a campaign that is no longer moving.
    const settled = Object.keys(live.value).filter((id) => {
      const row = list.value.find((r) => r.id === id)
      return row !== undefined && !isInFlight(row.status)
    })
    if (settled.length > 0) {
      const rest = { ...live.value }
      for (const id of settled) delete rest[id]
      live.value = rest
    }
    await loadDuplicates()
  }

  function applySnapshot(snapshot: Snapshot): void {
    const was = live.value[snapshot.campaign_id]?.status
    live.value = { ...live.value, [snapshot.campaign_id]: snapshot }
    // A campaign that just completed is the new "last completed": measure it.
    if (snapshot.status === 'completed' && was !== 'completed') void loadDuplicates()
  }

  /** Streams exactly these campaigns (at most MAX_LIVE): opens the new ones, closes the rest, keeps the open ones open. */
  function syncLive(ids: readonly string[]): void {
    const want = new Set(ids.slice(0, MAX_LIVE))
    for (const [id, handle] of handles) {
      if (want.has(id)) continue
      handle.close()
      handles.delete(id)
      const { [id]: _gone, ...rest } = liveState.value
      liveState.value = rest
    }
    for (const id of want) {
      if (handles.has(id)) continue
      handles.set(
        id,
        liveStream(
          id,
          (snapshot) => applySnapshot(snapshot),
          (state) => (liveState.value = { ...liveState.value, [id]: state }),
        ),
      )
    }
  }

  function stopLive(): void {
    syncLive([])
  }

  const setNote = (id: string, cause: 'changed' | ApiError | null) => {
    const { [id]: _old, ...rest } = causes.value
    causes.value = cause === null ? rest : { ...rest, [id]: cause }
  }

  /**
   * Cancels a scheduled row's schedule. The list carries no version, so the campaign is read for it
   * (stores/unschedule.ts). A cancel that lost to the clock or to another tab is not an error: the list
   * is read again and the row says it changed.
   */
  async function cancelSchedule(id: string): Promise<void> {
    if (cancelling.value[id]) return
    cancelling.value = { ...cancelling.value, [id]: true }
    setNote(id, null)
    try {
      const result = await cancelScheduleOf(id)
      if (result.kind === 'draft') {
        const back = result.campaign
        list.value = list.value.map((r) =>
          r.id === id ? { ...r, status: back.status, send_at: back.send_at, failure_reason: back.failure_reason, updated_at: back.updated_at } : r,
        )
      } else if (result.kind === 'changed') {
        setNote(id, 'changed')
        await refresh()
      } else {
        setNote(id, result.error)
      }
    } finally {
      const { [id]: _done, ...rest } = cancelling.value
      cancelling.value = rest
    }
  }

  return { rows, next, status, error, loadingMore, moreError, refreshFailed, week, duplicates, liveState, cancelling, notes, load, loadMore, refresh, applySnapshot, syncLive, stopLive, cancelSchedule }
})
