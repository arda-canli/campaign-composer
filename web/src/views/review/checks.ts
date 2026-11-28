import type { Check } from '@/api'
import { SMS_LIMIT, SUBJECT_LIMIT } from '../compose/proposal'

export { SMS_LIMIT, SUBJECT_LIMIT }

export interface CheckItem {
  key: 'sms' | 'subject' | 'vars' | 'consent'
  /** null: it does not apply, or the server has not said. */
  ok: boolean | null
  text: string
}

const on = (text: string) => text.trim() !== ''

/**
 * The checks of the bar under the editors, each read from what the server's check says about the text on
 * screen: the worst case it measured for the two limits, the issues it found. A check the server gave no
 * number for is not claimed.
 */
export function checkItems(check: Check | null, copy: { sms_body: string; email_subject: string; email_body: string }): CheckItem[] {
  const issues = check?.issues ?? []
  const limit = (key: 'sms' | 'subject', applies: boolean, worst: number | undefined, max: number, field: string, none: string): CheckItem => {
    const label = key === 'sms' ? 'SMS' : 'Subject'
    if (!applies) return { key, ok: null, text: none }
    if (!check) return { key, ok: null, text: `${label} length not checked yet` }
    const problem = issues.some((i) => i.field === field)
    if (worst === undefined) return { key, ok: problem ? false : null, text: problem ? `${label} has a problem: see the field` : `${label} length not counted yet` }
    if (worst > max) return { key, ok: false, text: `${label} ${worst} for the longest name · over ${max}` }
    return { key, ok: !problem, text: `${label} ≤ ${max}${key === 'sms' ? ' for every name' : ''} · worst ${worst}` }
  }
  const emailOn = on(copy.email_subject) || on(copy.email_body)
  const brokenVariable = issues.some((i) => i.code === 'unknown_variable' || i.code === 'malformed_template')
  return [
    limit('sms', on(copy.sms_body), check?.worst_case.sms_body, SMS_LIMIT, 'sms_body', 'No SMS in this campaign'),
    limit('subject', emailOn, check?.worst_case.email_subject, SUBJECT_LIMIT, 'email_subject', 'No email in this campaign'),
    check
      ? { key: 'vars', ok: !brokenVariable, text: brokenVariable ? 'An unknown variable or a broken brace: see the fields marked' : 'Variables known' }
      : { key: 'vars', ok: null, text: 'Variables not checked yet' },
    // The crm adds the consent filter to every count, so a count on screen has it; the check says so.
    { key: 'consent', ok: true, text: 'Consent filter on' },
  ]
}

export interface VerdictState {
  composing: boolean
  /** The campaign waits for its time and cannot be edited (D-023). */
  scheduled?: boolean
  saving: boolean
  checkState: 'idle' | 'pending' | 'error'
  fresh: boolean
  check: Check | null
  incomplete: boolean
  dirty: boolean
}

/** The one line beside the way on: why it is shut, or that it is open. */
export function verdictOf(s: VerdictState): { text: string; bad: boolean } {
  if (s.scheduled) return { text: 'Editing is paused while the campaign is scheduled', bad: false }
  if (s.composing) return { text: 'Editing is paused while the draft is written', bad: false }
  if (s.saving) return { text: 'Saving…', bad: false }
  if (s.checkState === 'error') return { text: 'The check could not run', bad: true }
  if (!s.check || !s.fresh || s.checkState === 'pending') return { text: 'Checking…', bad: false }
  if (!s.check.ok) {
    const n = s.check.issues.length
    return { text: `Fix ${n} problem${n === 1 ? '' : 's'} to continue`, bad: true }
  }
  if (s.incomplete) return { text: 'Add an audience and a message to continue', bad: false }
  if (s.dirty) return { text: 'Save your changes to continue', bad: false }
  return { text: 'All checks pass', bad: false }
}
