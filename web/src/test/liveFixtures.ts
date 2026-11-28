// Builders for the live screen and the message inspector: a campaign that is being sent, its run
// statistics, a message with its attempt record, and a backend that answers them. Like the other
// fixtures, each takes what a test cares about and fills the rest with the spec's own example
// (the cart reminder), so a test says what matters and nothing else.
import type { AppInfo, AttemptRecord, Campaign, ChannelPacing, Counts, MessageDetail, MessageRow, ProviderStats, RunChannelStats, RunStats, Snapshot } from '@/api'
import { campaignOf, CART_RULE, CID, SMS, SUBJECT, BODY } from './composeFixtures'
import { appInfo, audience, channelCounts, channelStats, demoQueues, demoServices, providerStats, snapshot as baseSnapshot, system } from './fixtures'
import { serve, type Handler, type Served } from './serve'

export { CID }

export const LIVE = `/v1/campaigns/${CID}/live`
export const PATH = `/v1/campaigns/${CID}`
export const STATS = `${PATH}/stats`
export const PROVIDER = `${PATH}/provider-stats`
export const MESSAGES = `${PATH}/messages`

export const NAME = 'Sepet hatırlatma · %30'
export const APPROVED_AT = '2026-11-27T14:02:05Z'
export const MATERIALIZED_AT = '2026-11-27T14:02:06Z'
export const COMPLETED_AT = '2026-11-27T14:02:20Z'

/** A campaign being sent on both channels, as GET /v1/campaigns/{id} answers it. */
export function sendingCampaign(over: Partial<Campaign> = {}): Campaign {
  const counts = over.counts ?? channelCounts({ queued: 600, sending: 2, accepted: 10, delivered: 480, undelivered: 4, failed: 3, skipped: 3 }, { queued: 500, accepted: 20, delivered: 440 })
  return campaignOf({
    name: NAME,
    status: 'sending',
    version: 3,
    rule: CART_RULE,
    sms_body: SMS,
    email_subject: SUBJECT,
    email_body: BODY,
    channels: ['sms', 'email'],
    audience: audience(2070, { sms: 1102, email: 968, both: 0 }),
    approved_by: 'Elif K.',
    approved_at: APPROVED_AT,
    materialized_at: MATERIALIZED_AT,
    counts,
    ...over,
  })
}

/** The campaign when the run is over: everything has a final state. */
export const completedCampaign = (over: Partial<Campaign> = {}): Campaign =>
  sendingCampaign({
    status: 'completed',
    completed_at: COMPLETED_AT,
    counts: channelCounts({ delivered: 1076, undelivered: 14, failed: 9, skipped: 3 }, { delivered: 957, undelivered: 7, failed: 4 }),
    ...over,
  })

export const failedCampaign = (reason = 'the audience rule was rejected: city: not a known field', over: Partial<Campaign> = {}): Campaign =>
  sendingCampaign({ status: 'failed', failure_reason: reason, materialized_at: null, counts: channelCounts({ failed: 0 }, {}), ...over })

/** One live snapshot of the campaign, with the counts and the throttle as the test says. */
export function liveSnapshot(counts: Counts, over: Partial<Snapshot> = {}): Snapshot {
  return baseSnapshot(CID, { counts, materialized_at: MATERIALIZED_AT, at: '2026-11-27T14:02:13Z', ...over })
}

export const paused = (until: string): ChannelPacing => ({ paused: true, paused_until: until })
export const running: ChannelPacing = { paused: false, paused_until: null }

const noCauses = { rate_limited: 0, unavailable: 0, timeout: 0, network: 0, replays: 0 }

/** One channel's run as GET .../stats says it; every number is zero unless a test says otherwise. */
export function channelRun(over: Partial<RunChannelStats> = {}): RunChannelStats {
  return {
    total: 1102,
    states: {},
    reasons: [],
    attempts: [],
    retries: 0,
    retries_by_cause: { ...noCauses },
    reports: { applied: 0, stale: 0 },
    timing: { first_queued: '2026-11-27T14:02:06Z', first_accepted: '2026-11-27T14:02:06.2Z', last_accepted: '2026-11-27T14:02:17.2Z', last_finished: null },
    latency_ms: {
      queue_to_accept: { n: 0, p50: null, p95: null, max: null },
      accept_to_delivered: { n: 0, p50: null, p95: null, max: null },
    },
    rate: { bucket_seconds: 1, peak_per_second: 0, series: [] },
    languages: [],
    ...over,
  }
}

