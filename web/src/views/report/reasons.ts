import type { Channel, MessageState, RunChannelStats } from '@/api'

// "Not delivered, by reason": every way a message ended without arriving, across the channels. The labels are the
// server's (reasons.go), the counts are the server's, and the explanations are said only for the kinds of loss the run had.

export interface ReasonRow {
  key: string
  channel: Channel
  state: MessageState
  code: string
  label: string
  count: number
  /** Share of the biggest reason, 0 to 100: one scale for every row, so the bars compare. */
  width: number
}

type Runs = Array<{ channel: Channel; run: RunChannelStats }>

const CHANNEL_ORDER: Record<Channel, number> = { sms: 0, email: 1 }

/** One row per (channel, state, code), the biggest first; on equal counts SMS before email, and otherwise as the server listed them. */
export function reasonRows(runs: Runs): ReasonRow[] {
  const all = runs.flatMap(({ channel, run }) => run.reasons.map((r, i) => ({ channel, i, r })))
  all.sort((a, b) => b.r.count - a.r.count || CHANNEL_ORDER[a.channel] - CHANNEL_ORDER[b.channel] || a.i - b.i)
  const biggest = all[0]?.r.count ?? 0
  return all.map(({ channel, r }) => ({
    key: `${channel}:${r.state}:${r.code}`,
    channel,
    state: r.state,
    code: r.code,
    label: r.label,
    count: r.count,
    width: biggest > 0 ? (r.count / biggest) * 100 : 0,
  }))
}

/** The failed, undelivered and skipped of every channel, out of every message queued: "37 of 2,070". */
export function notDelivered(runs: Runs): { count: number; of: number } {
  return {
    count: runs.reduce((n, { run }) => n + run.reasons.reduce((m, r) => m + r.count, 0), 0),
    of: runs.reduce((n, { run }) => n + run.total, 0),
  }
}

/** The mock's plain words under the list, for the kinds of loss that are in it. */
export function explanations(rows: readonly ReasonRow[], approvedBy: string | null): string[] {
  const has = (state: MessageState): boolean => rows.some((r) => r.state === state)
  return [
    ...(has('failed') ? ['A message the provider refuses for good (a 422) is never retried: a bad number stays bad.'] : []),
    ...(has('undelivered') ? ['Undelivered means the provider took the message, then reported that it could not reach the person.'] : []),
    ...(has('skipped') ? [`Skipped messages never reached a provider; their consent was withdrawn ${approvedBy ? `after ${approvedBy} approved` : 'after the campaign was approved'}.`] : []),
  ]
}
