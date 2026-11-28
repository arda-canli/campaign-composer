// The timed half of the story, as pure functions of seconds since a cue fired: what a receipt
// tape has printed (and the characters its counter has reached), and where the send run is
// (the belts' counts, the clock, the outcome, the log). The scroll mapping (story.ts) decides when a
// cue fires; the components that animate (DpTape, DpConveyor) run on the frame clock from that
// moment, and the counters beside them read these functions at the same elapsed time, so a counter
// is exact at every frame instead of chasing an animation it cannot see into.
import { renderTemplate, wrapWords } from '@/components/ds/template'
import { conveyorTimeline } from '@/motion'
import { EXAMPLE, type LogLine } from './example'
import { m } from './messages'

// ---------------------------------------------------------------- receipt tapes

export interface TapeLine {
  kind: 'head' | 'label' | 'row' | 'cut'
  /** What the row says (a template: variables are still tokens). */
  text: string
  /** Characters it counts for, after personalisation; 0 for a row that has no limit. */
  chars: number
}

export interface TapePlan {
  lines: TapeLine[]
  /** Characters counted once line i is printed (motion.tape's rule: a counted line adds its characters, plus one for the soft wrap between two). */
  cum: number[]
}

/** The tape's width in characters: the mock's wrap, and DpTape's default. */
const COLS = 30

const length = (s: string): number => Array.from(s).length

function plan(lines: TapeLine[]): TapePlan {
  let acc = 0
  let counted = 0
  const cum = lines.map((l) => {
    if (l.chars > 0) {
      acc += l.chars + (counted ? 1 : 0)
      counted++
    }
    return acc
  })
  return { lines, cum }
}

const vars = { first_name: EXAMPLE.copy.name }

function rows(text: string, counted: boolean): TapeLine[] {
  return wrapWords(text, COLS).map((row) => ({ kind: 'row', text: row, chars: counted ? length(renderTemplate(row, vars)) : 0 }))
}

/** The text of the email paper: the subject, a blank row, then the body (its paragraphs on consecutive rows, as the mock sets it). */
export const EMAIL_PAPER = EXAMPLE.copy.subject + '\n\n' + EXAMPLE.copy.body.replace(/\n\n/g, '\n')

// The English captions; the page asks for the language's own through these three.
export const SMS_HEAD = 'SMS · tape 01 · TR'
export const EMAIL_HEAD = 'Email · tape 02 · TR'
export const EMAIL_LABEL = 'Subject'
export const smsHead = (): string => m().copy.smsHead
export const emailHead = (): string => m().copy.emailHead
export const emailLabel = (): string => m().copy.emailLabel

/** The SMS paper as DpTape prints it: the head, the SMS wrapped at 30, and the cut. Every row counts. */
export function smsTape(): TapePlan {
  return plan([{ kind: 'head', text: smsHead(), chars: 0 }, ...rows(EXAMPLE.copy.sms, true), { kind: 'cut', text: 'cut', chars: 0 }])
}

/** The email paper: only the subject's rows count (the body has no limit). */
export function emailTape(): TapePlan {
  const subjectRows = wrapWords(EXAMPLE.copy.subject, COLS).length
  const all = rows(EMAIL_PAPER, true)
  const lines = all.map((l, i) => (i < subjectRows ? l : { ...l, chars: 0 }))
  return plan([{ kind: 'head', text: emailHead(), chars: 0 }, { kind: 'label', text: emailLabel(), chars: 0 }, ...lines, { kind: 'cut', text: 'cut', chars: 0 }])
}

/** Lines printed and characters counted `t` seconds after the print began: line one at once, each next one `perLine` later. */
export function tapeAt(p: TapePlan, perLine: number, t: number): { lines: number; chars: number } {
  if (!(t >= 0) || p.lines.length === 0) return { lines: 0, chars: 0 }
  const lines = perLine > 0 ? Math.min(p.lines.length, Math.floor(t / perLine) + 1) : p.lines.length
  return { lines, chars: p.cum[lines - 1] ?? 0 }
}

// ---------------------------------------------------------------- the send run

export interface SendState {
  /** Seconds since the run started. */
  t: number
  sms: { sent: number; paused: boolean; done: boolean }
  email: { sent: number; done: boolean }
  /** Messages still waiting, both channels. */
  queue: number
  /** The send clock, HH:MM:SS. */
  clock: string
  /** SMS outcome so far. */
  tally: { delivered: number; undelivered: number; failed: number; retried: number; duplicates: number }
  tags: { tooMany: boolean; unavailable: boolean }
  rate: { sms: BeltRate; email: BeltRate }
  /** Newest first. */
  log: LogLine[]
  done: boolean
}

export interface BeltRate {
  text: string
  kind: 'queued' | 'sending' | 'failed' | 'delivered'
}

