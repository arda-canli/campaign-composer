import { defineStore } from 'pinia'
import { ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type Session } from '@/api'

/**
 * What the page knows about the session.
 * - unknown: never asked, or the last ask could not be answered (offline).
 * - checking: the who-am-I probe is in flight.
 * - in / out: the server's answer. Only `unknown` is ever probed again, so a
 *   known "out" costs no request.
 */
export type SessionStatus = 'unknown' | 'checking' | 'in' | 'out'

export const useSessionStore = defineStore('session', () => {
  const user = ref<Session | null>(null)
  const status = ref<SessionStatus>('unknown')
  /** Why the last probe could not be answered, if it could not. */
  const error = ref<ApiError | null>(null)

  // Not state: only here so concurrent callers (a guard and a component) share one request.
  let probe: Promise<Session | null> | null = null

  async function ask(): Promise<Session | null> {
    status.value = 'checking'
    try {
      const session = await api.whoami()
      user.value = session
      status.value = 'in'
      error.value = null
      return session
    } catch (e) {
      user.value = null
      if (e instanceof ApiError && e.status === 401) {
        // The ordinary answer for a visitor.
        status.value = 'out'
        error.value = null
      } else {
        // An unreachable or failing server says nothing about the session: stay
        // unknown so the next navigation asks again instead of locking the user out.
        status.value = 'unknown'
        error.value = e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network })
      }
      return null
    } finally {
      probe = null
    }
  }

  /** Asks the server who is signed in (GET /v1/session). Never throws. */
  function whoami(): Promise<Session | null> {
    probe ??= ask()
    return probe
  }

  /** Throws the ApiError (`invalid_credentials`, `too_many_attempts`, ...) so the form can show it. */
  async function signIn(username: string, password: string): Promise<void> {
    user.value = await api.signIn(username, password)
    status.value = 'in'
    error.value = null
  }

  /**
   * Ends the session. The page forgets the user even if the server cannot be
   * reached, and then rethrows, so a screen can warn that the cookie may live on.
   */
  async function signOut(): Promise<void> {
    try {
      await api.signOut()
    } finally {
      clear()
    }
  }

  /** Forgets the user without a request: the server already said the session is gone. */
  function clear(): void {
    user.value = null
    status.value = 'out'
    error.value = null
  }

  return { user, status, error, whoami, signIn, signOut, clear }
})
