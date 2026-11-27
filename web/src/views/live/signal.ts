import type { CampaignStatus, Channel, ChannelPacing, Counts } from '@/api'
import { clockTime, clockTimeMs } from '@/utils/time'

/** What the press is doing, in words: a bold lead and the rest of the sentence. */
export interface Signal {
  phase: 'ready' | 'sending' | 'paused' | 'done' | 'failed'
  lead: string
  rest: string
}

export interface SignalInput {
  status: CampaignStatus
  counts: Counts | null
  pacing: Partial<Record<Channel, ChannelPacing>> | null
  /** The channels the campaign sends on. */
  channels: readonly Channel[]
  /** The per-channel gate of /v1/app; null until the app has answered. */
  gates: Record<Channel, number> | null
  /** When the run ended, for a finished one. */
  finishedAt: string | null
}

const CONSENT = 'Consent is re-checked right before each send.'

// A channel's name opens a sentence ("Email keeps going") or sits inside one ("the whole email channel").
const name = (c: Channel, opening: boolean) => (c === 'sms' ? 'SMS' : opening ? 'Email' : 'email')

/** The line above the numbers (F4 F5 S1): worked out from the status, the counts and the throttle, nothing else. */
export function signalOf(input: SignalInput): Signal {
  const { status, counts, pacing, channels } = input
  if (status === 'failed') return { phase: 'failed', lead: 'The press stopped.', rest: 'Nothing more was sent.' }
  if (status === 'completed') {
    return { phase: 'done', lead: `Finished at ${input.finishedAt ? clockTime(input.finishedAt) : 'the end'}.`, rest: 'Every message has one final state.' }
  }
  if (status === 'approving') {
    return { phase: 'ready', lead: 'Approved.', rest: 'The messages are being queued; the press starts as soon as they are.' }
  }

  const waiting = (c: Channel) => (counts ? counts[c].queued + counts[c].sending : 0)
  const jammed = channels.filter((c) => pacing?.[c]?.paused === true)
  if (jammed.length > 0) {
    const lead = `${jammed.map((c, i) => name(c, i === 0)).join(' and ')} paused · the provider asked us to slow down (429).`
    if (jammed.length > 1) return { phase: 'paused', lead, rest: 'Both channels wait.' }
    const [c] = jammed as [Channel]
    const until = pacing?.[c]?.paused_until
    const others = channels.filter((o) => o !== c && waiting(o) > 0)
    const goes = others.length > 0 ? ` ${name(others[0]!, true)} keeps going.` : ''
    return { phase: 'paused', lead, rest: `The whole ${name(c, false)} channel waits${until ? ` until ${clockTimeMs(until)}` : ''}.${goes}` }
  }

  const accepted = counts ? channels.reduce((n, c) => n + counts[c].accepted, 0) : 0
  if (counts && accepted > 0 && channels.every((c) => waiting(c) === 0)) {
    return { phase: 'sending', lead: 'Everything is with the providers.', rest: 'Waiting for the last delivery reports.' }
  }
  const gates = input.gates ? `${channels.map((c, i) => `${name(c, i === 0)} up to ${input.gates?.[c]}/s`).join(' · ')}. ` : ''
  return { phase: 'sending', lead: 'Sending.', rest: `${gates}${CONSENT}` }
}