/** A series of one-second buckets from `start`, one count each. */
export function perSecond(start: string, counts: number[], bucketSeconds = 1): Array<{ t: string; n: number }> {
  const t0 = Date.parse(start)
  return counts.map((n, i) => ({ t: new Date(t0 + i * bucketSeconds * 1000).toISOString(), n }))
}

export const runStats = (sms: RunChannelStats | null, email: RunChannelStats | null, at = '2026-11-27T14:02:13Z', people: RunStats['people'] = { targeted: 0, sent: 0, delivered: 0 }): RunStats => ({ generated_at: at, people, channels: { sms, email } })

export const reasonOf = (state: 'failed' | 'undelivered' | 'skipped', code: string, label: string, count: number) => ({ state, code, label, count })

/** What the providers counted for the campaign: no duplicates unless a test says so. */
export const provider = (over: Partial<ProviderStats> = {}): ProviderStats => providerStats(over)
export { channelStats }

// --- messages -----------------------------------------------------------------------------------

export const MID = '9b2e6c1d-3f4a-5c8e-a1b2-7d4e0f6a9c35'

export const attempt = (n: number, over: Partial<AttemptRecord> = {}): AttemptRecord => ({
  attempt: n,
  outcome: 'accepted',
  http_status: 202,
  error_code: null,
  label: 'Accepted',
  started_at: '2026-11-27T14:02:07.125Z',
  duration_ms: 86,
  ...over,
})

export const messageRow = (over: Partial<MessageRow> = {}): MessageRow => ({
  id: MID,
  channel: 'sms',
  state: 'delivered',
  attempts: 1,
  to: '+90555*****67',
  first_name: 'Elif',
  error_code: null,
  queued_at: '2026-11-27T14:02:07.120Z',
  accepted_at: '2026-11-27T14:02:07.211Z',
  finished_at: '2026-11-27T14:02:09.640Z',
  ...over,
})

/** A message that needed a second attempt after a 503, the case the approved inspector shows first. */
export function messageDetail(over: Partial<MessageDetail> = {}): MessageDetail {
  return {
    ...messageRow(),
    attempts: 2,
    accepted_at: '2026-11-27T14:02:08.095Z',
    provider_message_id: 'sms_01JD7QK4X',
    error_detail: null,
    rendered: { sms_body: 'Selam Elif, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.' },
    events: [{ event_id: 'evt_01JD7R2M', status: 'delivered', outcome: 'applied', occurred_at: '2026-11-27T14:02:09.640Z', received_at: '2026-11-27T14:02:09.650Z' }],
    idempotency_key: MID,
    language: null,
    copy_language: null,
    attempt_log: [
      attempt(1, { outcome: 'unavailable', http_status: 503, label: 'Service unavailable (HTTP 503)', started_at: '2026-11-27T14:02:07.125Z', duration_ms: 86 }),
      attempt(2, { started_at: '2026-11-27T14:02:08.011Z', duration_ms: 84 }),
    ],
    ...over,
  }
}

// --- the backend ----------------------------------------------------------------------------------

export interface LiveBackend {
  served: Served
  /** What the server answers now; a test replaces these between requests. */
  server: { campaign: Campaign; stats: RunStats; provider: ProviderStats; app: AppInfo }
}

/**
 * The backend of the live screen: the campaign, its statistics, what the providers counted, the
 * app and the services. Anything a test does not plan for fails loudly.
 */
export function liveBackend(over: Partial<LiveBackend['server']> = {}, extra: Record<string, Handler> = {}): LiveBackend {
  const server: LiveBackend['server'] = {
    campaign: sendingCampaign(),
    stats: runStats(channelRun(), channelRun({ total: 968 })),
    provider: provider(),
    app: appInfo(),
    ...over,
  }
  const served = serve({
    '/v1/app': () => server.app,
    [PATH]: () => server.campaign,
    [STATS]: () => server.stats,
    [PROVIDER]: () => server.provider,
    '/v1/system': () => system({ services: demoServices(), queues: demoQueues() }),
    ...extra,
  })
  return { served, server }
}
