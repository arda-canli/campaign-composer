import type { Pinia } from 'pinia'
import type { Router } from 'vue-router'
import { setUnauthorizedHandler } from '@/api'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'

/**
 * What a 401 on any ordinary call means: the session is gone (expired, or
 * signed out in another tab). Forget it, and send the visitor to /signin with
 * the page they were on, so signing in brings them back. This is wired here and
 * not inside the API client because the client must not know about the router
 * and the stores (they import the client).
 */
export function wireUnauthorized(router: Router, pinia?: Pinia): void {
  setUnauthorizedHandler(() => {
    useSessionStore(pinia).clear()
    useAppStore(pinia).reset()

    const current = router.currentRoute.value
    // On a public page (or on /signin itself) there is nowhere better to go, and
    // redirecting /signin to /signin?next=/signin would loop.
    if (!current.matched.some((r) => r.meta.requiresAuth)) return
    void router.replace({ name: 'signin', query: { next: current.fullPath } })
  })
}
