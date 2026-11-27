// Scripted streams for the dev gallery (FE2c row 6): a compose run and a live send, as a server
// could send them, played at the stream-driven components on the frame clock. The components know
// nothing about a script; they are given what a store would give them, so the gallery shows them
// the way a screen will use them. Dev only: this is imported by the gallery and by nothing else.
import type { AudienceEvent, DoneEvent, DraftEvent, StepEvent, ValidationEvent } from '@/api/types'
import type { SlipRow } from '@/motion'
import { cancelFrame, frame, now } from '@/motion/job'

export interface Timed<E> {
  /** Milliseconds after the start. */
  at: number
  event: E
}

/**
 * Plays timed events on the frame clock (the injected one in tests, requestAnimationFrame in the
 * browser), each once and never early. Whatever is due when it starts fires at once.
 */
export class ScriptPlayer<E> {
  running = false
  private raf = 0
  private next = 0
  private t0 = 0

  constructor(
    private readonly script: ReadonlyArray<Timed<E>>,
    private readonly onEvent: (event: E) => void,
    private readonly onEnd: () => void = () => {},
  ) {}

  /** Plays from the beginning, whatever was playing. */
  start(): void {
    this.stop()
    this.running = true
    this.next = 0
    this.t0 = now()
    this.pump()
  }

  /** Cancels the frame at once; nothing more is fired or said. */
  stop(): void {
    if (this.raf) cancelFrame(this.raf)
    this.raf = 0
    this.running = false
  }

  private readonly pump = (): void => {
    this.raf = 0
    const t = now() - this.t0
    while (this.running && this.next < this.script.length && this.script[this.next]!.at <= t) this.onEvent(this.script[this.next++]!.event)
    if (!this.running) return
    if (this.next < this.script.length) this.raf = frame(this.pump)
    else {
      this.running = false
      this.onEnd()
    }
  }
}

// ---------------------------------------------------------------- compose

export type ComposeScriptEvent = StepEvent | AudienceEvent | DraftEvent | ValidationEvent | DoneEvent

export interface DraftField {
  text: string
  final: boolean
}

/**
 * What the compose screen's store will hold for the four components: the slip's rows, the audience
 * and the three fields of the proposal. A reducer of the same events, as small as the gallery needs.
 */
export interface ComposeView {
  rows: SlipRow[]
  audience: { total: number; sms: number; email: number; both: number }
  smsBody: DraftField
  emailSubject: DraftField
  emailBody: DraftField
  repairs: number
}

export function newComposeView(): ComposeView {
  return {
    rows: [],
    audience: { total: 0, sms: 0, email: 0, both: 0 },
    smsBody: { text: '', final: false },
    emailSubject: { text: '', final: false },
    emailBody: { text: '', final: false },
    repairs: 0,
  }
}

export function applyComposeEvent(view: ComposeView, event: ComposeScriptEvent): void {
  switch (event.type) {
    case 'step': {
      const key = `${event.turn}:${event.tool}`
      const row = view.rows.find((r) => r.key === key)
      if (event.phase === 'start') {
        if (!row) view.rows.push({ key, tool: event.tool, label: event.summary, state: 'running' })
        return
      }
      const settled: SlipRow = {
        key,
        tool: event.tool,
        label: event.summary,
        state: event.phase === 'error' ? 'error' : 'done',
        ms: event.ms,
        // The compose store stamps the proposal "valid" once the validator passed it.
        ...(event.tool === 'propose_campaign' && event.phase === 'done' && { stamp: 'valid' }),
      }
      if (row) Object.assign(row, settled)
      else view.rows.push(settled)
      return
    }
    case 'audience':
      view.audience = { total: event.total, sms: event.sms, email: event.email, both: event.both }
      return
    case 'draft': {
      const field = event.field === 'sms_body' ? view.smsBody : event.field === 'email_subject' ? view.emailSubject : event.field === 'email_body' ? view.emailBody : null
      if (field) {
        field.text = event.text
        field.final = false
      }
      return
    }
    case 'validation':
      view.repairs = event.repair
      return
    case 'done':
      view.smsBody.final = view.emailSubject.final = view.emailBody.final = true
  }
}

const FIRST_SMS = 'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, indirim gece yarısı bitiyor; hemen sepetine dön, alışverişini tamamla ve bu fırsatı değerlendir!'
const SMS = 'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.'
const SUBJECT = '{{first_name}}, sepetin seni bekliyor: %30 indirim içeride'
const BODY = 'Merhaba {{first_name}},\n\nsepetine eklediğin ürünleri unutmadık. Bugün gece yarısına kadar SEPET30 koduyla %30 indirimli tamamlayabilirsin.\n\nKeyifli alışverişler!'

interface TypedOptions {
  every?: number
  sizes?: readonly number[]
  /** After this many characters the stream goes quiet for `stall` ms and then sends `burst` at once. */
  stallAfter?: number
  stall?: number
  burst?: number
}

/** `draft` events for one field, each the whole value so far, in uneven chunks like a model's tokens. */
function typed(field: string, text: string, from: number, o: TypedOptions = {}): { events: Array<Timed<DraftEvent>>; end: number } {
  const chars = Array.from(text)
  const sizes = o.sizes ?? [6, 9, 12, 7, 10]
  const events: Array<Timed<DraftEvent>> = []
  let at = from
  let shown = 0
  let k = 0
  let stalled = false
  while (shown < chars.length) {
    let n = sizes[k++ % sizes.length]!
    if (o.stall && !stalled && shown >= (o.stallAfter ?? 0)) {
      at += o.stall
      n = o.burst ?? n
      stalled = true
    }
    shown = Math.min(chars.length, shown + n)
    events.push({ at, event: { type: 'draft', field, text: chars.slice(0, shown).join('') } })
    at += o.every ?? 70
  }
  return { events, end: at }
}

