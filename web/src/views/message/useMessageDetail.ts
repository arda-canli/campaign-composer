import { ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type MessageDetail } from '@/api'
import { isAbort } from '@/api/problem'

const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))

/**
 * One message with its whole receipt (GET .../messages/{mid}). Loading another, or clearing, drops
 * the request before it: an answer that comes late is ignored, never shown.
 */
export function useMessageDetail() {
  const detail = ref<MessageDetail | null>(null)
  const status = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const error = ref<ApiError | null>(null)

  let generation = 0
  let controller: AbortController | null = null

  function clear(): void {
    generation++
    controller?.abort()
    controller = null
    detail.value = null
    error.value = null
    status.value = 'idle'
  }

  async function load(campaignId: string, messageId: string): Promise<void> {
    clear()
    status.value = 'loading'
    const mine = generation
    const own = new AbortController()
    controller = own
    try {
      const got = await api.getMessage(campaignId, messageId, own.signal)
      if (mine !== generation) return
      detail.value = got
      status.value = 'ready'
    } catch (e) {
      if (isAbort(e) || mine !== generation) return
      error.value = asApiError(e)
      status.value = 'error'
    }
  }

  return { detail, status, error, load, clear }
}