const { audience: aud, run, tally: final } = EXAMPLE
const SMS = conveyorTimeline({ total: aud.sms, rate: EXAMPLE.rate, pauseAt: run.pauseAt, pauseFor: run.pauseFor })
const EMAIL = conveyorTimeline({ total: aud.email, rate: EXAMPLE.rate, pauseAt: null, pauseFor: 0 })

/** Seconds the whole run takes: the SMS channel's sends plus the 429's hold. */
export const SEND_SECONDS = SMS.duration

// When the email channel's 503 happens (the mock's example: the third second).
const EMAIL_RETRY_AT = 3
// The log's entries, newest first, and the second each appears (the approval is there from the start).
const LOG_AT = [run.pauseAt + run.pauseFor, run.pauseAt, EMAIL_RETRY_AT, Number.NEGATIVE_INFINITY]
// Delivery reports trail the sends: the first 4% of the SMS have no report yet.
const REPORT_LAG = 0.04

// 100 * (t - 1) is 999.9999999999999 where it means 1000: a count floors with a little slack, or a
// second would sometimes hold 101 sends and sometimes 99.
const whole = (n: number): number => Math.floor(n + 1e-6)

const pad2 = (n: number): string => (n < 10 ? '0' + n : String(n))

function clockAt(seconds: number): string {
  const [h, m, s] = run.startedAt.split(':').map(Number) as [number, number, number]
  const total = h * 3600 + m * 60 + s + seconds
  return `${pad2(Math.floor(total / 3600) % 24)}:${pad2(Math.floor(total / 60) % 60)}:${pad2(total % 60)}`
}

/** Retries so far: a trickle of 5xx, a burst with the 429, then the tail, ending at the example's total. */
function retriedAt(t: number): number {
  const { pauseAt, pauseFor } = run
  const n = t < pauseAt ? Math.floor(t * 1.6) : t < pauseAt + pauseFor ? 8 + Math.floor((t - pauseAt) * 20) : 28 + Math.floor((t - pauseAt - pauseFor) * 1.5)
  return Math.min(final.retried, n)
}

/** The example's log lines that `pick` chooses, worded in the language of the moment. */
const logAt = (pick: (i: number) => boolean): LogLine[] => EXAMPLE.run.log.flatMap((l, i) => (pick(i) ? [{ ...l, text: m().log(i) }] : []))

/** The run before its first second: everything queued, nothing said yet. */
export function idleSend(): SendState {
  return {
    t: 0,
    sms: { sent: 0, paused: false, done: false },
    email: { sent: 0, done: false },
    queue: EXAMPLE.messages,
    clock: run.startedAt,
    tally: { delivered: 0, undelivered: 0, failed: 0, retried: 0, duplicates: 0 },
    tags: { tooMany: false, unavailable: false },
    rate: { sms: { text: m().belt.queued, kind: 'queued' }, email: { text: m().belt.queued, kind: 'queued' } },
    log: logAt((i) => LOG_AT[i] === Number.NEGATIVE_INFINITY),
    done: false,
  }
}

/** The run `t` seconds after it started, from the same clock as the conveyor's. */
export function sendAt(seconds: number): SendState {
  const t = Math.max(0, seconds)
  const done = t >= SEND_SECONDS
  const smsDone = done
  const emailDone = t >= EMAIL.duration
  const smsSent = smsDone ? aud.sms : whole(SMS.sentAt(t))
  const emailSent = emailDone ? aud.email : whole(EMAIL.sentAt(t))
  const paused = !done && SMS.pausedAt(t)
  const f = smsSent / aud.sms
  const tally = done
    ? { ...final }
    : {
        delivered: Math.round((final.delivered * Math.max(0, f - REPORT_LAG)) / (1 - REPORT_LAG)),
        undelivered: Math.round(final.undelivered * f),
        failed: Math.round(final.failed * f),
        retried: retriedAt(t),
        duplicates: 0,
      }
  const sms: BeltRate = smsDone ? { text: m().belt.done, kind: 'delivered' } : paused ? { text: m().belt.paused, kind: 'failed' } : { text: `${EXAMPLE.rate}/s`, kind: 'sending' }
  const email: BeltRate = emailDone ? { text: m().belt.done, kind: 'delivered' } : { text: `${EXAMPLE.rate}/s`, kind: 'sending' }
  return {
    t,
    sms: { sent: smsSent, paused, done: smsDone },
    email: { sent: emailSent, done: emailDone },
    queue: aud.sms - smsSent + (aud.email - emailSent),
    clock: clockAt(Math.min(Math.floor(SEND_SECONDS), Math.floor(t))),
    tally,
    tags: { tooMany: t >= run.pauseAt, unavailable: t >= EMAIL_RETRY_AT },
    rate: { sms, email },
    log: logAt((i) => t >= LOG_AT[i]!),
    done,
  }
}
