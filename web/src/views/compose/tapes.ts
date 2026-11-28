import type { Channel } from '@/api'
import type { DraftFieldName, RunView } from '@/stores/composeRun'
import { m } from './messages'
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
  /** The copy for the other language (D-024), printed after the main copy; empty tapes when there is none. */
  altSms: TapeField
  altSubject: TapeField
  altBody: TapeField
  /** The language of that copy once the server has said (the proposal, or the saved draft); null while it is being written or when there is none. */
  altLanguage: string | null
  /** Which draft this is, for the paper's head: "draft 2" while it is written (the run's own attempts), "v3" once it is saved. */
  label: string
  /** The channels of the campaign, once the server has said; null while it is still being written. */
  channels: Channel[] | null
}

const FIELDS = {
  sms: 'sms_body',
  subject: 'email_subject',
  body: 'email_body',
  altSms: 'alt_sms_body',
  altSubject: 'alt_email_subject',
  altBody: 'alt_email_body',
} as const satisfies Record<string, DraftFieldName>
type TapeName = keyof typeof FIELDS
type TapeSet = Pick<Tapes, TapeName>
const empty = (): TapeField => ({ text: '', final: false, rejected: false })

function fromView(view: ProposalView): TapeSet {
  const field = (text: string): TapeField => ({ text, final: true, rejected: false })
  const alt = view.altCopy
  return {
    sms: field(view.copy.sms_body),
    subject: field(view.copy.email_subject),
    body: field(view.copy.email_body),
    altSms: field(alt?.sms_body ?? ''),
    altSubject: field(alt?.email_subject ?? ''),
    altBody: field(alt?.email_body ?? ''),
  }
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
    return { ...shown, altLanguage: run.proposal.alt_language === '' ? null : run.proposal.alt_language, label: m().tape.version(run.proposal.version), channels: run.proposal.channels }
  }
  const previous = view ? fromView(view) : null

  if (run && run.end === null) {
    const live = (name: TapeName): TapeField => {
      const draft = run.drafts[FIELDS[name]]
      if (!draft) return previous?.[name] ?? empty()
      return { text: draft.text, final: false, rejected: draft.attempt < run.attempt }
    }
    return {
      sms: live('sms'),
      subject: live('subject'),
      body: live('body'),
      altSms: live('altSms'),
      altSubject: live('altSubject'),
      altBody: live('altBody'),
      // The language of the copy being written is not on the stream; the draft before it is what is known.
      altLanguage: view?.altLanguage ?? null,
      label: m().tape.draft(run.attempt),
      channels: view?.channels ?? null,
    }
  }

  if (view && previous) return { ...previous, altLanguage: view.altLanguage, label: view.source === 'saved' ? m().tape.saved(view.version) : m().tape.version(view.version), channels: view.channels }

  if (run) {
    const kept = (name: TapeName): TapeField => {
      const draft = run.drafts[FIELDS[name]]
      if (!draft) return { ...empty(), final: true }
      // Only the validator turns a draft down: a draft the run was stopped or failed in the middle of is not rejected, and one it replaced is.
      return { text: draft.text, final: true, rejected: draft.attempt < run.attempt }
    }
    return {
      sms: kept('sms'),
      subject: kept('subject'),
      body: kept('body'),
      altSms: kept('altSms'),
      altSubject: kept('altSubject'),
      altBody: kept('altBody'),
      altLanguage: null,
      label: m().tape.draft(run.attempt),
      channels: null,
    }
  }

  return { sms: empty(), subject: empty(), body: empty(), altSms: empty(), altSubject: empty(), altBody: empty(), altLanguage: null, label: '', channels: null }
}

function fromProposal(run: RunView): TapeSet {
  const p = run.proposal!
  const field = (text: string): TapeField => ({ text, final: true, rejected: false })
  return {
    sms: field(p.sms_body),
    subject: field(p.email_subject),
    body: field(p.email_body),
    altSms: field(p.alt_sms_body),
    altSubject: field(p.alt_email_subject),
    altBody: field(p.alt_email_body),
  }
}
