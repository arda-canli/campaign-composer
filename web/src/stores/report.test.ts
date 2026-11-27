import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { problemResponse } from '@/test/helpers'
import { CID, completedCampaign, PATH, PROVIDER, sendingCampaign, STATS, runStats } from '@/test/liveFixtures'
import { emailRun, reportBackend, RUNS, smsRun } from '@/test/reportFixtures'
import { campaignOf } from '@/test/composeFixtures'
import { useReportStore } from './report'

// FE7, the data flow of the report: the campaign first, then what explains it (the run's statistics, what the
// providers counted, how it was drafted, the services' modes) read together; each part fails on its own; a late answer
// of another campaign is dropped; nothing polls, because a finished campaign does not change.

let store: ReturnType<typeof useReportStore>
const SYSTEM = '/v1/system'

beforeEach(() => {
  setActivePinia(createPinia())
  store = useReportStore()
})
afterEach(() => {
  store.leave()
  vi.unstubAllGlobals()
})

async function opened(over: Parameters<typeof reportBackend>[0] = {}, extra: Parameters<typeof reportBackend>[1] = {}) {
  const be = reportBackend(over, extra)
  await store.open(CID)
  await flushPromises()
  return be
}

describe('FE7 data flow: opening a campaign', () => {
  it('reads the campaign, then its statistics, the providers\' counts, its compose runs and the services, once each', async () => {
    const be = await opened()
    expect(store.loadStatus).toBe('ready')
    expect(store.campaign?.name).toBe('Sepet hatırlatma · %30')
    expect(store.stats?.channels.sms?.total).toBe(1102)
    expect(store.provider?.sms?.max_in_any_second).toBe(100)
    expect(store.runs).toHaveLength(3)
    expect(be.served.asked.filter((a) => a === `GET ${PATH}`)).toHaveLength(1)
    expect(be.served.to(STATS).length).toBe(1)
    expect(be.served.to(PROVIDER).length).toBe(1)
    expect(be.served.to(RUNS).length).toBe(1)
    expect(be.served.to(SYSTEM).length).toBe(1)
  })

  it('is finished when the campaign has completed or failed, and not while it is sending', async () => {
    await opened()
    expect(store.finished).toBe(true)
    expect(store.status).toBe('completed')
    store.leave()
    await opened({ campaign: sendingCampaign() })
    expect(store.finished).toBe(false)
  })

  it('shows the channels that have messages, in the order of the page', async () => {
    await opened()
    expect(store.channels).toEqual(['sms', 'email'])
    store.leave()
    await opened({ stats: runStats(null, emailRun()) })
    expect(store.channels).toEqual(['email'])
  })

  it('a draft has nothing to report, so nothing beyond the campaign is read', async () => {
    const be = await opened({ campaign: campaignOf({ status: 'draft' }) })
    expect(store.loadStatus).toBe('ready')
    expect(be.served.to(STATS)).toEqual([])
    expect(be.served.to(PROVIDER)).toEqual([])
    expect(be.served.to(RUNS)).toEqual([])
  })

  it('a campaign that cannot be read is an error and reads nothing else', async () => {
    const be = await opened({}, { [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'campaign not found' }) })
    expect(store.loadStatus).toBe('error')
    expect(store.loadError?.status).toBe(404)
    expect(be.served.to(STATS)).toEqual([])
  })
})

describe('FE7 data flow: a part that fails fails alone', () => {
  it('the statistics failing leave the rest, and say so', async () => {
    await opened({}, { [STATS]: () => problemResponse(503, { code: 'unavailable', detail: 'try again' }) })
    expect(store.loadStatus).toBe('ready')
    expect(store.stats).toBeNull()
    expect(store.statsFailed).toBe(true)
    expect(store.provider).not.toBeNull()
    expect(store.runs).not.toBeNull()
  })

  it('the providers failing, or the compose runs failing, is each its own flag', async () => {
    await opened({}, { [PROVIDER]: () => problemResponse(503, { code: 'unavailable' }), [RUNS]: () => problemResponse(503, { code: 'unavailable' }) })
    expect([store.providerFailed, store.runsFailed, store.statsFailed]).toEqual([true, true, false])
    expect(store.runs).toBeNull()
  })

  it('the services failing is no news to the report: the print runs just do not name the mode', async () => {
    await opened({}, { [SYSTEM]: () => problemResponse(503, { code: 'unavailable' }) })
    expect(store.loadStatus).toBe('ready')
  })
})

