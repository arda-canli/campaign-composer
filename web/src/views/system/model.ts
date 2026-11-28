// What the System screen says, derived from what /v1/app and /v1/system gave. Nothing here is
// invented: a station shows a fact only when the API carried it, and says "not reported" when
// the API could not.
import type { AppInfo, Environment, PacerState, ServiceStatus, SystemStatus } from '@/api'
import type { NodeId } from './edges'
import { m } from './messages'

export interface Pill {
  /** The word before the value: "health", "mode". Empty for a pill that is only a value. */
  prefix: string
  value: string
  /** The dp-health variant. */
  cls: string
}

export interface Fact {
  label: string
  text?: string
  /** A number the split-flap draws; `suffix` follows it ("/s"). */
  flap?: number
  suffix?: string
}

export interface Station {
  id: NodeId
  title: string
  external: boolean
  pills: Pill[]
  role: string
  facts: Fact[]
  /** The moment a 429 pause ends, while the channel is paused. */
  pausedUntil: string | null
  /** An outside provider: whether this deployment calls it. */
  active: boolean | null
  llm: 'mock' | 'real' | null
  /** Who calls it and whom it calls: the text the narrow layout shows in place of the diagram. */
  links: string
}

const notReported = () => m().station.notReported

const healthPill = (svc: ServiceStatus | undefined): Pill => {
  const t = m().station
  if (!svc) return { prefix: t.health, value: notReported(), cls: '' }
  return svc.status === 'up' ? { prefix: t.health, value: t.up, cls: 'dp-health--up' } : { prefix: t.health, value: t.down, cls: 'dp-health--down' }
}

const modePill = (mode: string): Pill => ({ prefix: m().station.mode, value: mode, cls: mode === 'prod' ? 'dp-health--prod' : mode === 'mock' ? 'dp-health--mock' : '' })

const latency = (svc: ServiceStatus): Fact => ({ label: m().station.latency, text: `${svc.latency_ms} ms` })

const rate = (n: number): Pick<Fact, 'flap' | 'text' | 'suffix'> => (Number.isInteger(n) ? { flap: n, suffix: '/s' } : { text: `${n}/s` })

function sendFacts(svc: ServiceStatus | undefined, pacer: PacerState | undefined, pacerKnown: boolean, cap: number | undefined): Fact[] {
  const facts: Fact[] = svc ? [latency(svc)] : []
  if (!pacerKnown || !pacer) {
    // The pacer's rows could not be read: say so rather than leave a gap that looks like zero.
    facts.push({ label: m().station.targetRate, text: notReported() })
    return facts
  }
  facts.push({ label: m().station.targetRate, ...rate(pacer.target_per_sec) })
  if (cap !== undefined) facts.push({ label: m().station.cap, text: `${cap}/s` })
  facts.push({ label: m().station.bookedAhead, text: `${pacer.reserved_ahead_ms} ms` })
  return facts
}

