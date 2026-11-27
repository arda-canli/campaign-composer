import type { RunView } from '@/stores/composeRun'
import type { Who } from './voice'

/** What a run that is streaming is doing right now, from its own events: the line beside the Stop button. */
export function runStatus(run: RunView, who: Who, stopping: boolean): string {
  if (stopping) return 'Stopping…'
  if (run.runId === null) return 'Starting…'
  const row = run.slip.findLast((r) => r.state === 'running')
  switch (row?.tool) {
    case 'count_audience':
      return 'Counting the audience.'
    case 'sample_audience':
      return 'Sampling the audience.'
    case 'find_customer':
      return 'Looking up a customer.'
    case 'ask_marketer':
      return 'Putting a question to you.'
    case 'propose_campaign': {
      const what = run.drafts.email_subject || run.drafts.email_body ? 'the email' : run.drafts.sms_body ? 'the SMS' : 'the proposal'
      return `${who} is writing ${what}.`
    }
  }
  if (run.slip.length === 0) return `${who} is reading your request.`
  // Between two calls after a draft was turned down, the next turn is the repair.
  return run.failed.length > 0 ? `${who} is repairing the draft.` : `${who} is working on the next step.`
}
