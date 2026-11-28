import type { Check } from '@/api'
import { SMS_LIMIT, SUBJECT_LIMIT } from '../compose/proposal'
import { checks as m } from './messages'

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
    const label = key === 'sms' ? m().smsLabel : m().subjectLabel
    if (!applies) return { key, ok: null, text: none }
    if (!check) return { key, ok: null, text: m().notChecked(label) }
    const problem = issues.some((i) => i.field === field)
    if (worst === undefined) return { key, ok: problem ? false : null, text: problem ? m().problem(label) : m().notCounted(label) }
    if (worst > max) return { key, ok: false, text: m().over(label, worst, max) }
    return { key, ok: !problem, text: m().within(label, max, key === 'sms', worst) }
  }
  const emailOn = on(copy.email_subject) || on(copy.email_body)
  const brokenVariable = issues.some((i) => i.code === 'unknown_variable' || i.code === 'malformed_template')
  return [
    limit('sms', on(copy.sms_body), check?.worst_case.sms_body, SMS_LIMIT, 'sms_body', m().noSms),
    limit('subject', emailOn, check?.worst_case.email_subject, SUBJECT_LIMIT, 'email_subject', m().noEmail),
    check
      ? { key: 'vars', ok: !brokenVariable, text: brokenVariable ? m().brokenVariable : m().variablesKnown }
      : { key: 'vars', ok: null, text: m().variablesNotChecked },
    // The crm adds the consent filter to every count, so a count on screen has it; the check says so.
    { key: 'consent', ok: true, text: m().consent },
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
  if (s.scheduled) return { text: m().verdict.scheduled, bad: false }
  if (s.composing) return { text: m().verdict.composing, bad: false }
  if (s.saving) return { text: m().verdict.saving, bad: false }
  if (s.checkState === 'error') return { text: m().verdict.checkFailed, bad: true }
  if (!s.check || !s.fresh || s.checkState === 'pending') return { text: m().verdict.checking, bad: false }
  if (!s.check.ok) {
    const n = s.check.issues.length
    return { text: m().verdict.fix(n), bad: true }
  }
  if (s.incomplete) return { text: m().verdict.incomplete, bad: false }
  if (s.dirty) return { text: m().verdict.dirty, bad: false }
  return { text: m().verdict.ok, bad: false }
}
