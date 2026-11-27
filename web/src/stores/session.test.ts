import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setUnauthorizedHandler } from '@/api'
import { useSessionStore } from './session'
import { callOf, callsTo, jsonResponse, problemResponse, stubFetch } from '@/test/helpers'

const ELIF = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => {
  setUnauthorizedHandler(null)
  vi.unstubAllGlobals()
})

describe('session store (row 5)', () => {
  it('starts unknown and signed out of nothing', () => {
    const session = useSessionStore()
    expect(session.status).toBe('unknown')
    expect(session.user).toBeNull()
  })

  it('whoami asks GET /v1/session and keeps the user', async () => {
    const fetchMock = stubFetch(jsonResponse(ELIF))
    const session = useSessionStore()
    await expect(session.whoami()).resolves.toEqual(ELIF)
    expect(session.user).toEqual(ELIF)
    expect(session.status).toBe('in')
    expect(callOf(fetchMock).url).toBe('/v1/session')
  })

  it('whoami treats a 401 as "nobody is signed in": no redirect, no error', async () => {
    const lost = vi.fn()
    setUnauthorizedHandler(lost) // a 401 here must not look like a lost session
    stubFetch(problemResponse(401, { code: 'unauthenticated' }))
    const session = useSessionStore()
    await expect(session.whoami()).resolves.toBeNull()
    expect(session.status).toBe('out')
    expect(session.user).toBeNull()
    expect(lost).not.toHaveBeenCalled()
  })

  it('whoami shares one request between concurrent callers', async () => {
    const fetchMock = stubFetch(jsonResponse(ELIF))
    const session = useSessionStore()
    await Promise.all([session.whoami(), session.whoami(), session.whoami()])
    expect(callsTo(fetchMock, 'GET', '/v1/session')).toBe(1)
  })

  it('whoami keeps the status unknown after a network failure, so the next try asks again', async () => {
    const fetchMock = stubFetch(new TypeError('Failed to fetch'), jsonResponse(ELIF))
    const session = useSessionStore()
    await expect(session.whoami()).resolves.toBeNull()
    expect(session.status).toBe('unknown')
    expect(session.error).toMatchObject({ status: 0, code: 'network' })

    await expect(session.whoami()).resolves.toEqual(ELIF)
    expect(session.status).toBe('in')
    expect(session.error).toBeNull()
    expect(callsTo(fetchMock, 'GET', '/v1/session')).toBe(2)
  })

  it('signIn posts the credentials and keeps the user', async () => {
    const fetchMock = stubFetch(jsonResponse(ELIF))
    const session = useSessionStore()
    await session.signIn('elif', 'demo-password')
    const { url, init } = callOf(fetchMock)
    expect(url).toBe('/v1/session')
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toEqual({ username: 'elif', password: 'demo-password' })
    expect(session.user).toEqual(ELIF)
    expect(session.status).toBe('in')
  })

  it('a failed signIn throws the problem and leaves the session alone, without a redirect', async () => {
    const lost = vi.fn()
    setUnauthorizedHandler(lost)
    stubFetch(problemResponse(401, { code: 'invalid_credentials', detail: 'the username or password is incorrect' }))
    const session = useSessionStore()
    await expect(session.signIn('elif', 'wrong')).rejects.toMatchObject({ status: 401, code: 'invalid_credentials' })
    expect(session.user).toBeNull()
    expect(lost).not.toHaveBeenCalled()
  })

  it('signOut calls DELETE /v1/session and forgets the user', async () => {
    const fetchMock = stubFetch(jsonResponse(ELIF), new Response(null, { status: 204 }))
    const session = useSessionStore()
    await session.signIn('elif', 'pw')
    await session.signOut()
    expect(callOf(fetchMock, 1).url).toBe('/v1/session')
    expect(callOf(fetchMock, 1).init.method).toBe('DELETE')
    expect(session.user).toBeNull()
    expect(session.status).toBe('out')
  })

  it('signOut forgets the user even when the server cannot be reached, and says so', async () => {
    stubFetch(jsonResponse(ELIF), new TypeError('Failed to fetch'))
    const session = useSessionStore()
    await session.signIn('elif', 'pw')
    await expect(session.signOut()).rejects.toMatchObject({ status: 0 })
    expect(session.user).toBeNull()
    expect(session.status).toBe('out')
  })

  it('clear() forgets the user without a request', () => {
    const fetchMock = stubFetch(jsonResponse(ELIF))
    const session = useSessionStore()
    session.user = ELIF
    session.status = 'in'
    session.clear()
    expect(session.user).toBeNull()
    expect(session.status).toBe('out')
    expect(fetchMock).not.toHaveBeenCalled()
  })
})
