import { ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type Channel, type MessageRow, type MessageState } from '@/api'
import { isAbort } from '@/api/problem'

/** What the list shows: one channel's messages in one state. */
export interface ListTarget {
  channel: Channel
  state: MessageState
}

/** The page size the screen asks for: a drawer is not a table to scroll for a thousand rows. */
export const PAGE = 20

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
      const got = await api.listMessages(campaignId(), { channel: target.channel, state: target.state, limit: PAGE }, own.signal)
      if (mine !== generation) return
      rows.value = got.messages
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
      const got = await api.listMessages(campaignId(), { channel: target.channel, state: target.state, limit: PAGE, before: next.value }, own.signal)
      if (mine !== generation) return
      rows.value = [...rows.value, ...got.messages]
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
