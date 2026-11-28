import type { RunView } from '@/stores/composeRun'
import { m } from './messages'
import { whoName, type Who } from './voice'

/** What a run that is streaming is doing right now, from its own events: the line beside the Stop button. */
export function runStatus(run: RunView, who: Who, stopping: boolean): string {
  const s = m().status
  const name = whoName(who)
  if (stopping) return s.stopping
  if (run.runId === null) return s.starting
  const row = run.slip.findLast((r) => r.state === 'running')
  switch (row?.tool) {
    case 'count_audience':
      return s.count
    case 'sample_audience':
      return s.sample
    case 'find_customer':
      return s.find
    case 'ask_marketer':
      return s.ask
    case 'propose_campaign': {
      const what = run.drafts.email_subject || run.drafts.email_body ? 'email' : run.drafts.sms_body ? 'sms' : 'proposal'
      return s.writing(name, what)
    }
  }
  if (run.slip.length === 0) return s.reading(name)
  // Between two calls after a draft was turned down, the next turn is the repair.
  return run.failed.length > 0 ? s.repairing(name) : s.next(name)
}