/** Every station of the stack, in the order of the mock's grid. */
export function buildStations(app: AppInfo | null, status: SystemStatus): Station[] {
  const svc = (name: string) => status.services.find((s) => s.name === name)
  const queues = status.queues
  const sms = svc('sms-service')
  const email = svc('email-service')
  const pacer = (channel: 'sms' | 'email') => status.pacer?.find((p) => p.channel === channel)
  const worker = svc('worker')
  const api = svc('api')
  const pg = svc('postgres')
  const crm = svc('crm')

  const pgFacts: Fact[] = pg ? [latency(pg)] : []
  if (queues) {
    pgFacts.push({ label: m().station.jobsAvailable, flap: queues.reduce((n, q) => n + q.available, 0) })
    pgFacts.push({ label: m().station.jobsRetrying, flap: queues.reduce((n, q) => n + q.retryable, 0) })
  }

  const providerRole = (service: ServiceStatus | undefined, provider: 'Twilio' | 'Resend'): { role: string; active: boolean | null } => {
    if (!service) return { role: notReported(), active: null }
    if (service.mode !== 'prod') return { role: m().station.notUsed, active: false }
    const allow = provider === 'Resend' && app?.environment === 'uat' ? m().station.allowlisted : ''
    return { role: `${m().station.calledInProd}${allow}`, active: true }
  }
  const twilio = providerRole(sms, 'Twilio')
  const resend = providerRole(email, 'Resend')

  const real = app?.llm.mode === 'anthropic'
  const claude: Station = {
    id: 'claude',
    title: 'Claude',
    external: false,
    pills: app ? [modePill(app.llm.mode)] : [{ prefix: m().station.mode, value: notReported(), cls: '' }],
    role: !app ? m().station.llmUnknown : real ? m().station.llmReal(app.llm.model) : m().station.llmDemo,
    facts: [],
    pausedUntil: null,
    active: null,
    llm: app ? (real ? 'real' : 'mock') : null,
    links: m().station.claudeLinks,
  }

  const station = (s: Partial<Station> & Pick<Station, 'id' | 'title' | 'role'>): Station => ({
    external: false,
    pills: [],
    facts: [],
    pausedUntil: null,
    active: null,
    llm: null,
    links: '',
    ...s,
  })

  return [
    station({
      id: 'web',
      title: 'web',
      pills: [{ prefix: '', value: m().station.youreHere, cls: 'dp-health--up' }],
      role: m().station.webRole,
      facts: app ? [{ label: m().station.version, text: app.version }] : [],
      links: m().station.webLinks,
    }),
    station({
      id: 'api',
      title: 'api',
      pills: [healthPill(api)],
      role: m().station.apiRole,
      facts: [{ label: m().station.mode, text: api?.mode || app?.environment || notReported() }],
      links: m().station.apiLinks,
    }),
    claude,
    station({
      id: 'crm',
      title: 'crm',
      pills: [healthPill(crm)],
      role: m().station.crmRole,
      facts: crm ? [{ label: m().station.mode, text: crm.mode || 'mock' }, latency(crm)] : [],
      links: m().station.crmLinks,
    }),
    station({
      id: 'postgres',
      title: 'postgres',
      pills: [healthPill(pg)],
      role: m().station.pgRole,
      facts: pgFacts,
      links: m().station.pgLinks,
    }),
    station({
      id: 'worker',
      title: 'worker',
      pills: [healthPill(worker)],
      role: m().station.workerRole,
      facts: worker ? [latency(worker)] : [],
      links: m().station.workerLinks,
    }),
    station({
      id: 'sms',
      title: 'sms-service',
      pills: [healthPill(sms), ...(sms?.mode ? [modePill(sms.mode)] : [])],
      role: sms?.mode === 'prod' ? m().station.smsRoleProd : m().station.smsRoleMock,
      facts: sendFacts(sms, pacer('sms'), status.pacer !== null, app?.pacing.sms_per_sec),
      pausedUntil: pacer('sms')?.paused ? (pacer('sms')?.paused_until ?? null) : null,
      links: m().station.smsLinks,
    }),
    station({
      id: 'email',
      title: 'email-service',
      pills: [healthPill(email), ...(email?.mode ? [modePill(email.mode)] : [])],
      role: email?.mode === 'prod' ? m().station.emailRoleProd : m().station.emailRoleMock,
      facts: sendFacts(email, pacer('email'), status.pacer !== null, app?.pacing.email_per_sec),
      pausedUntil: pacer('email')?.paused ? (pacer('email')?.paused_until ?? null) : null,
      links: m().station.emailLinks,
    }),
    station({ id: 'twilio', title: 'Twilio', external: true, role: twilio.role, active: twilio.active }),
    station({ id: 'resend', title: 'Resend', external: true, role: resend.role, active: resend.active }),
  ]
}

export interface EdgeFlags {
  /** A call this deployment does not make. */
  off: boolean
  /** One of its ends is a service that is down. */
  down: boolean
  /** The channel it carries is paused by a 429. */
  hot: boolean
}

