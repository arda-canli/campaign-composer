// Builders for the campaign report's tests: the run of the approved mock (app-report.html) as the backend would
// have counted it, and a backend that answers it. The numbers are the mock's own, so a test can say "2,033 of
// 2,067" and mean the page the user approved; each builder takes what a test cares about and fills the rest.
import type { ComposeRun, ComposeRuns, ProviderStats, RunChannelStats, RunStats } from '@/api'
import { channelRun, completedCampaign, liveBackend, perSecond, provider, reasonOf, runStats, PATH, type LiveBackend } from './liveFixtures'
import { channelStats } from './fixtures'

export { CID, completedCampaign, sendingCampaign, failedCampaign, MESSAGES, STATS, PROVIDER, PATH } from './liveFixtures'
export const RUNS = `${PATH}/runs`

const START = '2026-11-27T14:02:06Z'

/** SMS of the mock: 1,102 queued, 3 skipped, 9 failed (invalid number), 14 undelivered, 1,076 delivered, 37 retries. */
export const smsRun = (over: Partial<RunChannelStats> = {}): RunChannelStats =>
  channelRun({
    total: 1102,
    states: { queued: 0, sending: 0, accepted: 0, delivered: 1076, undelivered: 14, failed: 9, skipped: 3 },
    reasons: [
      reasonOf('undelivered', '30003', 'Phone unreachable (switched off or out of coverage)', 14),
      reasonOf('failed', 'invalid_recipient', 'Invalid phone number or email address', 9),
      reasonOf('skipped', 'consent_revoked', 'Consent withdrawn before sending', 3),
    ],
    retries: 37,
    retries_by_cause: { rate_limited: 1, unavailable: 31, timeout: 5, network: 0, replays: 0 },
    reports: { applied: 1090, stale: 0 },
    timing: { first_queued: START, first_accepted: '2026-11-27T14:02:06.2Z', last_accepted: '2026-11-27T14:02:18.2Z', last_finished: '2026-11-27T14:02:20Z' },
    latency_ms: {
      queue_to_accept: { n: 1090, p50: 140, p95: 620, max: 1840 },
      accept_to_delivered: { n: 1076, p50: 1100, p95: 2400, max: 3900 },
    },
    // 1,090 accepted: a second at the cap, none in the second the 429 paused, and the last bucket part full.
    rate: { bucket_seconds: 1, peak_per_second: 100, series: perSecond(START, [100, 100, 100, 100, 100, 0, 100, 100, 100, 100, 100, 90]) },
    ...over,
  })

/** Email of the mock: 968 queued, 4 failed, 7 bounced, 957 delivered, 12 retries and one lost acknowledgement replayed. */
export const emailRun = (over: Partial<RunChannelStats> = {}): RunChannelStats =>
  channelRun({
    total: 968,
    states: { queued: 0, sending: 0, accepted: 0, delivered: 957, undelivered: 7, failed: 4, skipped: 0 },
    reasons: [
      reasonOf('undelivered', 'bounced', 'Email bounced (the address does not exist or cannot receive mail)', 7),
      reasonOf('failed', 'invalid_recipient', 'Invalid phone number or email address', 4),
    ],
    retries: 12,
    retries_by_cause: { rate_limited: 0, unavailable: 11, timeout: 1, network: 0, replays: 1 },
    reports: { applied: 964, stale: 0 },
    timing: { first_queued: START, first_accepted: '2026-11-27T14:02:06.2Z', last_accepted: '2026-11-27T14:02:15.9Z', last_finished: '2026-11-27T14:02:19Z' },
    latency_ms: {
      queue_to_accept: { n: 964, p50: 95, p95: 410, max: 2100 },
      accept_to_delivered: { n: 957, p50: 900, p95: 1800, max: 2600 },
    },
    rate: { bucket_seconds: 1, peak_per_second: 100, series: perSecond(START, [100, 100, 100, 100, 100, 100, 100, 100, 100, 64]) },
    ...over,
  })

export const finishedStats = (): RunStats => runStats(smsRun(), emailRun(), '2026-11-27T14:02:21Z')

/** What the two services counted for the campaign: the busiest second at the cap, and no duplicate. */
export const providerOf = (over: Partial<ProviderStats> = {}): ProviderStats =>
  provider({
    sms: channelStats({ accepted: 1090, max_in_any_second: 100 }),
    email: channelStats({ accepted: 964, replays: { idempotent: 0, after_ack_lost: 1 }, max_in_any_second: 100 }),
    ...over,
  })

export const composeRun = (over: Partial<ComposeRun> = {}): ComposeRun => ({
  kind: 'brief',
  end: 'proposed',
  failure_code: null,
  turns: 4,
  repairs: 0,
  tokens: { input: 5210, output: 1034, cache_read: 4800, cache_write: 0 },
  started_at: '2026-11-27T13:40:00Z',
  finished_at: '2026-11-27T13:40:09.400Z',
  user: 'Elif K.',
  ...over,
})

/** The record of the draft behind the mock's campaign, newest first as the server lists them: a brief, a question, its answer, a refine that Claude had to repair. */
export const composeRuns = (): ComposeRuns => ({
  runs: [
    composeRun({ kind: 'message', turns: 2, repairs: 1, tokens: { input: 1900, output: 700, cache_read: 5200, cache_write: 0 }, started_at: '2026-11-27T13:52:10Z', finished_at: '2026-11-27T13:52:16.200Z' }),
    composeRun({ kind: 'answer', turns: 3, started_at: '2026-11-27T13:44:00Z', finished_at: '2026-11-27T13:44:07.500Z' }),
    composeRun({ kind: 'brief', end: 'question', turns: 2, started_at: '2026-11-27T13:40:00Z', finished_at: '2026-11-27T13:40:04.100Z' }),
  ],
})

/** The backend of the report: the finished campaign, its statistics, what the providers counted and how it was drafted. */
export function reportBackend(over: Partial<LiveBackend['server']> & { runs?: ComposeRuns } = {}, extra: Parameters<typeof liveBackend>[1] = {}): LiveBackend & { runs: { current: ComposeRuns } } {
  const { runs, ...rest } = over
  const held = { current: runs ?? composeRuns() }
  const be = liveBackend({ campaign: completedCampaign(), stats: finishedStats(), provider: providerOf(), ...rest }, { [RUNS]: () => held.current, ...extra })
  return Object.assign(be, { runs: held })
}
