import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type AppInfo } from '@/api'

/** What the server says about itself (GET /v1/app): the environment badge, the LLM badge and its banner. */
export const useAppStore = defineStore('app', () => {
  const info = ref<AppInfo | null>(null)
  const error = ref<ApiError | null>(null)

  let inflight: Promise<void> | null = null

  const environment = computed(() => info.value?.environment ?? null)
  const llm = computed(() => info.value?.llm ?? null)

  /** Loads once: a loaded store never asks again, a failed one asks again on the next call. */
  function load(): Promise<void> {
    if (info.value) return Promise.resolve()
    inflight ??= api
      .getApp()
      .then((got) => {
        info.value = got
        error.value = null
      })
      .catch((e: unknown) => {
        error.value = e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network })
      })
      .finally(() => {
        inflight = null
      })
    return inflight
  }

  /** Forgets everything, for sign-out: the next user may be in a different environment. */
  function reset(): void {
    info.value = null
    error.value = null
  }

  return { info, error, environment, llm, load, reset }
})
