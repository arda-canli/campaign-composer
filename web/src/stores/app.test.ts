import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useAppStore } from './app'
import type { AppInfo } from '@/api'
import { callsTo, jsonResponse, problemResponse, stubFetch } from '@/test/helpers'

const INFO: AppInfo = {
  environment: 'uat',
  llm: { mode: 'anthropic', model: 'claude-opus-5-5' },
  user: { username: 'elif', display_name: 'Elif K.' },
  version: '1.2.3',
  pacing: { sms_per_sec: 100, email_per_sec: 100, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 90 },
  customers: 5000,
}

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => vi.unstubAllGlobals())

describe('app store', () => {
  it('loads /v1/app once and exposes the environment and the LLM', async () => {
    const fetchMock = stubFetch(jsonResponse(INFO))
    const app = useAppStore()
    expect(app.environment).toBeNull()
    expect(app.llm).toBeNull()

    await Promise.all([app.load(), app.load()]) // two callers at once share one request
    await app.load() // and a loaded store never asks again
    expect(callsTo(fetchMock, 'GET', '/v1/app')).toBe(1)
    expect(app.environment).toBe('uat')
    expect(app.llm).toEqual({ mode: 'anthropic', model: 'claude-opus-5-5' })
  })

  it('keeps the error of a failed load and asks again on the next call', async () => {
    const fetchMock = stubFetch(problemResponse(503, { code: 'unavailable' }), jsonResponse(INFO))
    const app = useAppStore()
    await app.load()
    expect(app.info).toBeNull()
    expect(app.error).toMatchObject({ status: 503, code: 'unavailable' })

    await app.load()
    expect(app.error).toBeNull()
    expect(app.environment).toBe('uat')
    expect(callsTo(fetchMock, 'GET', '/v1/app')).toBe(2)
  })

  it('reset() forgets what it learned, so the next sign-in reads the environment afresh', async () => {
    const fetchMock = stubFetch(jsonResponse(INFO))
    const app = useAppStore()
    await app.load()
    app.reset()
    expect(app.environment).toBeNull()
    await app.load()
    expect(callsTo(fetchMock, 'GET', '/v1/app')).toBe(2)
  })
})
