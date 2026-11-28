import type { Audience, Campaign, Channel, RunChannelStats } from '@/api'
import { format } from '@/motion'
import { languageName } from '@/utils/language'
import { sentOf } from '../shared/counts'
import { CHANNEL_NAME, statesOf } from './figures'

// The report's people count and language split (D-024, D-026). People are customers, each counted once however many
// messages they were sent; the server counts them, so nothing here is a sum of the channels. The split by language
// is the server's per channel and adds up to that channel's total.

export interface PeopleFigures {
  head: string
  targeted: string
  sent: string
  delivered: string
}

export function peopleOf(people: { targeted: number; sent: number; delivered: number }, finished: boolean): PeopleFigures {
  return {
    head: `People · each customer counted once${finished ? '' : ' · so far'}`,
    targeted: `${format(people.targeted)} targeted`,
    sent: `${format(people.sent)} sent`,
    delivered: `${format(people.delivered)} delivered`,
  }
}

export interface Estimate {
  line: string
  /** Per channel: what was estimated and what was counted; null when the start count was not kept. */
  channels: string | null
}

/**
 * "Estimated at scheduling: X · Counted at start: Y", for a campaign that was scheduled; null for one that was not.
 * `audience` is the count made when the send started, and `scheduled_audience` the one made at scheduling.
 */
export function estimateOf(c: Pick<Campaign, 'scheduled_audience' | 'audience'>): Estimate | null {
  const was = c.scheduled_audience
  if (was === null) return null
  const now = c.audience
  const line = `Estimated at scheduling: ${format(was.total)} · Counted at start: ${now === null ? 'not recorded' : `${format(now.total)} people`}`
  if (now === null) return { line, channels: null }
  const part = (channel: Channel, a: Audience, b: Audience) => `${CHANNEL_NAME[channel]} ${format(a[channel])} → ${format(b[channel])}`
  return { line, channels: [part('sms', was, now), part('email', was, now)].join(' · ') }
}

export interface LanguageRow {
  key: string
  name: string
  messages: string
  sent: string
  delivered: string
  /** "7 failed", "3 skipped": only what happened. */
  lost: string[]
}

/** One channel's messages by recipient language, in the server's order. A message with no recorded language is its own line. */
export function languageRowsOf(run: RunChannelStats): LanguageRow[] {
  return run.languages.map((l, i) => {
    const s = statesOf({ ...run, states: l.states })
    return {
      key: `${l.language ?? 'none'}:${i}`,
      name: languageName(l.language),
      messages: `${format(l.total)} messages`,
      sent: `${format(sentOf(s))} sent`,
      delivered: `${format(s.delivered)} delivered`,
      lost: [...(s.failed > 0 ? [`${format(s.failed)} failed`] : []), ...(s.skipped > 0 ? [`${format(s.skipped)} skipped`] : [])],
    }
  })
}
