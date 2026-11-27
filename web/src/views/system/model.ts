// What the System screen says, derived from what /v1/app and /v1/system gave. Nothing here is
// invented: a station shows a fact only when the API carried it, and says "not reported" when
// the API could not.
import type { AppInfo, Environment, PacerState, ServiceStatus, SystemStatus } from '@/api'
import type { NodeId } from './edges'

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

const NOT_REPORTED = 'not reported'

const healthPill = (svc: ServiceStatus | undefined): Pill => {
  if (!svc) return { prefix: 'health', value: NOT_REPORTED, cls: '' }
  return svc.status === 'up' ? { prefix: 'health', value: 'up', cls: 'dp-health--up' } : { prefix: 'health', value: 'down', cls: 'dp-health--down' }
}

const modePill = (mode: string): Pill => ({ prefix: 'mode', value: mode, cls: mode === 'prod' ? 'dp-health--prod' : mode === 'mock' ? 'dp-health--mock' : '' })

const latency = (svc: ServiceStatus): Fact => ({ label: 'latency', text: `${svc.latency_ms} ms` })

const rate = (n: number): Pick<Fact, 'flap' | 'text' | 'suffix'> => (Number.isInteger(n) ? { flap: n, suffix: '/s' } : { text: `${n}/s` })

function sendFacts(svc: ServiceStatus | undefined, pacer: PacerState | undefined, pacerKnown: boolean, cap: number | undefined): Fact[] {
  const facts: Fact[] = svc ? [latency(svc)] : []
  if (!pacerKnown || !pacer) {
    // The pacer's rows could not be read: say so rather than leave a gap that looks like zero.
    facts.push({ label: 'target rate', text: NOT_REPORTED })
    return facts
  }
  facts.push({ label: 'target rate', ...rate(pacer.target_per_sec) })
  if (cap !== undefined) facts.push({ label: 'cap', text: `${cap}/s` })
  facts.push({ label: 'booked ahead', text: `${pacer.reserved_ahead_ms} ms` })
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
    pgFacts.push({ label: 'jobs available', flap: queues.reduce((n, q) => n + q.available, 0) })
    pgFacts.push({ label: 'jobs retrying', flap: queues.reduce((n, q) => n + q.retryable, 0) })
  }

  const providerRole = (service: ServiceStatus | undefined, provider: 'Twilio' | 'Resend'): { role: string; active: boolean | null } => {
    if (!service) return { role: NOT_REPORTED, active: null }
    if (service.mode !== 'prod') return { role: 'not used: mock mode', active: false }
    const allow = provider === 'Resend' && app?.environment === 'uat' ? ' Allowlisted inbox only.' : ''
    return { role: `Called in prod mode.${allow}`, active: true }
  }
  const twilio = providerRole(sms, 'Twilio')
  const resend = providerRole(email, 'Resend')

  const real = app?.llm.mode === 'anthropic'
  const claude: Station = {
    id: 'claude',
    title: 'Claude',
    external: false,
    pills: app ? [modePill(app.llm.mode)] : [{ prefix: 'mode', value: NOT_REPORTED, cls: '' }],
    role: !app ? 'The LLM mode was not reported.' : real ? `Messages API · ${app.llm.model}, the only call that leaves the machine.` : 'Demo LLM (scripted); nothing leaves the machine',
    facts: [],
    pausedUntil: null,
    active: null,
    llm: app ? (real ? 'real' : 'mock') : null,
    links: 'Called by api only. Never touches data directly: it asks for tools, api runs them.',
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
      pills: [{ prefix: '', value: "you're here", cls: 'dp-health--up' }],
      role: 'Vue 3 app, served by nginx. Live status arrives over SSE.',
      facts: app ? [{ label: 'version', text: app.version }] : [],
      links: 'Talks to api only; receives live updates over SSE.',
    }),
    station({
      id: 'api',
      title: 'api',
      pills: [healthPill(api)],
      role: "Campaigns, Claude's tool loop, approval, and the door for delivery reports.",
      facts: [{ label: 'mode', text: api?.mode || app?.environment || NOT_REPORTED }],
      links: "Calls Claude (Messages API, tool use), crm (count, sample, find) and postgres (message rows and their jobs in one transaction). Receives HMAC-signed delivery reports from both services.",
    }),
    claude,
    station({
      id: 'crm',
      title: 'crm',
      pills: [healthPill(crm)],
      role: 'Customers, events and consent, in its own database. Called like an outside system.',
      facts: crm ? [{ label: 'mode', text: crm.mode || 'mock' }, latency(crm)] : [],
      links: 'Called by api (audience tools) and worker (consent right before sending).',
    }),
    station({
      id: 'postgres',
      title: 'postgres',
      pills: [healthPill(pg)],
      role: 'Three databases, one per owner: campaign (with the River queue), crm, messaging.',
      facts: pgFacts,
      links: 'api writes message rows and jobs together; worker claims jobs from River.',
    }),
    station({
      id: 'worker',
      title: 'worker',
      pills: [healthPill(worker)],
      role: 'Paces each channel, re-checks consent, retries with backoff, pauses a channel on 429.',
      facts: worker ? [latency(worker)] : [],
      links: 'Claims jobs from postgres, asks crm about consent, sends to sms-service and email-service with a bearer token and an Idempotency-Key.',
    }),
    station({
      id: 'sms',
      title: 'sms-service',
      pills: [healthPill(sms), ...(sms?.mode ? [modePill(sms.mode)] : [])],
      role: sms?.mode === 'prod' ? 'Sends through Twilio and verifies its signed webhooks. Same contract as mock.' : 'Imitates Twilio: latency, 5xx, 429 with Retry-After, delivery reports.',
      facts: sendFacts(sms, pacer('sms'), status.pacer !== null, app?.pacing.sms_per_sec),
      pausedUntil: pacer('sms')?.paused ? (pacer('sms')?.paused_until ?? null) : null,
      links: 'Called by worker. Sends signed delivery reports to api. In prod mode it calls Twilio.',
    }),
    station({
      id: 'email',
      title: 'email-service',
      pills: [healthPill(email), ...(email?.mode ? [modePill(email.mode)] : [])],
      role: email?.mode === 'prod' ? 'Sends through Resend. Polls status and forwards it as signed callbacks.' : 'Imitates Resend: latency, 5xx, 429, bounces, a real Idempotency-Key.',
      facts: sendFacts(email, pacer('email'), status.pacer !== null, app?.pacing.email_per_sec),
      pausedUntil: pacer('email')?.paused ? (pacer('email')?.paused_until ?? null) : null,
      links: 'Called by worker. Sends signed delivery reports to api. In prod mode it calls Resend.',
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
export const ENVIRONMENTS: readonly EnvironmentRow[] = [
  {
    key: 'demo',
    label: 'DEMO',
    start: 'docker compose up',
    sms: { mode: 'mock', provider: 'Twilio' },
    email: { mode: 'mock', provider: 'Resend' },
    who: 'Nobody. Only Claude is called, or nothing at all with the mock LLM.',
  },
  {
    key: 'uat',
    label: 'UAT',
    start: 'the UAT compose file (not in this build yet)',
    sms: { mode: 'mock', provider: 'Twilio' },
    email: { mode: 'prod', provider: 'Resend' },
    who: 'Only allowlisted inboxes. Without a domain, Resend delivers to the account owner alone.',
  },
  {
    key: 'prod',
    label: 'prod',
    start: 'not set up',
    sms: { mode: 'prod', provider: 'Twilio' },
    email: { mode: 'prod', provider: 'Resend' },
    who: 'Consenting customers. Needs a sending domain and a registered SMS sender ID; not built for the project.',
  },
]

export const ENV_COPY: Record<Environment, { badge: string; note: string; title: string; text: string }> = {
  demo: {
    badge: 'DEMO',
    note: 'providers mocked · nothing reaches a real person',
    title: 'Everything mocked. Nothing reaches a person.',
    text: 'Both services run in mock mode. They log each send, answer the way Twilio and Resend would (latency, 5xx, 429 with Retry-After) and report delivery back with signed callbacks. Seed contacts use example.com and fake numbers.',
  },
  uat: {
    badge: 'UAT',
    note: 'real email to the allowlisted inbox · SMS mocked',
    title: 'Real email, to one allowlisted inbox.',
    text: "email-service switches to prod and sends through Resend. With no domain, Resend only delivers to the account owner, and the service itself refuses any recipient that isn't on its allowlist. SMS stays mock. The app does not change: same contract, same retries, same keys.",
  },
}

export function llmSentence(app: AppInfo): string {
  return app.llm.mode === 'anthropic'
    ? 'Claude drafts the proposals through the Messages API: only the calls to Claude leave the machine.'
    : 'The mock LLM drafts the proposals (D-010), so no call leaves the machine; validation, sending and tracking are unchanged.'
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
  const label = env === 'uat' ? 'UAT' : 'demo'
  const out: string[] = []
  for (const name of ['sms-service', 'email-service'] as const) {
    const svc = services.find((s) => s.name === name)
    const expected = EXPECTED[env][name]
    if (svc && svc.mode && svc.mode !== expected) out.push(`${name} is in ${svc.mode} mode, but a ${label} stack runs it in ${expected} mode. Check before you send anything.`)
  }
  return out
}
