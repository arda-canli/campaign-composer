import type { Issue } from '@/api'
import type { FailedValidation } from '@/stores/composeRun'
import { m } from './messages'

/**
 * How many times the engine lets Claude repair an invalid proposal (composer.Budgets.MaxRepairs). A
 * copy of the server's default, because nothing on the wire carries it: the stream says which draft
 * failed (`repair`), and this says how many may. If the server's budget changes, change it here.
 */
export const MAX_REPAIRS = 2

/** A field of the proposal in words. Rule problems are named `rule.<path>`: the path is the server's, the words are "Audience rule". */
export function fieldLabel(field: string): string {
  const labels = m().fields
  if (field === 'rule' || field.startsWith('rule.')) return labels.rule!
  return labels[field] ?? field
}

export interface LengthIssue {
  field: string
  /** The rendered length for the longest first name of the audience. */
  chars: number
  limit: number
  /** The longest first name's length, when the text has a variable that name fills. */
  longestName: number | null
}

// internal/composer/proposal/check.go (contentMessage) writes a length problem as
//   "<field> is N characters for the longest first name in this audience (M characters); the limit is L"
// or, for a text with no name in it,
//   "<field> is N characters; the limit is L".
// The numbers are the server's, so the screen reads them out of the sentence instead of measuring the
// copy itself; a message that does not have this shape is shown as it is (see issueText).
const LENGTH = /^\S+ is (\d+) characters(?: for the longest first name in this audience \((\d+) characters\))?; the limit is (\d+)$/

/** The length, the limit and whom the length is for, when the issue is a length problem the server worded as above. */
export function parseLength(issue: Issue): LengthIssue | null {
  const m = LENGTH.exec(issue.message)
  if (!m) return null
  return { field: issue.field, chars: Number(m[1]), limit: Number(m[3]), longestName: m[2] === undefined ? null : Number(m[2]) }
}

// The two repairs about languages (proposal.CodeMissingLanguageCopy, CodePrimaryLanguage). Their sentences are
// written to Claude ("Set alt_language to ..."), so the page says what they mean for the people instead.

/** One issue as the quiet note and the failure state say it. */
export function issueText(issue: Issue): string {
  const repair = Object.hasOwn(m().languageRepairs, issue.code) ? m().languageRepairs[issue.code] : undefined
  if (repair) return repair
  const label = fieldLabel(issue.field)
  const length = parseLength(issue)
  if (length) return m().issue.length(label, length.chars, length.limit, length.longestName)
  // The server prefixes some messages with the field's own name ("sms_body: unknown variable ..."): the label already says it.
  const prefix = `${issue.field}: `
  return m().issue.other(label, issue.message.startsWith(prefix) ? issue.message.slice(prefix.length) : issue.message)
}

/** "Draft 1 didn't pass: ..., Claude is repairing it (1 of 2)." The note under the slip while the next draft is written. */
export function repairNote(failure: FailedValidation, who: string): string {
  return m().issue.repairNote(failure.repair, failure.issues.map(issueText).join('; '), who, MAX_REPAIRS)
}

/** What a valid proposal says about the drafts before it: nothing if it passed first time. */
export function repairedPhrase(repairs: number): string | null {
  if (repairs <= 0) return null
  return m().issue.repaired(repairs)
}

export interface Rung {
  label: string
  chars: number
  limit: number
}

/**
 * The drafts that went over, as frame 04's ladder: the field the last draft failed on, and for each
 * draft the length it had. Null when the last draft did not fail on a length (nothing to draw).
 */
export function ladderOf(failed: readonly FailedValidation[]): { field: string; rungs: Rung[] } | null {
  const last = failed.at(-1)
  const field = last?.issues.map(parseLength).find((l) => l !== null)?.field
  if (field === undefined) return null
  const rungs: Rung[] = []
  failed.forEach((f, i) => {
    const length = f.issues.filter((is) => is.field === field).map(parseLength).find((l) => l !== null)
    if (length) rungs.push({ label: i === 0 ? m().issue.draftRung : m().issue.repairRung(i), chars: length.chars, limit: length.limit })
  })
  return { field, rungs }
}
