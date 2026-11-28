import type { CampaignStatus, Channel, ChannelPacing, Counts } from '@/api'
import { clockTime, clockTimeMs } from '@/utils/time'
import { channelWord } from '@/views/shared/messages'
import { m } from './messages'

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

// A channel's name opens a sentence ("Email keeps going") or sits inside one ("the whole email channel").
const name = (c: Channel, opening: boolean) => channelWord(c, opening)

/** The line above the numbers (F4 F5 S1): worked out from the status, the counts and the throttle, nothing else. */
export function signalOf(input: SignalInput): Signal {
  const { status, counts, pacing, channels } = input
  if (status === 'failed') return { phase: 'failed', lead: m().signal.stoppedLead, rest: m().signal.stoppedRest }
  if (status === 'completed') {
    return { phase: 'done', lead: m().signal.finished(input.finishedAt ? clockTime(input.finishedAt) : null), rest: m().signal.finishedRest }
  }
  if (status === 'approving') {
    return { phase: 'ready', lead: m().signal.approvedLead, rest: m().signal.approvedRest }
  }

  const waiting = (c: Channel) => (counts ? counts[c].queued + counts[c].sending : 0)
  const jammed = channels.filter((c) => pacing?.[c]?.paused === true)
  if (jammed.length > 0) {
    const lead = m().signal.pausedLead(jammed.map((c, i) => name(c, i === 0)).join(m().signal.and))
    if (jammed.length > 1) return { phase: 'paused', lead, rest: m().signal.both }
    const [c] = jammed as [Channel]
    const until = pacing?.[c]?.paused_until
    const others = channels.filter((o) => o !== c && waiting(o) > 0)
    const goes = others.length > 0 ? m().signal.keepsGoing(name(others[0]!, true)) : ''
    return { phase: 'paused', lead, rest: `${m().signal.oneWaits(name(c, false), until ? clockTimeMs(until) : null)}${goes}` }
  }

  const accepted = counts ? channels.reduce((n, c) => n + counts[c].accepted, 0) : 0
  if (counts && accepted > 0 && channels.every((c) => waiting(c) === 0)) {
    return { phase: 'sending', lead: m().signal.withProviders, rest: m().signal.lastReports }
  }
  const gates = input.gates ? `${channels.map((c, i) => m().signal.upTo(name(c, i === 0), input.gates?.[c] ?? 0)).join(' · ')}. ` : ''
  return { phase: 'sending', lead: m().signal.sending, rest: `${gates}${m().signal.consent}` }
}
