import type { Issue } from '@/api'
import type { FailedValidation } from '@/stores/composeRun'

/**
 * How many times the engine lets Claude repair an invalid proposal (composer.Budgets.MaxRepairs). A
 * copy of the server's default, because nothing on the wire carries it: the stream says which draft
 * failed (`repair`), and this says how many may. If the server's budget changes, change it here.
 */
export const MAX_REPAIRS = 2

const FIELD_LABELS: Readonly<Record<string, string>> = {
  sms_body: 'SMS',
  email_subject: 'Email subject',
  email_body: 'Email body',
  alt_sms_body: 'Alternate SMS',
  alt_email_subject: 'Alternate email subject',
  alt_email_body: 'Alternate email body',
  name: 'Campaign name',
  audience_summary: 'Summary',
  channels: 'Channels',
  language: 'Language',
}

/** A field of the proposal in words. Rule problems are named `rule.<path>`: the path is the server's, the words are "Audience rule". */
export function fieldLabel(field: string): string {
  if (field === 'rule' || field.startsWith('rule.')) return 'Audience rule'
  return FIELD_LABELS[field] ?? field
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
const LANGUAGE_REPAIRS: Readonly<Record<string, string>> = {
  missing_language_copy: 'Copy: some of the audience speak a language the copy did not cover',
  primary_language: 'Copy: the main copy was not in the language most of the audience speaks',
}

/** One issue as the quiet note and the failure state say it. */
export function issueText(issue: Issue): string {
  const repair = LANGUAGE_REPAIRS[issue.code]
  if (repair) return repair
  const label = fieldLabel(issue.field)
  const length = parseLength(issue)
  if (length) {
    const whom = length.longestName === null ? '' : ` for the longest first name (${length.longestName} letters)`
    return `${label} ${length.chars}/${length.limit}${whom}`
  }
  // The server prefixes some messages with the field's own name ("sms_body: unknown variable ..."): the label already says it.
  const prefix = `${issue.field}: `
  return `${label}: ${issue.message.startsWith(prefix) ? issue.message.slice(prefix.length) : issue.message}`
}

/** "Draft 1 didn't pass: ..., Claude is repairing it (1 of 2)." The note under the slip while the next draft is written. */
export function repairNote(failure: FailedValidation, who: string): string {
  const why = failure.issues.map(issueText).join('; ')
  const next = failure.repair <= MAX_REPAIRS ? `${who} is repairing it (${failure.repair} of ${MAX_REPAIRS}).` : 'No repairs left.'
  return `Draft ${failure.repair} didn't pass: ${why}. ${next}`
}

/** What a valid proposal says about the drafts before it: nothing if it passed first time. */
export function repairedPhrase(repairs: number): string | null {
  if (repairs <= 0) return null
  return repairs === 1 ? 'Repaired once' : repairs === 2 ? 'Repaired twice' : `Repaired ${repairs} times`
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
    if (length) rungs.push({ label: i === 0 ? 'draft 1' : `repair ${i}`, chars: length.chars, limit: length.limit })
  })
  return { field, rungs }
}
