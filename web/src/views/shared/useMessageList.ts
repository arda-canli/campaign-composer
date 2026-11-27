import { ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type Channel, type MessageRow, type MessageState } from '@/api'
import { isAbort } from '@/api/problem'

/**
 * What the list shows: one channel's messages in one state. With a `code` only the messages that ended with it: the
 * API filters by channel and state, so the rest are dropped here. `count` is how many such messages the statistics
 * counted, which is how the list knows it has found them all.
 */
export interface ListTarget {
  channel: Channel
  state: MessageState
  code?: string
  count?: number
}

/** The page size the screen asks for: a drawer is not a table to scroll for a thousand rows. */
export const PAGE = 20
/** A list for one code reads the biggest page the API gives (most of a page is thrown away), and looks at no more than this many pages a time. */
const CODE_PAGE = 200
const MAX_LOOK = 10

const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))

/**
 * One channel's messages in one state, a page at a time (GET .../messages). Showing another target,
 * or none, drops what was asked before: an answer that comes late is ignored, never shown.
 */
export function useMessageList(campaignId: () => string) {
  const rows = ref<MessageRow[]>([])
  const next = ref<string | null>(null)
  const status = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const error = ref<ApiError | null>(null)
  const loadingMore = ref(false)
  const moreError = ref<ApiError | null>(null)

  let current: ListTarget | null = null
  let generation = 0
  let controller: AbortController | null = null

  function reset(): void {
    generation++
    controller?.abort()
    controller = null
    rows.value = []
    next.value = null
    error.value = null
    moreError.value = null
    loadingMore.value = false
  }

  /**
   * The next messages of the target from the cursor. Without a code that is one page; with one it is as many pages as
   * it takes to find the rest of the messages the statistics counted, up to MAX_LOOK, and `next` is where to go on from
   * (null when everything there is has been found or looked at).
   */
  async function fetchFrom(target: ListTarget, before: string | null, already: number, signal: AbortSignal): Promise<{ rows: MessageRow[]; next: string | null }> {
    const ask = (cursor: string | null) =>
      api.listMessages(campaignId(), { channel: target.channel, state: target.state, limit: target.code === undefined ? PAGE : CODE_PAGE, ...(cursor !== null && { before: cursor }) }, signal)
    if (target.code === undefined) {
      const got = await ask(before)
      return { rows: got.messages, next: got.next }
    }
    const rows: MessageRow[] = []
    let cursor = before
    for (let looked = 0; looked < MAX_LOOK; looked++) {
      const got = await ask(cursor)
      rows.push(...got.messages.filter((m) => m.error_code === target.code))
      cursor = got.next
      if (target.count !== undefined && already + rows.length >= target.count) return { rows, next: null }
      if (cursor === null) break
    }
    return { rows, next: cursor }
  }

  async function show(target: ListTarget | null): Promise<void> {
    reset()
    current = target
    if (!target) {
      status.value = 'idle'
      return
    }
    status.value = 'loading'
    const mine = generation
    const own = new AbortController()
    controller = own
    try {
      const got = await fetchFrom(target, null, 0, own.signal)
      if (mine !== generation) return
      rows.value = got.rows
      next.value = got.next
      status.value = 'ready'
    } catch (e) {
      if (isAbort(e) || mine !== generation) return
      error.value = asApiError(e)
      status.value = 'error'
    }
  }

  async function more(): Promise<void> {
    const target = current
    if (!target || next.value === null || loadingMore.value) return
    const mine = generation
    const own = new AbortController()
    controller = own
    loadingMore.value = true
    moreError.value = null
    try {
      const got = await fetchFrom(target, next.value, rows.value.length, own.signal)
      if (mine !== generation) return
      rows.value = [...rows.value, ...got.rows]
      next.value = got.next
    } catch (e) {
      if (isAbort(e) || mine !== generation) return
      moreError.value = asApiError(e)
    } finally {
      if (mine === generation) loadingMore.value = false
    }
  }

  return { rows, next, status, error, loadingMore, moreError, show, more }
}
