import { describe, expect, it } from 'vitest'
import { CID, savedCampaign } from '@/test/composeFixtures'
import { PATH } from '@/test/draftFixtures'
import { problemResponse } from '@/test/helpers'
import { bodyOf, serve } from '@/test/serve'
import { cancelSchedule } from './unschedule'

const UNSCHEDULE = `POST ${PATH}/unschedule`
const scheduled = (over = {}) => savedCampaign({ status: 'scheduled', version: 5, send_at: '2026-12-01T09:00:00Z', approved_by: 'Elif K.', ...over })
const draftAgain = () => savedCampaign({ status: 'draft', version: 6, send_at: null })

describe('cancelSchedule: take a scheduled campaign back to a draft', () => {
  it('with a version in hand it sends exactly that version, and returns the draft the server gives back', async () => {
    const be = serve({ [UNSCHEDULE]: () => draftAgain() })
    const r = await cancelSchedule(CID, 5)
    expect(r).toEqual({ kind: 'draft', campaign: draftAgain() })
    expect(bodyOf(be, UNSCHEDULE)).toEqual({ version: 5 })
    expect(be.to(PATH)).toEqual([])
  })

  it('without one (a list row has none) it reads the campaign first and cancels at the version it read', async () => {
    const be = serve({ [PATH]: () => scheduled({ version: 7 }), [UNSCHEDULE]: () => draftAgain() })
    const r = await cancelSchedule(CID)
    expect(r.kind).toBe('draft')
    expect(bodyOf(be, UNSCHEDULE)).toEqual({ version: 7 })
  })

  it('a campaign that is no longer scheduled when it is read is "changed", and nothing is cancelled', async () => {
    const started = savedCampaign({ status: 'approving', send_at: null })
    const be = serve({ [PATH]: () => started, [UNSCHEDULE]: () => draftAgain() })
    expect(await cancelSchedule(CID)).toEqual({ kind: 'changed', campaign: started })
    expect(be.to(PATH, 'POST')).toEqual([])
  })

  it('a 409 (it started, or was cancelled elsewhere) is "changed", with the campaign as it is now', async () => {
    const started = savedCampaign({ status: 'sending', send_at: null })
    let reads = 0
    serve({
      [PATH]: () => (++reads === 1 ? scheduled() : started),
      [UNSCHEDULE]: () => problemResponse(409, { code: 'conflict', detail: 'no longer scheduled' }),
    })
    expect(await cancelSchedule(CID)).toEqual({ kind: 'changed', campaign: started })
  })

  it('a 409 whose re-read also fails is still "changed", just without the campaign', async () => {
    serve({ [UNSCHEDULE]: () => problemResponse(409, { code: 'conflict' }), [PATH]: () => problemResponse(503, { code: 'unavailable' }) })
    expect(await cancelSchedule(CID, 5)).toEqual({ kind: 'changed', campaign: null })
  })

  it('anything else is a failure with the error, and nothing is claimed cancelled', async () => {
    serve({ [UNSCHEDULE]: () => problemResponse(503, { code: 'unavailable', detail: 'try later' }) })
    const r = await cancelSchedule(CID, 5)
    expect(r.kind).toBe('failed')
    if (r.kind === 'failed') expect(r.error.status).toBe(503)
  })

  it('a campaign that cannot be read, when there is no version, is a failure too', async () => {
    serve({ [PATH]: () => problemResponse(404, { code: 'not_found' }) })
    expect((await cancelSchedule(CID)).kind).toBe('failed')
  })
})
