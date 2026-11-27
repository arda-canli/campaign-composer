import { describe, expect, it } from 'vitest'
import type { Issue } from '@/api'
import type { FailedValidation } from '@/stores/composeRun'
import { fieldLabel, issueText, ladderOf, MAX_REPAIRS, parseLength, repairedPhrase, repairNote } from './issues'

// The wording of these messages is internal/composer/proposal/check.go (contentMessage). The numbers in them are the
// server's, and the screen reads them out of the text rather than measure the copy itself.
const WORST = 'sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160'
const PLAIN = 'email_subject is 83 characters; the limit is 80'
const issue = (field: string, message: string, code = 'too_long_worst_case'): Issue => ({ field, code, message })
const failure = (repair: number, ...issues: Issue[]): FailedValidation => ({ repair, issues })

describe('fieldLabel', () => {
  it.each([
    ['sms_body', 'SMS'],
    ['email_subject', 'Email subject'],
    ['email_body', 'Email body'],
    ['name', 'Campaign name'],
    ['audience_summary', 'Summary'],
    ['channels', 'Channels'],
    ['language', 'Language'],
    ['rule', 'Audience rule'],
    ['rule.conditions[0].values[0]', 'Audience rule'],
    ['something_new', 'something_new'],
  ])('%s is "%s"', (field, label) => expect(fieldLabel(field)).toBe(label))
})

describe('parseLength (FE4 row 8: which field, by how much, for whom)', () => {
  it('reads the worst-case message: the length, the limit and the longest name', () => {
    expect(parseLength(issue('sms_body', WORST))).toEqual({ field: 'sms_body', chars: 171, limit: 160, longestName: 9 })
  })

  it('reads the plain message, which has no longest name (the template has no variable)', () => {
    expect(parseLength(issue('email_subject', PLAIN, 'too_long'))).toEqual({ field: 'email_subject', chars: 83, limit: 80, longestName: null })
  })

  it('is null for anything else, so the message is shown as the server wrote it', () => {
    expect(parseLength(issue('sms_body', 'sms_body: unknown variable {{nickname}}', 'unknown_variable'))).toBeNull()
    expect(parseLength(issue('sms_body', 'a message with no numbers in it'))).toBeNull()
  })

  it('does not take a count from a message of another kind that happens to carry a "limit"', () => {
    expect(parseLength(issue('name', 'name is 91 characters; the limit is 80', 'too_long'))).toEqual({ field: 'name', chars: 91, limit: 80, longestName: null })
    expect(parseLength(issue('sms_body', 'the limit is 160'))).toBeNull()
  })
})

describe('issueText', () => {
  it('a length: the field, the numbers and, when it has one, whom they are for', () => {
    expect(issueText(issue('sms_body', WORST))).toBe('SMS 171/160 for the longest first name (9 letters)')
    expect(issueText(issue('email_subject', PLAIN, 'too_long'))).toBe('Email subject 83/80')
  })

  it('anything else: the field, and the server\'s message without its own field prefix', () => {
    expect(issueText(issue('sms_body', 'sms_body: unknown variable {{nickname}}', 'unknown_variable'))).toBe('SMS: unknown variable {{nickname}}')
    expect(issueText(issue('rule.conditions[0].values[0]', '"Istanbull" is not an allowed value for city', 'unknown_value'))).toBe('Audience rule: "Istanbull" is not an allowed value for city')
  })
})

describe('repairNote: the quiet note of a failed draft (FE4 row 3)', () => {
  it('says which draft failed, why, and that Claude is repairing it', () => {
    expect(repairNote(failure(1, issue('sms_body', WORST)), 'Claude')).toBe(
      "Draft 1 didn't pass: SMS 171/160 for the longest first name (9 letters). Claude is repairing it (1 of 2).",
    )
  })

  it('names the mock LLM when it is the mock that is repairing', () => {
    expect(repairNote(failure(2, issue('sms_body', WORST)), 'Mock LLM')).toContain('Mock LLM is repairing it (2 of 2).')
  })

  it('lists every issue of the draft', () => {
    const note = repairNote(failure(1, issue('sms_body', WORST), issue('email_subject', PLAIN, 'too_long')), 'Claude')
    expect(note).toContain('SMS 171/160 for the longest first name (9 letters); Email subject 83/80.')
  })

  it('the last draft, which no repair follows, says so', () => {
    expect(repairNote(failure(MAX_REPAIRS + 1, issue('sms_body', WORST)), 'Claude')).toBe(
      "Draft 3 didn't pass: SMS 171/160 for the longest first name (9 letters). No repairs left.",
    )
  })
})

describe('repairedPhrase', () => {
  it.each([
    [0, null],
    [1, 'Repaired once'],
    [2, 'Repaired twice'],
    [3, 'Repaired 3 times'],
  ])('%i repairs: %s', (n, phrase) => expect(repairedPhrase(n)).toBe(phrase))
})

describe('ladderOf: the drafts against the limit (frame 04)', () => {
  const sms = (n: number) => issue('sms_body', `sms_body is ${n} characters for the longest first name in this audience (9 characters); the limit is 160`)

  it('one rung per draft that went over, in order: draft 1, repair 1, repair 2', () => {
    expect(ladderOf([failure(1, sms(171)), failure(2, sms(166)), failure(3, sms(163))])).toEqual({
      field: 'sms_body',
      rungs: [
        { label: 'draft 1', chars: 171, limit: 160 },
        { label: 'repair 1', chars: 166, limit: 160 },
        { label: 'repair 2', chars: 163, limit: 160 },
      ],
    })
  })

  it('follows the field the last draft failed on, and skips a draft that failed for another reason', () => {
    const subject = issue('email_subject', 'email_subject is 90 characters; the limit is 80', 'too_long')
    const other = issue('sms_body', 'sms_body: unknown variable {{x}}', 'unknown_variable')
    expect(ladderOf([failure(1, other), failure(2, subject), failure(3, subject)])).toEqual({
      field: 'email_subject',
      rungs: [
        { label: 'repair 1', chars: 90, limit: 80 },
        { label: 'repair 2', chars: 90, limit: 80 },
      ],
    })
  })

  it('is null when the last failure was not a length, so there is nothing to draw', () => {
    expect(ladderOf([failure(1, issue('sms_body', 'sms_body: unknown variable {{x}}', 'unknown_variable'))])).toBeNull()
    expect(ladderOf([])).toBeNull()
  })
})