/** How each flow of the diagram is drawn, from the services' health and modes and the pacer. */
export function edgeFlags(app: AppInfo | null, status: SystemStatus, ends: ReadonlyArray<{ id: string; from: NodeId; to: NodeId }>): Record<string, EdgeFlags> {
  const modeOf = (name: string) => status.services.find((s) => s.name === name)?.mode
  const downNodes = new Set<NodeId>()
  const nodeOfService: Record<string, NodeId> = { api: 'api', postgres: 'postgres', worker: 'worker', crm: 'crm', 'sms-service': 'sms', 'email-service': 'email' }
  for (const s of status.services) if (s.status === 'down' && nodeOfService[s.name]) downNodes.add(nodeOfService[s.name]!)
  const paused = (channel: 'sms' | 'email') => !!status.pacer?.find((p) => p.channel === channel)?.paused
  const off: Record<string, boolean> = {
    'sms-twilio': modeOf('sms-service') !== 'prod',
    'email-resend': modeOf('email-service') !== 'prod',
    // The call to Claude: a real one only when the real LLM is wired in.
    'api-claude': app?.llm.mode !== 'anthropic',
  }
  return Object.fromEntries(
    ends.map((e) => [
      e.id,
      {
        off: off[e.id] ?? false,
        down: downNodes.has(e.from) || downNodes.has(e.to),
        hot: (e.id === 'worker-sms' && paused('sms')) || (e.id === 'worker-email' && paused('email')),
      },
    ]),
  )
}

// --- the environment ---------------------------------------------------------------------------

export interface EnvironmentRow {
  key: 'demo' | 'uat' | 'prod'
  label: string
  start: string
  sms: { mode: 'mock' | 'prod'; provider: 'Twilio' }
  email: { mode: 'mock' | 'prod'; provider: 'Resend' }
  who: string
}

/** What each environment means. The page shows it; it cannot switch between them: the environment is fixed when the stack starts. */
export function environments(): readonly EnvironmentRow[] {
  const t = m().envs
  return [
    {
      key: 'demo',
      label: 'DEMO',
      start: t.demo.start,
      sms: { mode: 'mock', provider: 'Twilio' },
      email: { mode: 'mock', provider: 'Resend' },
      who: t.demo.who,
    },
    {
      key: 'uat',
      label: 'UAT',
      start: t.uat.start,
      sms: { mode: 'mock', provider: 'Twilio' },
      email: { mode: 'prod', provider: 'Resend' },
      who: t.uat.who,
    },
    {
      key: 'prod',
      label: 'prod',
      start: t.prod.start,
      sms: { mode: 'prod', provider: 'Twilio' },
      email: { mode: 'prod', provider: 'Resend' },
      who: t.prod.who,
    },
  ]
}

export function envCopy(env: Environment): { badge: string; note: string; title: string; text: string } {
  const t = m().envs
  return env === 'uat' ? { badge: 'UAT', ...t.uatCopy } : { badge: 'DEMO', ...t.demoCopy }
}

export function llmSentence(app: AppInfo): string {
  return app.llm.mode === 'anthropic' ? m().envs.llmReal : m().envs.llmDemo
}

const EXPECTED: Record<Environment, { 'sms-service': string; 'email-service': string }> = {
  demo: { 'sms-service': 'mock', 'email-service': 'mock' },
  uat: { 'sms-service': 'mock', 'email-service': 'prod' },
}

/**
 * Modes the services report that this environment should not have. A demo with a real email
 * service is the one mistake that could reach a person (F6), so the page says it out loud.
 */
export function modeMismatches(env: Environment, services: readonly ServiceStatus[]): string[] {
  const label = env === 'uat' ? 'UAT' : m().envs.demoName
  const out: string[] = []
  for (const name of ['sms-service', 'email-service'] as const) {
    const svc = services.find((s) => s.name === name)
    const expected = EXPECTED[env][name]
    if (svc && svc.mode && svc.mode !== expected) out.push(m().envs.mismatch(name, svc.mode, label, expected))
  }
  return out
}
