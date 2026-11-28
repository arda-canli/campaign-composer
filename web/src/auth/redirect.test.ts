import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory } from 'vue-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { getApp, setUnauthorizedHandler } from '@/api'
import { createAppRouter } from '@/router'
import { useSessionStore } from '@/stores/session'
import { jsonResponse, problemResponse, stubFetch } from '@/test/helpers'
import { wireUnauthorized } from './redirect'

const ELIF = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }

afterEach(() => {
  setUnauthorizedHandler(null)
  vi.unstubAllGlobals()
})

async function signedInAt(path: string) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = createAppRouter({ history: createMemoryHistory(), pinia })
  wireUnauthorized(router, pinia)
  const fetchMock = stubFetch(jsonResponse(ELIF), problemResponse(401, { code: 'unauthenticated' }))
  await router.push(path)
  return { router, session: useSessionStore(pinia), fetchMock }
}

// FE3a row 6: only a session lost in the middle of use says "Your session ended". A first visit that
// the guard sends to /signin has no such history, so it carries no reason.
describe('a 401 in the middle of a session', () => {
  it('sends the visitor to /signin with the page they were on and reason=expired', async () => {
    const { router, session } = await signedInAt('/app/c/123/live?state=failed')
    expect(router.currentRoute.value.name).toBe('live')

    await expect(getApp()).rejects.toMatchObject({ status: 401 })
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('signin'))

    expect(router.currentRoute.value.query).toEqual({ next: '/app/c/123/live?state=failed', reason: 'expired' })
    expect(session.status).toBe('out')
  })

  it('leaves the guard\'s own redirect without a reason', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const router = createAppRouter({ history: createMemoryHistory(), pinia })
    wireUnauthorized(router, pinia)
    stubFetch(problemResponse(401, { code: 'unauthenticated' }))
    await router.push('/app/system')
    expect(router.currentRoute.value.query).toEqual({ next: '/app/system' })
  })
})
