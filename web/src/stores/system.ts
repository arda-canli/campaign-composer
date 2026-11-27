import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type ServiceStatus, type SystemStatus } from '@/api'
import { isAbort } from '@/api/problem'

// River's send queues (internal/campaign/queue/args.go). `default` has no send worker, so a job
// running there is not a send.
const SEND_QUEUES = new Set(['send_sms', 'send_email'])

/**
 * What GET /v1/system last said. Two screens read it (the services strip of Campaigns and the
 * System screen) and each polls at its own pace; the store only remembers the answer.
 */
export const useSystemStore = defineStore('system', () => {
  const status = ref<SystemStatus | null>(null)
  /** Why the last poll failed; null after a good one. */
  const error = ref<ApiError | null>(null)

  /** A failed poll after a good one: the values on screen are the last good ones, no longer current. */
  const stale = computed(() => error.value !== null && status.value !== null)

  /** Jobs waiting or running over all queues; null when the API could not read the queues. */
  const queueDepth = computed(() => {
    const queues = status.value?.queues
    return queues ? queues.reduce((sum, q) => sum + q.available + q.running, 0) : null
  })

  /** Whether any send queue has a job running right now: the stack is moving messages. */
  const sending = computed(() => !!status.value?.queues?.some((q) => SEND_QUEUES.has(q.name) && q.running > 0))

  const service = (name: string): ServiceStatus | undefined => status.value?.services.find((s) => s.name === name)

  let inflight: Promise<void> | null = null

  /** Asks again. Never throws: a failure is recorded in `error`, and an abort (the page was hidden) is not a failure. */
  function refresh(signal?: AbortSignal): Promise<void> {
    inflight ??= api
      .getSystem(signal)
      .then((got) => {
        status.value = got
        error.value = null
      })
      .catch((e: unknown) => {
        if (isAbort(e)) return
        error.value = e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network })
      })
      .finally(() => {
        inflight = null
      })
    return inflight
  }

  return { status, error, stale, queueDepth, sending, service, refresh }
})
