import type { CampaignStatus, Channel, ChannelPacing, MessageState, StateCounts } from '@/api'
import { type FollowTicketState } from '@/motion'
import { clockTimeMs } from '@/utils/time'
import { totalOf } from '@/views/shared/counts'
import { m } from './messages'

/** One channel of the press, as its conveyor and its words show it. */
export interface PressChannel {
  channel: Channel
  /** Every message of the channel; until the campaign is queued, the people it will reach. */
  total: number
  /** Handled: everything that is no longer waiting, or in flight to the provider. */
  sent: number
  paused: boolean
  pauseText: string
  done: boolean
  /** What the channel is doing, in a word, as a message-state pill. */
  word: { text: string; kind: 'queued' | 'sending' | 'accepted' | 'failed' | 'delivered' }
  delivered: number
}

/**
 * The press's view of one channel (F4 F5 S1): the conveyor's `total`, `sent`, `paused` and `done` are
 * the server's counts and throttle, mapped, never worked out from a clock.
 */
export function pressOf(
  channel: Channel,
  input: { counts: StateCounts; pacing: ChannelPacing | undefined; status: CampaignStatus; reach: number },
): PressChannel {
  const c = input.counts
  const counted = totalOf(c)
  const total = counted > 0 ? counted : input.reach
  const sent = c.accepted + c.delivered + c.undelivered + c.failed + c.skipped
  const over = input.status === 'completed' || input.status === 'failed'
  // A channel with no message yet is not done: it is waiting to be queued.
  const done = over || (counted > 0 && c.queued + c.sending + c.accepted === 0)
  const paused = !over && (input.pacing?.paused ?? false)
  const until = input.pacing?.paused_until
  const pauseText = until ? m().press.pausedUntil(clockTimeMs(until)) : m().press.paused429

  let word: PressChannel['word']
  if (input.status === 'failed') word = { text: m().press.stopped, kind: 'failed' }
  else if (done) word = { text: m().press.done, kind: 'delivered' }
  else if (paused) word = { text: m().press.paused, kind: 'failed' }
  else if (sent === 0 && c.sending === 0) word = { text: m().press.queued, kind: 'queued' }
  else if (c.queued > 0 || c.sending > 0) word = { text: m().press.sending, kind: 'sending' }
  else word = { text: m().press.drained, kind: 'accepted' }

  return { channel, total, sent, paused, pauseText, done, word, delivered: c.delivered }
}

/**
 * A ticket stands for a run of messages by number, not for particular ones, so a click opens the
 * messages in the state that run is in: handled ones are the delivered, the one still filling is in
 * flight with the provider (accepted), and one held by a 429 is waiting in the queue. The list's own
 * state filter takes the person to any other.
 */
export function ticketState(state: FollowTicketState): MessageState {
  switch (state) {
    case 'sent':
      return 'delivered'
    case 'sending':
      return 'accepted'
    case 'held':
      return 'queued'
  }
}
