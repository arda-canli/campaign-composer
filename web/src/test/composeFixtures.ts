// Builders for the compose screen's tests: the events of a run as the backend sends them, the
// SSE bytes they travel as, and the saved campaign, funnel and sample the screen reads around it.
// Each takes the fields a test cares about and fills the rest with the spec's own example
// (the cart reminder for Istanbul), so a test says what matters and nothing else.
import type {
  AudienceEvent,
  Campaign,
  Check,
  ComposeEnd,
  ComposeEvent,
  DoneEvent,
  DraftEvent,
  ErrorEvent,
  Funnel,
  Issue,
  ProposalEvent,
  QuestionEvent,
  Rule,
  RunEvent,
  Sample,
  SampleCustomer,
  StepEvent,
  ValidationEvent,
} from '@/api'

export const CID = '0190e000-0000-7000-8000-0000000000c1'

export const CART_RULE: Rule = {
  conditions: [
    { type: 'attribute', field: 'city', op: 'in', values: ['İstanbul'] },
    { type: 'event', event: 'cart_add', op: 'occurred_within_days', days: 30, min_count: 1 },
    { type: 'event', event: 'purchase', op: 'not_occurred_within_days', days: 30, min_count: 1 },
  ],
}
export const CART_DESCRIPTION = 'city is İstanbul and added to cart in the last 30 days and no purchase in the last 30 days'
export const SMS = 'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.'
export const SUBJECT = '{{first_name}}, sepetin seni bekliyor: %30 indirim içeride'
export const BODY = 'Merhaba {{first_name}}, sepetine eklediğin ürünleri unutmadık. Bugün gece yarısına kadar SEPET30 koduyla %30 indirimli tamamlayabilirsin.'
export const BRIEF = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

/** The events, one builder each. Their order on a real stream is the order of a run: run, steps and audience, drafts, validation, proposal, done. */
export const ev = {
  run: (run_id = 'run-1'): RunEvent => ({ type: 'run', run_id }),
  step: (seq: number, tool: string, phase: StepEvent['phase'], over: Partial<StepEvent> = {}): StepEvent => ({
    type: 'step',
    turn: 1,
    seq,
    tool,
    phase,
    ms: phase === 'start' ? 0 : 200,
    summary: tool === 'propose_campaign' ? 'Propose campaign' : CART_DESCRIPTION,
    ...over,
  }),
  // both defaults to 900, not the lower bound sms + email - total (786), so a test can tell the
  // server's overlap from one a screen derived.
  audience: (total = 1284, sms = 1102, email = 968, over: Partial<AudienceEvent> = {}): AudienceEvent => ({
    type: 'audience',
    total,
    sms,
    email,
    both: 900,
    description: CART_DESCRIPTION,
    ...over,
  }),
  draft: (field: string, text: string): DraftEvent => ({ type: 'draft', field, text }),
  validation: (ok: boolean, repair: number, issues: Issue[] = []): ValidationEvent => ({ type: 'validation', ok, repair, issues }),
  proposal: (over: Partial<ProposalEvent> = {}): ProposalEvent => ({
    type: 'proposal',
    name: 'Sepet hatırlatma (İstanbul) · %30',
    rule: CART_RULE,
    description: CART_DESCRIPTION,
    audience_summary: "İstanbul'da son 30 günde sepete ekleyip almayan 1.284 kişi. Her iki kanal için izin kontrol edildi.",
    channels: ['sms', 'email'],
    language: 'tr',
    sms_body: SMS,
    email_subject: SUBJECT,
    email_body: BODY,
    alt_language: '',
    alt_sms_body: '',
    alt_email_subject: '',
    alt_email_body: '',
    count: { total: 1284, sms: 1102, email: 968, both: 900, max_first_name_len: { sms: 9, email: 9 }, non_gsm_names: { sms: 0, email: 0 }, languages: null },
    worst_case: { sms_body: 121, email_subject: 53 },
    sms: { encoding: 'UCS-2', units: 121, parts: 2, per_part: 70, non_gsm: ['ü', 'ı'] },
    warnings: [],
    version: 2,
    ...over,
  }),
  question: (text = 'Which city do you mean?'): QuestionEvent => ({ type: 'question', text }),
  error: (code: string, message: string): ErrorEvent => ({ type: 'error', code, message }),
  done: (end: ComposeEnd): DoneEvent => ({ type: 'done', end }),
}

