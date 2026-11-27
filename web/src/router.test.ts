import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory } from 'vue-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createAppRouter } from './router'
import { useSessionStore } from '@/stores/session'
import { callsTo, jsonResponse, problemResponse, stubFetch } from '@/test/helpers'

const ELIF = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }

function setup() {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = createAppRouter({ history: createMemoryHistory(), pinia })
  return { router, session: useSessionStore(pinia) }
}

afterEach(() => vi.unstubAllGlobals())

describe('router and auth guard (row 5)', () => {
  it('sends a signed-out visitor to /signin?next=<the page they asked for>', async () => {
    stubFetch(problemResponse(401, { code: 'unauthenticated' }))
    const { router } = setup()
    await router.push('/app/c/123/live')
    expect(router.currentRoute.value.name).toBe('signin')
    expect(router.currentRoute.value.query.next).toBe('/app/c/123/live')
    expect(router.currentRoute.value.fullPath).toBe('/signin?next=/app/c/123/live')
  })

  it('keeps the query string of the page they asked for in next', async () => {
    stubFetch(problemResponse(401, { code: 'unauthenticated' }))
    const { router } = setup()
    await router.push('/app/c/123/live?state=failed')
    expect(router.currentRoute.value.query.next).toBe('/app/c/123/live?state=failed')
  })

  it('asks who is signed in once, however many /app pages are visited', async () => {
    const fetchMock = stubFetch(jsonResponse(ELIF))
    const { router, session } = setup()
    await router.push('/app')
    await router.push('/app/new')
    await router.push('/app/system')
    await router.push('/app/c/123/live')
    expect(router.currentRoute.value.fullPath).toBe('/app/c/123/live')
    expect(callsTo(fetchMock, 'GET', '/v1/session')).toBe(1)
    expect(session.user).toEqual(ELIF)
  })

  it('does not ask at all for the public pages', async () => {
    const fetchMock = stubFetch(jsonResponse(ELIF))
    const { router } = setup()
    await router.push('/')
    await router.push('/signin')
    expect(router.currentRoute.value.name).toBe('signin')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('after sign-out the next /app visit goes to /signin without asking the server again', async () => {
    const fetchMock = stubFetch(jsonResponse(ELIF), new Response(null, { status: 204 }))
    const { router, session } = setup()
    await router.push('/app')
    expect(router.currentRoute.value.fullPath).toBe('/app')

    await session.signOut()
    expect(session.user).toBeNull()
    await router.push('/app/system')
    expect(router.currentRoute.value.fullPath).toBe('/signin?next=/app/system')
    expect(callsTo(fetchMock, 'GET', '/v1/session')).toBe(1)
  })

  it('signing in again opens the app without another probe', async () => {
    const fetchMock = stubFetch(problemResponse(401, { code: 'unauthenticated' }), jsonResponse(ELIF))
    const { router, session } = setup()
    await router.push('/app')
    expect(router.currentRoute.value.name).toBe('signin')
    await session.signIn('elif', 'pw')
    await router.push('/app')
    expect(router.currentRoute.value.fullPath).toBe('/app')
    expect(callsTo(fetchMock, 'GET', '/v1/session')).toBe(1)
  })

  it('treats an unreachable server as signed out, and asks again on the next visit', async () => {
    const fetchMock = stubFetch(new TypeError('Failed to fetch'), jsonResponse(ELIF))
    const { router } = setup()
    await router.push('/app')
    expect(router.currentRoute.value.name).toBe('signin')

    await router.push('/app')
    expect(router.currentRoute.value.fullPath).toBe('/app')
    expect(callsTo(fetchMock, 'GET', '/v1/session')).toBe(2)
  })

  it('answers unknown paths with the not-found page, inside or outside /app', async () => {
    stubFetch(jsonResponse(ELIF))
    const { router } = setup()
    await router.push('/nowhere/at/all')
    expect(router.currentRoute.value.name).toBe('notfound')
    await router.push('/app/nowhere')
    expect(router.currentRoute.value.name).toBe('notfound')
  })

  it('puts every route except /, /signin and the 404 under /app', () => {
    const { router } = setup()
    const outside = router
      .getRoutes()
      .filter((r) => r.name !== undefined && !r.path.startsWith('/app'))
      .map((r) => String(r.name))
      .sort()
    expect(outside).toEqual(['landing', 'notfound', 'signin'])
    const inside = router
      .getRoutes()
      .filter((r) => r.path.startsWith('/app') && r.name !== undefined)
      .map((r) => String(r.name))
      .sort()
    expect(inside).toEqual(['approve', 'campaigns', 'compose', 'live', 'message', 'new', 'report', 'review', 'system'])
  })

  it('titles the page after the screen', async () => {
    stubFetch(jsonResponse(ELIF))
    const { router } = setup()
    await router.push('/app/system')
    expect(document.title).toBe('System · Composer')
  })
})
