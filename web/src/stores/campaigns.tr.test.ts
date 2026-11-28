import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { jsonResponse, problemResponse, stubFetch } from '@/test/helpers'
import { summary } from '@/test/fixtures'
import { useCampaignsStore } from './campaigns'

const id = '0190e000-0000-7000-8000-000000000001'
const asCampaign = (_n: number, over: Record<string, unknown> = {}) => ({ id, status: 'scheduled', version: 5, send_at: '2026-11-27T12:30:00Z', ...over })
const sched = () => summary({ id, status: 'scheduled', send_at: '2026-12-01T09:00:00Z' })

beforeEach(() => {
  setActivePinia(createPinia())
  setLocale('tr')
})

describe('what a failed cancel says, in Turkish', () => {
  it('a refused cancel says why, in the language of the moment, and follows a switch', async () => {
    stubFetch((input, init) => {
      const u = new URL(String(input), 'http://x')
      if (u.pathname === '/v1/campaigns') return jsonResponse({ campaigns: [sched()], next: null })
      if (init?.method === 'POST') return problemResponse(503, { code: 'unavailable', detail: 'The database is busy.' })
      return jsonResponse(asCampaign(1))
    })
    const store = useCampaignsStore()
    await store.load()
    await store.cancelSchedule(id)
    expect(store.notes[id]).toBe('Zamanlama iptal edilemedi. Hizmet şimdilik yanıt vermiyor. Birazdan tekrar deneyin.')
    setLocale('en')
    expect(store.notes[id]).toBe('The schedule was not cancelled. The database is busy.')
  })

  it('a cancel that lost to the clock says the list changed', async () => {
    let listed = 0
    stubFetch((input, init) => {
      const u = new URL(String(input), 'http://x')
      if (u.pathname === '/v1/campaigns') return jsonResponse({ campaigns: [++listed === 1 ? sched() : { ...sched(), status: 'sending', send_at: null }], next: null })
      if (init?.method === 'POST') return problemResponse(409, { code: 'conflict' })
      return jsonResponse(asCampaign(1, listed > 1 ? { status: 'sending', send_at: null } : {}))
    })
    const store = useCampaignsStore()
    await store.load()
    await store.cancelSchedule(id)
    expect(store.notes[id]).toBe('Siz bakarken kampanya değişti: liste güncellendi.')
  })
})