/** The three steps of a run that counts, samples and proposes, with the audience after the count. */
export function happyRun(proposal: Partial<ProposalEvent> = {}): ComposeEvent[] {
  return [
    ev.run(),
    ev.step(1, 'count_audience', 'start', { summary: CART_DESCRIPTION }),
    ev.step(1, 'count_audience', 'done', { ms: 180 }),
    ev.audience(),
    ev.step(2, 'sample_audience', 'start'),
    ev.step(2, 'sample_audience', 'done', { ms: 60 }),
    ev.step(3, 'propose_campaign', 'start'),
    ev.draft('sms_body', 'Selam {{first_name}}, sepetindeki'),
    ev.draft('sms_body', SMS),
    ev.draft('email_subject', SUBJECT),
    ev.draft('email_body', BODY),
    ev.step(3, 'propose_campaign', 'done', { ms: 640 }),
    ev.validation(true, 0),
    ev.proposal(proposal),
    ev.done('proposed'),
  ]
}

// ---------------------------------------------------------------- the wire

/** One SSE frame, as internal/composer/runner/stream.go writes it: the event name on its own line and the JSON without it. */
export function frame(event: ComposeEvent): string {
  const { type, ...data } = event
  return `event: ${type}\ndata: ${JSON.stringify(data)}\n\n`
}

export const wire = (events: ComposeEvent[]): string => events.map(frame).join('')

// ---------------------------------------------------------------- what the screen reads around a run

export function campaignOf(over: Partial<Campaign> = {}): Campaign {
  return {
    id: CID,
    name: 'Son 30 günde sepetine ürün ekleyip…',
    brief: BRIEF,
    status: 'draft',
    version: 1,
    rule: null,
    rule_description: '',
    sms_body: '',
    email_subject: '',
    email_body: '',
    language: null,
    alt_copy: null,
    channels: [],
    audience: null,
    scheduled_audience: null,
    composing: false,
    pending_question: null,
    approved_by: null,
    approved_at: null,
    send_at: null,
    materialized_at: null,
    completed_at: null,
    failure_reason: null,
    created_at: '2026-11-27T09:00:00Z',
    updated_at: '2026-11-27T09:00:00Z',
    counts: { sms: zeros(), email: zeros() },
    ...over,
  }
}
const zeros = () => ({ queued: 0, sending: 0, accepted: 0, delivered: 0, undelivered: 0, failed: 0, skipped: 0 })

/** A campaign with Claude's proposal saved on it, as a reload finds it. */
export function savedCampaign(over: Partial<Campaign> = {}): Campaign {
  return campaignOf({
    name: 'Sepet hatırlatma (İstanbul) · %30',
    version: 2,
    rule: CART_RULE,
    rule_description: CART_DESCRIPTION,
    sms_body: SMS,
    email_subject: SUBJECT,
    email_body: BODY,
    channels: ['sms', 'email'],
    audience: { total: 1284, sms: 1102, email: 968, both: 900, max_first_name_len: { sms: 9, email: 9 }, non_gsm_names: { sms: 0, email: 0 }, languages: null },
    ...over,
  })
}

export function checkOf(over: Partial<Check> = {}): Check {
  return {
    ok: true,
    issues: [],
    warnings: [],
    audience: { total: 1284, sms: 1102, email: 968, both: 900, max_first_name_len: { sms: 9, email: 9 }, non_gsm_names: { sms: 0, email: 0 }, languages: null },
    rule_description: CART_DESCRIPTION,
    worst_case: { sms_body: 121, email_subject: 53 },
    sms: { encoding: 'UCS-2', parts: 2, chars: 121 },
    ...over,
  }
}

/** Customers 5,000; the audience after each condition 5,000 -> 1,685 -> 1,420 -> 1,284, so the city is the narrowest. */
export function funnelOf(over: Partial<Funnel> = {}): Funnel {
  return {
    rule_version: 2,
    customers: 5000,
    steps: [
      { label: 'All customers', total: 5000, sms: null, email: null, both: null },
      { label: 'City is İstanbul', total: 1685, sms: 1400, email: 1250, both: 1080 },
      { label: 'Added to cart in the last 30 days', total: 1420, sms: 1200, email: 1050, both: 960 },
      { label: 'No purchase in the last 30 days', total: 1284, sms: 1102, email: 968, both: 900 },
    ],
    without: [
      { index: 0, label: 'City is İstanbul', total: 3456, sms: 3000, email: 2700 },
      { index: 1, label: 'Added to cart in the last 30 days', total: 1500, sms: 1300, email: 1100 },
      { index: 2, label: 'No purchase in the last 30 days', total: 1420, sms: 1200, email: 1050 },
    ],
    narrowest: 0,
    ...over,
  }
}

export const customer = (over: Partial<SampleCustomer> = {}): SampleCustomer => ({
  first_name: 'Elif',
  last_initial: 'K',
  city: 'İstanbul',
  district: 'Kadıköy',
  sms_consent: true,
  email_consent: true,
  email: 'e***@example.com',
  phone: '+90555*****67',
  language: null,
  rendered: {},
  ...over,
})

export function sampleOf(customers: SampleCustomer[] = [customer(), customer({ first_name: 'Mert', last_initial: 'A', district: 'Beşiktaş', email_consent: false })]): Sample {
  return { rule_version: 2, customers }
}
