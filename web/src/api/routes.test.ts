import { afterEach, describe, expect, it, vi } from 'vitest'
import * as api from './routes'
import { callOf, jsonResponse, stubFetch } from '@/test/helpers'

afterEach(() => vi.unstubAllGlobals())

const CAMPAIGN = '0d3d2f1c-0000-4000-8000-000000000001'
const MESSAGE = '0d3d2f1c-0000-4000-8000-0000000000aa'

// One row per route of the backend (docs/plan/frontend-plan.md §2): method, path, body.
const cases: Array<{ name: string; call: () => Promise<unknown>; method: string; url: string; body?: unknown }> = [
  { name: 'whoami', call: () => api.whoami(), method: 'GET', url: '/v1/session' },
  { name: 'signIn', call: () => api.signIn('elif', 'pw'), method: 'POST', url: '/v1/session', body: { username: 'elif', password: 'pw' } },
  { name: 'signOut', call: () => api.signOut(), method: 'DELETE', url: '/v1/session' },
  { name: 'getApp', call: () => api.getApp(), method: 'GET', url: '/v1/app' },
  { name: 'getSystem', call: () => api.getSystem(), method: 'GET', url: '/v1/system' },
  { name: 'listCampaigns', call: () => api.listCampaigns({ limit: 20, before: 'x' }), method: 'GET', url: '/v1/campaigns?limit=20&before=x' },
  { name: 'createCampaign', call: () => api.createCampaign('a brief'), method: 'POST', url: '/v1/campaigns', body: { brief: 'a brief' } },
  { name: 'getCampaign', call: () => api.getCampaign(CAMPAIGN), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}` },
  {
    name: 'patchCampaign',
    call: () => api.patchCampaign(CAMPAIGN, { version: 3, sms_body: '' }),
    method: 'PATCH',
    url: `/v1/campaigns/${CAMPAIGN}`,
    body: { version: 3, sms_body: '' },
  },
  {
    name: 'checkCampaign',
    call: () => api.checkCampaign(CAMPAIGN, { email_subject: 'Hi {{first_name}}' }),
    method: 'POST',
    url: `/v1/campaigns/${CAMPAIGN}/check`,
    body: { email_subject: 'Hi {{first_name}}' },
  },
  { name: 'approveCampaign', call: () => api.approveCampaign(CAMPAIGN, 4), method: 'POST', url: `/v1/campaigns/${CAMPAIGN}/approve`, body: { version: 4 } },
  {
    name: 'approveCampaign scheduled',
    call: () => api.approveCampaign(CAMPAIGN, 4, '2026-12-01T09:00:00.000Z'),
    method: 'POST',
    url: `/v1/campaigns/${CAMPAIGN}/approve`,
    body: { version: 4, send_at: '2026-12-01T09:00:00.000Z' },
  },
  { name: 'unscheduleCampaign', call: () => api.unscheduleCampaign(CAMPAIGN, 5), method: 'POST', url: `/v1/campaigns/${CAMPAIGN}/unschedule`, body: { version: 5 } },
  {
    name: 'listMessages',
    call: () => api.listMessages(CAMPAIGN, { channel: 'sms', state: 'failed', limit: 50 }),
    method: 'GET',
    url: `/v1/campaigns/${CAMPAIGN}/messages?channel=sms&state=failed&limit=50`,
  },
  { name: 'getMessage', call: () => api.getMessage(CAMPAIGN, MESSAGE), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}/messages/${MESSAGE}` },
  { name: 'getProviderStats', call: () => api.getProviderStats(CAMPAIGN), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}/provider-stats` },
  // The insight routes of T13. The funnel is a GET in the backend (internal/campaign/api/api.go), not the POST the plan sketched.
  { name: 'getFunnel', call: () => api.getFunnel(CAMPAIGN), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}/funnel` },
  { name: 'getSample', call: () => api.getSample(CAMPAIGN, 8), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}/sample?limit=8` },
  { name: 'getSample without a limit', call: () => api.getSample(CAMPAIGN), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}/sample` },
  { name: 'getCampaignStats', call: () => api.getCampaignStats(CAMPAIGN), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}/stats` },
  // Claude's last proposal (T15): what the review's "what changed" and "Reset to Claude's draft" read.
  { name: 'getProposal', call: () => api.getProposal(CAMPAIGN), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}/proposal` },
  // The record of each compose run, which the report shows as how the campaign was drafted (T15).
  { name: 'getComposeRuns', call: () => api.getComposeRuns(CAMPAIGN), method: 'GET', url: `/v1/campaigns/${CAMPAIGN}/runs` },
  // The Stop button of the compose screen (T14). The run itself is started with composeStream; this stops it.
  { name: 'cancelCompose', call: () => api.cancelCompose(CAMPAIGN), method: 'POST', url: `/v1/campaigns/${CAMPAIGN}/compose/cancel` },
]

describe('routes (row 4: one function per route)', () => {
  it.each(cases)('$name calls $method $url', async ({ call, method, url, body }) => {
    const fetchMock = stubFetch(jsonResponse({}))
    await call()
    const sent = callOf(fetchMock)
    expect(sent.url).toBe(url)
    expect(sent.init.method ?? 'GET').toBe(method)
    if (body === undefined) expect(sent.init.body).toBeUndefined()
    else expect(JSON.parse(String(sent.init.body))).toEqual(body)
  })

  it('cancelCompose gives back the id of the run it stopped', async () => {
    stubFetch(jsonResponse({ run_id: 'run-1' }, 202))

    await expect(api.cancelCompose(CAMPAIGN)).resolves.toEqual({ run_id: 'run-1' })
  })

  it('cancelCompose escapes the id like every other route', async () => {
    const fetchMock = stubFetch(jsonResponse({ run_id: 'x' }, 202))
    await api.cancelCompose('../system')
    expect(callOf(fetchMock).url).toBe('/v1/campaigns/..%2Fsystem/compose/cancel')
  })

  it('escapes ids so a value cannot climb out of its path segment', async () => {
    const fetchMock = stubFetch(jsonResponse({}))
    await api.getCampaign('../system')
    expect(callOf(fetchMock).url).toBe('/v1/campaigns/..%2Fsystem')
  })
})

describe('getDemoCredentials (the pre-filled demo sign-in)', () => {
  it('asks GET /v1/session/demo and returns the account', async () => {
    const mock = stubFetch(jsonResponse({ username: 'zeynep', password: 'pw' }))
    expect(await api.getDemoCredentials()).toEqual({ username: 'zeynep', password: 'pw' })
    const { url, init } = callOf(mock)
    expect(url).toBe('/v1/session/demo')
    expect(init.method ?? 'GET').toBe('GET')
  })

  it('answers null for a 404 (the route is not there outside the demo)', async () => {
    stubFetch(new Response('404 page not found', { status: 404 }))
    expect(await api.getDemoCredentials()).toBeNull()
  })

  it('answers null for any other failure: a 500, no network, a body that is not JSON, a wrong shape', async () => {
    stubFetch(new Response('boom', { status: 500 }))
    expect(await api.getDemoCredentials()).toBeNull()
    stubFetch(new Error('offline'))
    expect(await api.getDemoCredentials()).toBeNull()
    stubFetch(new Response('<html>', { status: 200 }))
    expect(await api.getDemoCredentials()).toBeNull()
    stubFetch(jsonResponse({ username: 'zeynep' }))
    expect(await api.getDemoCredentials()).toBeNull()
  })

  it('never sends a 401 to the sign-in redirect', async () => {
    stubFetch(new Response('no', { status: 401 }))
    expect(await api.getDemoCredentials()).toBeNull()
  })
})
