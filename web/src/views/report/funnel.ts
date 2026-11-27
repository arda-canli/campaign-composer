import type { MessageState, RunChannelStats } from '@/api'
import { format } from '@/motion'
import { figuresOf } from './figures'

// The funnel card of the report: queued at approval, sent (accepted by a provider), delivered, each bar to scale
// against the queue, every loss on the way said in words with the reason the server recorded for it. Queued less the
// skipped, the failed at send and (while it runs) the waiting is what was sent; sent less the undelivered is delivered.

export interface Drop {
  text: string
  /** A loss that is no one's failure (a withdrawn consent, a message not yet sent) is drawn quietly. */
  soft: boolean
}

export interface FunnelStep {
  key: 'queued' | 'sent' | 'delivered'
  label: string
  n: number
  /** Share of the queued messages, 0 to 100: the bars are to scale. */
  width: number
  /** What was lost on the way to this step. */
  drops: Drop[]
}

/** "9 failed at send · Invalid phone number", or with several reasons "10 failed at send · 7 Invalid… · 3 Gave up…"; "none failed at send" for no loss. */
function lossOf(run: RunChannelStats, state: MessageState, count: number, noun: string): string {
  const reasons = run.reasons.filter((r) => r.state === state)
  const by = reasons.length === 1 ? [reasons[0]!.label] : reasons.map((r) => `${format(r.count)} ${r.label}`)
  return count === 0 ? `none ${noun}` : [`${format(count)} ${noun}`, ...by].join(' · ')
}

export function funnelOf(run: RunChannelStats): FunnelStep[] {
  const f = figuresOf(run)
  const share = (n: number): number => (f.total > 0 ? (n / f.total) * 100 : 0)
  const drop = (text: string, soft: boolean): Drop => ({ text, soft })
  return [
    { key: 'queued', label: 'queued at approval', n: f.total, width: share(f.total), drops: [] },
    {
      key: 'sent',
      label: 'sent · accepted by a provider',
      n: f.sent,
      width: share(f.sent),
      drops: [
        drop(lossOf(run, 'skipped', f.skipped, 'skipped'), true),
        ...(f.waiting > 0 ? [drop(`${format(f.waiting)} still waiting to be sent`, true)] : []),
        drop(lossOf(run, 'failed', f.failed, 'failed at send'), false),
      ],
    },
    {
      key: 'delivered',
      label: 'delivered',
      n: f.delivered,
      width: share(f.delivered),
      drops: [drop(lossOf(run, 'undelivered', f.undelivered, 'undelivered'), false), ...(f.awaiting > 0 ? [drop(`${format(f.awaiting)} awaiting a delivery report`, true)] : [])],
    },
  ]
}