describe('FE7 data flow: reading again', () => {
  it('reads all of it again, the campaign too, so a campaign that finished meanwhile says so', async () => {
    const be = await opened({ campaign: sendingCampaign(), stats: runStats(smsRun({ states: { delivered: 500, accepted: 20, queued: 582 } }), null) })
    expect(store.finished).toBe(false)
    be.server.campaign = completedCampaign()
    be.server.stats = runStats(smsRun(), emailRun())
    await store.refresh()
    expect(store.finished).toBe(true)
    expect(store.stats?.channels.sms?.states.delivered).toBe(1076)
    expect(be.served.to(STATS).length).toBe(2)
    expect(store.refreshing).toBe(false)
  })

  it('keeps the last good numbers when a read fails, and says the read failed', async () => {
    await opened()
    reportBackend({}, { [STATS]: () => problemResponse(503, { code: 'unavailable' }) })
    await store.refresh()
    expect(store.stats?.channels.sms?.total).toBe(1102)
    expect(store.statsFailed).toBe(true)
  })

  it('says it is reading while it reads', async () => {
    let release: () => void = () => undefined
    const held = new Promise<void>((r) => (release = r))
    await opened()
    reportBackend({}, { [STATS]: async () => (await held, runStats(smsRun(), emailRun())) })
    const reading = store.refresh()
    await flushPromises()
    expect(store.refreshing).toBe(true)
    release()
    await reading
    expect(store.refreshing).toBe(false)
  })
})

describe('FE7 data flow: leaving', () => {
  it('forgets everything, and an answer that arrives late is dropped, never shown', async () => {
    let release: () => void = () => undefined
    const held = new Promise<void>((r) => (release = r))
    reportBackend({}, { [STATS]: async () => (await held, runStats(smsRun(), emailRun())) })
    const opening = store.open(CID)
    await flushPromises()
    store.leave()
    release()
    await opening
    await flushPromises()
    expect(store.stats).toBeNull()
    expect(store.loadStatus).toBe('idle')
    expect(store.campaign).toBeNull()
  })

  it('opening another campaign drops the first', async () => {
    await opened()
    reportBackend({}, {
      '/v1/campaigns/other': () => completedCampaign({ id: 'other', name: 'Other' }),
      '/v1/campaigns/other/stats': () => runStats(null, emailRun()),
      '/v1/campaigns/other/provider-stats': () => ({ sms: null, email: null, checked_at: '2026-11-27T14:02:21Z' }),
      '/v1/campaigns/other/runs': () => ({ runs: [] }),
    })
    await store.open('other')
    await flushPromises()
    expect(store.campaign?.name).toBe('Other')
    expect(store.stats?.channels.sms).toBeNull()
    expect(store.runs).toEqual([])
  })
})

describe('FE7 data flow: what a reason code means', () => {
  it('is the label the statistics carry for it, and unknown for a code they have not counted', async () => {
    await opened()
    expect(store.reasonLabel('sms', 'invalid_recipient')).toBe('Invalid phone number or email address')
    expect(store.reasonLabel('email', 'bounced')).toBe('Email bounced (the address does not exist or cannot receive mail)')
    expect(store.reasonLabel('sms', 'nothing_like_it')).toBeNull()
    expect(store.reasonLabel('sms', 'bounced')).toBeNull()
  })

  it('is unknown before the statistics are read', () => {
    expect(store.reasonLabel('sms', 'invalid_recipient')).toBeNull()
  })
})
