import type { Channel } from '@/api'
import type { DraftFieldName, RunView } from '@/stores/composeRun'
import type { ProposalView } from './proposal'

export interface TapeField {
  text: string
  /** Nothing more will be written to it: the tape finishes printing and cuts. */
  final: boolean
  /** It belongs to a draft the validator turned down. */
  rejected: boolean
}

export interface Tapes {
  sms: TapeField
  subject: TapeField
  body: TapeField
  /** Which draft this is, for the paper's head: "draft 2" while it is written (the run's own attempts), "v3" once it is saved. */
  label: string
  /** The channels of the campaign, once the server has said; null while it is still being written. */
  channels: Channel[] | null
}

const FIELDS = { sms: 'sms_body', subject: 'email_subject', body: 'email_body' } as const satisfies Record<string, DraftFieldName>
const empty = (): TapeField => ({ text: '', final: false, rejected: false })

function fromView(view: ProposalView): Pick<Tapes, 'sms' | 'subject' | 'body'> {
  const field = (text: string): TapeField => ({ text, final: true, rejected: false })
  return { sms: field(view.copy.sms_body), subject: field(view.copy.email_subject), body: field(view.copy.email_body) }
}

/**
 * What each tape shows. A run that is writing shows what it has written so far (and, for a field it
 * has not reached, the draft it will replace); a run that ended shows its proposal, or, when it
 * ended without one, the draft as it stood before it: a stopped or failed run changes nothing. Only
 * a first run that failed has no earlier draft, so it keeps what it wrote, as the evidence.
 */
export function tapesOf(run: RunView | null, view: ProposalView | null): Tapes {
  if (run?.proposal) {
    const shown = fromProposal(run)
    return { ...shown, label: `v${run.proposal.version}`, channels: run.proposal.channels }
  }
  const previous = view ? fromView(view) : null

  if (run && run.end === null) {
    const live = (name: keyof typeof FIELDS): TapeField => {
      const draft = run.drafts[FIELDS[name]]
      if (!draft) return previous?.[name] ?? empty()
      return { text: draft.text, final: false, rejected: draft.attempt < run.attempt }
    }
    return { sms: live('sms'), subject: live('subject'), body: live('body'), label: `draft ${run.attempt}`, channels: view?.channels ?? null }
  }

  if (view && previous) return { ...previous, label: view.source === 'saved' ? `saved v${view.version}` : `v${view.version}`, channels: view.channels }

  if (run) {
    const kept = (name: keyof typeof FIELDS): TapeField => {
      const draft = run.drafts[FIELDS[name]]
      if (!draft) return { ...empty(), final: true }
      // Only the validator turns a draft down: a draft the run was stopped or failed in the middle of is not rejected, and one it replaced is.
      return { text: draft.text, final: true, rejected: draft.attempt < run.attempt }
    }
    return { sms: kept('sms'), subject: kept('subject'), body: kept('body'), label: `draft ${run.attempt}`, channels: null }
  }

  return { sms: empty(), subject: empty(), body: empty(), label: '', channels: null }
}

function fromProposal(run: RunView): Pick<Tapes, 'sms' | 'subject' | 'body'> {
  const p = run.proposal!
  const field = (text: string): TapeField => ({ text, final: true, rejected: false })
  return { sms: field(p.sms_body), subject: field(p.email_subject), body: field(p.email_body) }
}
