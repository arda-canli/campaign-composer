import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { callsTo, jsonResponse, problemResponse, stubFetch } from '@/test/helpers'
import { queue, service, system } from '@/test/fixtures'
import { useSystemStore } from './system'

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => vi.unstubAllGlobals())

describe('system store (FE3b rows 6 and 7)', () => {
  it('loads /v1/system and exposes the services, queues and pacer as the API gave them', async () => {
    const answer = system()
    stubFetch(jsonResponse(answer))
    const store = useSystemStore()
    expect(store.status).toBeNull()
    await store.refresh()
    expect(store.status).toEqual(answer)
    expect(store.error).toBeNull()
    expect(store.stale).toBe(false)
    expect(store.service('crm')?.latency_ms).toBe(7)
    expect(store.service('nope')).toBeUndefined()
  })

  it('a failed poll keeps the last values and marks them stale; the next good one clears it', async () => {
    const first = system({ checked_at: '2026-11-27T14:02:13Z' })
    stubFetch(jsonResponse(first), problemResponse(503, { code: 'unavailable', detail: 'try again' }), jsonResponse(system({ checked_at: '2026-11-27T14:02:19Z' })))
    const store = useSystemStore()
    await store.refresh()
    await store.refresh()
    expect(store.status).toEqual(first)
    expect(store.error).toMatchObject({ status: 503, code: 'unavailable' })
    expect(store.stale).toBe(true)
    await store.refresh()
    expect(store.status?.checked_at).toBe('2026-11-27T14:02:19Z')
    expect(store.error).toBeNull()
    expect(store.stale).toBe(false)
  })

  it('a failure before any success has an error and nothing to call stale', async () => {
    stubFetch(problemResponse(503, { code: 'unavailable' }))
    const store = useSystemStore()
    await store.refresh()
    expect(store.status).toBeNull()
    expect(store.error).not.toBeNull()
    expect(store.stale).toBe(false)
  })

  it('an aborted poll (the page was hidden) is not a failure: the values stay fresh', async () => {
    const first = system()
    stubFetch(jsonResponse(first), () => {
      throw new DOMException('aborted', 'AbortError')
    })
    const store = useSystemStore()
    await store.refresh()
    await store.refresh(new AbortController().signal)
    expect(store.error).toBeNull()
    expect(store.stale).toBe(false)
    expect(store.status).toEqual(first)
  })

  it('two callers at once share one request', async () => {
    const fetchMock = stubFetch(jsonResponse(system()))
    const store = useSystemStore()
    await Promise.all([store.refresh(), store.refresh()])
    expect(callsTo(fetchMock, 'GET', '/v1/system')).toBe(1)
  })

  it('queueDepth is available plus running over the queues, and null when the API could not read them', async () => {
    stubFetch(
      jsonResponse(system({ queues: [queue('send_sms', { available: 5, running: 2, retryable: 9 }), queue('send_email', { available: 1 }), queue('default', { running: 1 })] })),
      jsonResponse(system({ queues: null })),
    )
    const store = useSystemStore()
    await store.refresh()
    expect(store.queueDepth).toBe(9)
    await store.refresh()
    expect(store.queueDepth).toBeNull()
  })

  it('sending is true only while a send queue has running jobs (not the default queue, not merely waiting jobs)', async () => {
    const store = useSystemStore()
    const answer = async (queues: ReturnType<typeof system>['queues']) => {
      stubFetch(jsonResponse(system({ queues })))
      await store.refresh()
      return store.sending
    }
    expect(await answer([queue('send_sms', { available: 50 }), queue('send_email'), queue('default', { running: 3 })])).toBe(false)
    expect(await answer([queue('send_sms'), queue('send_email', { running: 1 })])).toBe(true)
    expect(await answer([queue('send_sms', { running: 4 })])).toBe(true)
    expect(await answer(null)).toBe(false)
  })

  it('looks a service up by name, and tells a down one', async () => {
    stubFetch(jsonResponse(system({ services: [service('crm', { status: 'down' })] })))
    const store = useSystemStore()
    await store.refresh()
    expect(store.service('crm')?.status).toBe('down')
  })
})
