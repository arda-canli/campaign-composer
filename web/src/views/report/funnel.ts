import type { RunChannelStats } from '@/api'
import { format } from '@/motion'
import { reasonText } from '../shared/messages'
import { figuresOf } from './figures'
import { m } from './messages'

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

/** (the English reads) "9 failed at send · Invalid phone number", or with several reasons "10 failed at send · 7 Invalid… · 3 Gave up…"; "none failed at send" for no loss. */
function lossOf(run: RunChannelStats, state: 'skipped' | 'failed' | 'undelivered', count: number): string {
  const reasons = run.reasons.filter((r) => r.state === state)
  const label = (r: (typeof reasons)[number]): string => reasonText(r.code, r.label)
  const by = reasons.length === 1 ? [label(reasons[0]!)] : reasons.map((r) => `${format(r.count)} ${label(r)}`)
  const words = m().loss[state]
  return count === 0 ? words.none : [words.some(format(count)), ...by].join(' · ')
}

export function funnelOf(run: RunChannelStats): FunnelStep[] {
  const f = figuresOf(run)
  const share = (n: number): number => (f.total > 0 ? (n / f.total) * 100 : 0)
  const drop = (text: string, soft: boolean): Drop => ({ text, soft })
  return [
    { key: 'queued', label: m().step.queued, n: f.total, width: share(f.total), drops: [] },
    {
      key: 'sent',
      label: m().step.sent,
      n: f.sent,
      width: share(f.sent),
      drops: [
        drop(lossOf(run, 'skipped', f.skipped), true),
        ...(f.waiting > 0 ? [drop(m().stillWaiting(format(f.waiting)), true)] : []),
        drop(lossOf(run, 'failed', f.failed), false),
      ],
    },
    {
      key: 'delivered',
      label: m().step.delivered,
      n: f.delivered,
      width: share(f.delivered),
      drops: [drop(lossOf(run, 'undelivered', f.undelivered), false), ...(f.awaiting > 0 ? [drop(m().awaitingReport(format(f.awaiting)), true)] : [])],
    },
  ]
}