function buildComposeScript(): Array<Timed<ComposeScriptEvent>> {
  // A call's start and its end share a seq, as on the real stream.
  let seq = 0
  const step = (at: number, tool: string, phase: StepEvent['phase'], ms: number, summary: string): Timed<StepEvent> => {
    if (phase === 'start') seq++
    return { at, event: { type: 'step', turn: 1, seq, tool, phase, ms, summary } }
  }
  const first = typed('sms_body', FIRST_SMS, 2150)
  // The validator measures the first SMS against the longest name and sends it back; Claude writes the field again.
  const validation: Timed<ValidationEvent> = {
    at: first.end + 150,
    event: { type: 'validation', ok: false, repair: 1, issues: [{ field: 'sms_body', code: 'sms_too_long', message: 'The SMS is 197 characters for Gülşahnur (limit 160).' }] },
  }
  const repaired = typed('sms_body', SMS, validation.at + 200)
  const subject = typed('email_subject', SUBJECT, repaired.end + 150)
  const body = typed('email_body', BODY, subject.end + 100, { stallAfter: 60, stall: 700, burst: 40 })
  const done = body.end + 150
  return [
    step(0, 'get_schema', 'start', 0, 'Reading the audience schema'),
    step(400, 'get_schema', 'done', 300, 'Read the audience schema'),
    step(700, 'count_audience', 'start', 0, 'Counting the audience'),
    step(1000, 'count_audience', 'done', 200, 'Count audience: 1,284'),
    { at: 1000, event: { type: 'audience', total: 1284, sms: 1102, email: 968, both: 786, description: 'city = İstanbul, cart_add in the last 30 days, no purchase' } },
    step(1400, 'sample_customers', 'start', 0, 'Sampling customers'),
    step(1700, 'sample_customers', 'done', 200, 'Sample 5 customers'),
    step(2000, 'propose_campaign', 'start', 0, 'Writing the proposal'),
    ...first.events,
    validation,
    ...repaired.events,
    ...subject.events,
    ...body.events,
    step(done, 'propose_campaign', 'done', done - 2000, 'Propose campaign'),
    { at: done + 100, event: { type: 'done', end: 'proposed' } },
  ]
}

export const COMPOSE_SCRIPT: Array<Timed<ComposeScriptEvent>> = buildComposeScript()

// ---------------------------------------------------------------- live

export interface LiveEvent {
  channel: 'sms' | 'email'
  /** Handled so far, as the live snapshot's counts add up for the channel. */
  sent: number
  paused?: boolean
  done?: boolean
}

export interface LiveView {
  sms: { sent: number; paused: boolean; done: boolean }
  email: { sent: number; paused: boolean; done: boolean }
}

export const LIVE_TOTALS = { sms: 1102, email: 968 } as const

export function newLiveView(): LiveView {
  return { sms: { sent: 0, paused: false, done: false }, email: { sent: 0, paused: false, done: false } }
}

export function applyLiveEvent(view: LiveView, event: LiveEvent): void {
  view[event.channel] = { sent: event.sent, paused: !!event.paused, done: !!event.done }
}

// Snapshots every 250 ms to 2 s, as the hub sends them. SMS: gaps that shrink from 1 s to 250 ms, a
// 429 pause, a silence of 1.5 s, then sends that were in flight landing together. Email: a 2 s
// silence in the middle of a steady run.
const SMS_SNAPSHOTS: ReadonlyArray<readonly [number, number, Partial<LiveEvent>?]> = [
  [500, 45],
  [1500, 135],
  [2500, 225],
  [3250, 292],
  [3750, 337],
  [4000, 360],
  [4250, 382],
  [4500, 405],
  [4750, 427, { paused: true }],
  [5250, 440, { paused: true }],
  [6750, 440],
  [7000, 640],
  [7250, 735],
  [7500, 825],
  [7750, 915],
  [8000, 1005],
  [8250, 1085],
  [8500, 1102],
  [8750, 1102, { done: true }],
]
const EMAIL_SNAPSHOTS: ReadonlyArray<readonly [number, number, Partial<LiveEvent>?]> = [
  [500, 40],
  [1000, 85],
  [1500, 130],
  [3500, 310],
  [3750, 332],
  [4000, 355],
  [4250, 377],
  [4500, 400],
  [5000, 445],
  [5500, 490],
  [6000, 535],
  [6500, 580],
  [7000, 625],
  [7500, 670],
  [8000, 715],
  [8500, 760],
  [9000, 805],
  [9500, 850],
  [10_000, 895],
  [10_500, 940],
  [11_000, 968],
  [11_250, 968, { done: true }],
]

export const LIVE_SCRIPT: Array<Timed<LiveEvent>> = [
  ...SMS_SNAPSHOTS.map(([at, sent, more]): Timed<LiveEvent> => ({ at, event: { channel: 'sms', sent, ...more } })),
  ...EMAIL_SNAPSHOTS.map(([at, sent, more]): Timed<LiveEvent> => ({ at, event: { channel: 'email', sent, ...more } })),
].sort((a, b) => a.at - b.at)
