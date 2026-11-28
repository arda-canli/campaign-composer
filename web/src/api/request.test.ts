import { createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, ClientCode } from './problem'
import { request } from './request'
import { setUnauthorizedHandler } from './unauthorized'
import { wireUnauthorized } from '@/auth/redirect'
import { createAppRouter } from '@/router'
import { useSessionStore } from '@/stores/session'
import { callOf, jsonResponse, problemResponse, stubFetch } from '@/test/helpers'

afterEach(() => {
  setUnauthorizedHandler(null)
  vi.unstubAllGlobals()
})

describe('request (row 4)', () => {
  it('sends JSON with the same-origin cookie and returns the parsed body', async () => {
    const fetchMock = stubFetch(jsonResponse({ id: 'c1', name: 'Hello' }, 201))
    const got = await request<{ id: string; name: string }>('/v1/campaigns', { method: 'POST', body: { brief: 'hi' } })

    expect(got).toEqual({ id: 'c1', name: 'Hello' })
    const { url, init } = callOf(fetchMock)
    expect(url).toBe('/v1/campaigns')
    expect(init.method).toBe('POST')
    expect(init.credentials).toBe('same-origin')
    expect(init.body).toBe('{"brief":"hi"}')
    const headers = new Headers(init.headers)
    expect(headers.get('Content-Type')).toBe('application/json')
    expect(headers.get('Accept')).toBe('application/json')
  })

  it('sends no body and no content type on a GET, and builds the query string from defined values only', async () => {
    const fetchMock = stubFetch(jsonResponse({ campaigns: [], next: null }))
    await request('/v1/campaigns', { query: { limit: 20, before: undefined, state: 'failed' } })
    const { url, init } = callOf(fetchMock)
    expect(url).toBe('/v1/campaigns?limit=20&state=failed')
    expect(init.method ?? 'GET').toBe('GET')
    expect(init.body).toBeUndefined()
    expect(new Headers(init.headers).has('Content-Type')).toBe(false)
  })

  it('returns undefined for a 204', async () => {
    const fetchMock = stubFetch(new Response(null, { status: 204 }))
    await expect(request<void>('/v1/session', { method: 'DELETE' })).resolves.toBeUndefined()
    expect(callOf(fetchMock).init.method).toBe('DELETE')
  })

  it('parses a 422 problem with its issues, warnings and request id into an ApiError', async () => {
    const issues = [{ field: 'sms_body', code: 'too_long_worst_case', message: 'SMS is 171 characters for Gülşahnur; the limit is 160' }]
    const warnings = [{ code: 'sms_ucs2', message: 'UCS-2' }]
    stubFetch(problemResponse(422, { code: 'invalid_draft', detail: 'the draft is invalid', issues, warnings, instance: 'req-9' }))

    const error = await request('/v1/campaigns/c1', { method: 'PATCH', body: { version: 2 } }).catch((e: unknown) => e)

    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ name: 'ApiError', status: 422, code: 'invalid_draft', message: 'the draft is invalid' })
    expect((error as ApiError).problem.issues).toEqual(issues)
    expect((error as ApiError).problem.warnings).toEqual(warnings)
    expect((error as ApiError).problem.instance).toBe('req-9')
  })

  it('keeps the per-field errors of an invalid_request and the reasons of not_approvable', async () => {
    const errors = [{ field: 'brief', code: 'required', message: 'brief must not be empty' }]
    stubFetch(
      problemResponse(422, { code: 'invalid_request', errors }),
      problemResponse(422, { code: 'not_approvable', reason: 'the audience is empty', issues: [], rule_issues: [{ field: 'rule.conditions[0]', code: 'unknown_value', message: 'no such city' }] }),
    )
    const first = await request('/v1/campaigns', { method: 'POST', body: { brief: '' } }).catch((e: unknown) => e)
    expect((first as ApiError).problem.errors).toEqual(errors)
    const second = await request('/v1/campaigns/c1/approve', { method: 'POST', body: { version: 1 } }).catch((e: unknown) => e)
    expect(second).toMatchObject({ code: 'not_approvable' })
    expect((second as ApiError).problem.reason).toBe('the audience is empty')
    expect((second as ApiError).problem.rule_issues).toHaveLength(1)
  })

  it('turns a network failure into an ApiError with status 0', async () => {
    stubFetch(new TypeError('Failed to fetch'))
    const error = await request('/v1/app').catch((e: unknown) => e)
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ status: 0, code: ClientCode.Network })
  })

  it('turns a non-JSON error page (a proxy 502) into an ApiError that keeps the status', async () => {
    stubFetch(new Response('<html>Bad Gateway</html>', { status: 502, statusText: 'Bad Gateway', headers: { 'Content-Type': 'text/html' } }))
    const error = await request('/v1/app').catch((e: unknown) => e)
    expect(error).toMatchObject({ status: 502, code: ClientCode.UnexpectedResponse })
  })

  it('takes the status from the HTTP answer when the body says something else', async () => {
    stubFetch(new Response(JSON.stringify({ status: 200, code: 'conflict', detail: 'stale' }), { status: 409, headers: { 'Content-Type': 'application/problem+json' } }))
    const error = await request('/v1/campaigns/c1', { method: 'PATCH', body: { version: 1 } }).catch((e: unknown) => e)
    expect(error).toMatchObject({ status: 409, code: 'conflict' })
    expect((error as ApiError).problem.status).toBe(409)
  })

  it('reads the Retry-After of a 429 as seconds', async () => {
    stubFetch(problemResponse(429, { code: 'too_many_attempts' }, { 'Retry-After': '30' }))
    const error = await request('/v1/session', { method: 'POST', body: {}, onUnauthorized: 'ignore' }).catch((e: unknown) => e)
    expect(error).toMatchObject({ status: 429, code: 'too_many_attempts', retryAfter: 30 })
  })

  it('passes an abort through untouched so a caller can tell it from a failure', async () => {
    stubFetch(new DOMException('The operation was aborted.', 'AbortError'))
    const error = await request('/v1/app').catch((e: unknown) => e)
    expect(error).not.toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ name: 'AbortError' })
  })

  describe('401', () => {
    async function signedInApp() {
      const pinia = createPinia()
      setActivePinia(pinia)
      const session = useSessionStore(pinia)
      // A session the page believes in: the guard lets it through without asking the server.
      session.user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T00:00:00Z' }
      session.status = 'in'
      const router = createAppRouter({ history: createMemoryHistory(), pinia })
      wireUnauthorized(router, pinia)
      await router.push('/app/c/123/live')
      return { session, router }
    }

    it('clears the session and sends the visitor to /signin with the page they were on', async () => {
      const { session, router } = await signedInApp()
      expect(router.currentRoute.value.fullPath).toBe('/app/c/123/live')

      stubFetch(problemResponse(401, { code: 'unauthenticated', detail: 'sign in to continue' }))
      const error = await request('/v1/campaigns/123').catch((e: unknown) => e)
      await router.isReady()
      await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('signin'))

      expect(error).toMatchObject({ status: 401, code: 'unauthenticated' })
      expect(session.user).toBeNull()
      expect(session.status).toBe('out')
      expect(router.currentRoute.value.query.next).toBe('/app/c/123/live')
      expect(router.currentRoute.value.fullPath).toBe('/signin?next=/app/c/123/live&reason=expired')
    })

    it('does not treat a 401 as a lost session on the calls where it is an answer (onUnauthorized: ignore)', async () => {
      const { session, router } = await signedInApp()
      stubFetch(problemResponse(401, { code: 'invalid_credentials', detail: 'the username or password is incorrect' }))
      const error = await request('/v1/session', { method: 'POST', body: {}, onUnauthorized: 'ignore' }).catch((e: unknown) => e)

      expect(error).toMatchObject({ status: 401, code: 'invalid_credentials' })
      expect(session.user).not.toBeNull()
      expect(router.currentRoute.value.fullPath).toBe('/app/c/123/live')
    })

    it('clears the session but stays put when the visitor is already on /signin', async () => {
      // Redirecting from /signin to /signin?next=/signin would loop the sign-in page.
      const { session, router } = await signedInApp()
      await router.push('/signin')
      stubFetch(problemResponse(401, { code: 'unauthenticated' }))
      await request('/v1/app').catch(() => undefined)
      expect(session.user).toBeNull()
      expect(router.currentRoute.value.fullPath).toBe('/signin')
    })
  })
})
