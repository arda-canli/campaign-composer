// Builders for the wire shapes the screens read. Each takes the fields a test cares about and
// fills the rest with something plausible, so a test says what matters and nothing else.
import type {
  AppInfo,
  Audience,
  CampaignStatus,
  CampaignSummary,
  Counts,
  MessageState,
  PacerState,
  Pacing,
  ProviderChannelStats,
  ProviderStats,
  QueueDepth,
  ServiceStatus,
  Snapshot,
  StateCounts,
  SystemStatus,
} from '@/api'

export const PACING: Pacing = { sms_per_sec: 100, email_per_sec: 100, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 90 }

export const appInfo = (over: Partial<AppInfo> = {}): AppInfo => ({
  environment: 'demo',
  llm: { mode: 'demo', model: 'claude-opus-5-5' },
  user: { username: 'elif', display_name: 'Elif K.' },
  version: 'dev',
  pacing: PACING,
  customers: 5000,
  ...over,
})

export const stateCounts = (over: Partial<StateCounts> = {}): StateCounts => ({
  queued: 0,
  sending: 0,
  accepted: 0,
  delivered: 0,
  undelivered: 0,
  failed: 0,
  skipped: 0,
  ...over,
})

export const channelCounts = (sms: Partial<StateCounts> = {}, email: Partial<StateCounts> = {}): Counts => ({
  sms: stateCounts(sms),
  email: stateCounts(email),
})

/** The sum over both channels, which is what a list row carries. */
export function sumCounts(counts: Counts): StateCounts {
  const out = stateCounts()
  for (const ch of [counts.sms, counts.email]) for (const k of Object.keys(ch) as MessageState[]) out[k] += ch[k]
  return out
}

export const audience = (total: number, over: Partial<Audience> = {}): Audience => ({
  total,
  sms: Math.round(total * 0.8),
  email: Math.round(total * 0.7),
  // Between the fewest (0.5) and the most (0.7) that SMS 0.8 and email 0.7 allow; the CRM counts it.
  both: Math.round(total * 0.6),
  max_first_name_len: { sms: 9, email: 9 },
  non_gsm_names: { sms: 0, email: 0 },
  languages: null,
  ...over,
})

let seq = 0

export function summary(over: Partial<CampaignSummary> & { status?: CampaignStatus } = {}): CampaignSummary {
  const n = ++seq
  // A campaign that has been counted has a rule and, in these builders, copy for both channels.
  const counted = over.audience != null
  return {
    id: `0190e000-0000-7000-8000-${String(n).padStart(12, '0')}`,
    name: `Campaign ${n}`,
    status: 'draft',
    audience: null,
    composing: false,
    created_at: '2026-11-27T09:00:00Z',
    updated_at: '2026-11-27T09:00:00Z',
    totals: stateCounts(),
    failure_reason: null,
    send_at: null,
    channels: counted ? ['sms', 'email'] : [],
    has_rule: counted,
    ...over,
  }
}

export function snapshot(id: string, over: Partial<Snapshot> = {}): Snapshot {
  const counts = over.counts ?? channelCounts()
  // The throttle is read only while the campaign is approving or sending.
  const status = over.status ?? 'sending'
  const throttled = status === 'approving' || status === 'sending'
  return {
    campaign_id: id,
    status: 'sending',
    version: 3,
    counts,
    totals: sumCounts(counts),
    materialized_at: '2026-11-27T09:00:05Z',
    completed_at: null,
    pacing: throttled ? { sms: { paused: false, paused_until: null }, email: { paused: false, paused_until: null } } : null,
    at: '2026-11-27T09:00:13Z',
    ...over,
  }
}

export const service = (name: string, over: Partial<ServiceStatus> = {}): ServiceStatus => ({
  name,
  mode: '',
  status: 'up',
  latency_ms: 4,
  ...over,
})

/** The six services a demo stack reports, in the backend's order. */
export const demoServices = (): ServiceStatus[] => [
  service('api', { mode: 'demo', latency_ms: 0 }),
  service('postgres', { latency_ms: 2 }),
  service('worker', { latency_ms: 5 }),
  service('crm', { mode: 'mock', latency_ms: 7 }),
  service('sms-service', { mode: 'mock', latency_ms: 9 }),
  service('email-service', { mode: 'mock', latency_ms: 11 }),
]

export const queue = (name: string, over: Partial<QueueDepth> = {}): QueueDepth => ({
  name,
  available: 0,
  running: 0,
  retryable: 0,
  scheduled: 0,
  ...over,
})

export const demoQueues = (): QueueDepth[] => [queue('send_sms'), queue('send_email'), queue('default')]

export const pacer = (channel: 'sms' | 'email', over: Partial<PacerState> = {}): PacerState => ({
  channel,
  target_per_sec: 90,
  paused: false,
  paused_until: null,
  reserved_ahead_ms: 0,
  ...over,
})

export const system = (over: Partial<SystemStatus> = {}): SystemStatus => ({
  services: demoServices(),
  queues: demoQueues(),
  pacer: [pacer('sms'), pacer('email')],
  checked_at: '2026-11-27T14:02:13Z',
  ...over,
})

export const channelStats = (over: Partial<ProviderChannelStats> = {}): ProviderChannelStats => ({
  accepted: 100,
  replays: { idempotent: 0, after_ack_lost: 0 },
  rejected: {},
  rate_limited: { limiter: 0, random: 0 },
  faults: { '5xx': 0, ack_lost: 0 },
  duplicate_recipients: 0,
  max_per_recipient: 1,
  max_in_any_second: 90,
  ...over,
})

export const providerStats = (over: Partial<ProviderStats> = {}): ProviderStats => ({
  sms: channelStats(),
  email: channelStats(),
  checked_at: '2026-11-27T14:02:13Z',
  ...over,
})
