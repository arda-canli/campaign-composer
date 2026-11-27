import { describe, expect, it } from 'vitest'
import type { ComposeEvent } from '@/api'
import { CART_DESCRIPTION, ev, happyRun, SMS } from '@/test/composeFixtures'
import { newRun, outcomeOf, reduceRun, type RunView } from './composeRun'

const fresh = () => newRun('brief', 'a brief', 1_000)
const play = (events: ComposeEvent[], from: RunView = fresh()) => events.reduce(reduceRun, from)

// The keys of a RunView that belong to the request itself and never change with an event.
const REQUEST = ['kind', 'text', 'at']

/** The RunView keys whose value changed (by identity: the reducer shares what it did not touch). */
function changed(before: RunView, after: RunView): string[] {
  return (Object.keys(after) as Array<keyof RunView>).filter((k) => before[k] !== after[k]).sort()
}

describe('reduceRun (FE4 row 1: each event updates exactly its slice)', () => {
  it('starts empty, with the request it was made for', () => {
    const run = newRun('message', 'x', 5)
    expect(run).toMatchObject({ text: 'x', at: 5, runId: null, turn: 0, slip: [], audiences: [], drafts: {}, attempt: 1, failed: [], repaired: null, proposal: null, question: null, error: null, end: null })
  })

  describe('run', () => {
    it('records which run this is, and nothing else', () => {
      const before = fresh()
      const after = reduceRun(before, ev.run('run-7'))
      expect(after.runId).toBe('run-7')
      expect(changed(before, after)).toEqual(['runId'])
    })
  })

  describe('step: rows keyed by seq', () => {
    it('a start adds a running row labelled with the server summary', () => {
      const before = fresh()
      const after = reduceRun(before, ev.step(1, 'count_audience', 'start', { summary: 'city is İstanbul' }))
      expect(after.slip).toEqual([{ key: '1', tool: 'count_audience', label: 'city is İstanbul', state: 'running' }])
      expect(after.turn).toBe(1)
      expect(changed(before, after)).toEqual(['slip', 'turn'])
    })

    it('a done settles the same row with its milliseconds', () => {
      const run = play([ev.step(1, 'count_audience', 'start', { summary: 'x' }), ev.step(1, 'count_audience', 'done', { ms: 180, summary: 'x' })])
      expect(run.slip).toEqual([{ key: '1', tool: 'count_audience', label: 'x', state: 'done', ms: 180 }])
    })

    it('an error settles it as an error, with the tool call kept on its row and no page error', () => {
      const run = play([ev.step(1, 'sample_audience', 'start'), ev.step(1, 'sample_audience', 'error', { ms: 90 })])
      expect(run.slip).toMatchObject([{ key: '1', tool: 'sample_audience', state: 'error', ms: 90 }])
      expect(run.error).toBeNull()
      expect(run.end).toBeNull()
    })

    it('two parallel calls of one tool in one turn are two rows, each settled by its own seq', () => {
      const run = play([
        ev.step(1, 'count_audience', 'start', { turn: 1, summary: 'first rule' }),
        ev.step(2, 'count_audience', 'start', { turn: 1, summary: 'second rule' }),
        ev.step(2, 'count_audience', 'done', { turn: 1, ms: 70, summary: 'second rule' }),
        ev.step(1, 'count_audience', 'error', { turn: 1, ms: 120, summary: 'first rule' }),
      ])
      expect(run.slip).toEqual([
        { key: '1', tool: 'count_audience', label: 'first rule', state: 'error', ms: 120, stamp: 'failed' },
        { key: '2', tool: 'count_audience', label: 'second rule', state: 'done', ms: 70 },
      ])
    })

    it('a call of a later turn with the same tool is a new row', () => {
      const run = play([
        ev.step(1, 'count_audience', 'start', { turn: 1 }),
        ev.step(1, 'count_audience', 'done', { turn: 1 }),
        ev.step(2, 'count_audience', 'start', { turn: 2 }),
      ])
      expect(run.slip.map((r) => [r.key, r.state])).toEqual([['1', 'done'], ['2', 'running']])
      expect(run.turn).toBe(2)
    })

    it('a done with no start still shows the call, settled', () => {
      const run = play([ev.step(4, 'find_customer', 'done', { ms: 30, summary: 'Look up a customer' })])
      expect(run.slip).toEqual([{ key: '4', tool: 'find_customer', label: 'Look up a customer', state: 'done', ms: 30 }])
    })

    it('a repeated start does not add a second row', () => {
      const run = play([ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'start')])
      expect(run.slip).toHaveLength(1)
    })

    it('the proposal row is stamped valid when it passed and rejected when it did not', () => {
      const ok = play([ev.step(1, 'propose_campaign', 'start'), ev.step(1, 'propose_campaign', 'done')])
      const bad = play([ev.step(1, 'propose_campaign', 'start'), ev.step(1, 'propose_campaign', 'error')])
      expect(ok.slip[0]?.stamp).toBe('valid')
      expect(bad.slip[0]?.stamp).toBe('rejected')
    })

    it('a question is stamped asked, and a failed ordinary tool "failed"', () => {
      const asked = play([ev.step(1, 'ask_marketer', 'start'), ev.step(1, 'ask_marketer', 'done')])
      const failed = play([ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'error')])
      expect(asked.slip[0]?.stamp).toBe('asked')
      expect(failed.slip[0]?.stamp).toBe('failed')
    })

    it('leaves a plain tool that finished without a stamp, so the slip says "done"', () => {
      const run = play([ev.step(1, 'sample_audience', 'start'), ev.step(1, 'sample_audience', 'done')])
      expect(run.slip[0]).not.toHaveProperty('stamp')
    })
  })

  describe('audience', () => {
    it('appends the count and ties it to the slip row of the count that made it', () => {
      const before = play([ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'done')])
      const after = reduceRun(before, ev.audience(1284, 1102, 968))
      expect(after.audiences).toEqual([{ seq: 1, total: 1284, sms: 1102, email: 968, both: 900, description: CART_DESCRIPTION }])
      expect(changed(before, after)).toEqual(['audiences'])
    })

    it('keeps every count of the run, each on its own row, the last one is the audience now', () => {
      const run = play([
        ev.step(1, 'count_audience', 'start'),
        ev.step(1, 'count_audience', 'done'),
        ev.audience(5000, 4000, 3500),
        ev.step(2, 'sample_audience', 'start'),
        ev.step(2, 'sample_audience', 'done'),
        ev.step(3, 'count_audience', 'start'),
        ev.step(3, 'count_audience', 'done'),
        ev.audience(1284, 1102, 968),
      ])
      expect(run.audiences.map((a) => [a.seq, a.total])).toEqual([[1, 5000], [3, 1284]])
    })

    it('has no row to tie to when no count was seen first', () => {
      expect(play([ev.audience()]).audiences[0]?.seq).toBeNull()
    })

    it('carries the overlap only when the server counted it', () => {
      expect(play([ev.audience(1284, 1102, 968, { both: 812 })]).audiences[0]?.both).toBe(812)
      const legacy = { ...ev.audience(1284, 1102, 968), both: undefined } as never
      expect(play([legacy]).audiences[0]?.both).toBeNull()
    })
  })

  describe('draft: the whole text so far, per field', () => {
    it('sets the field and nothing else', () => {
      const before = fresh()
      const after = reduceRun(before, ev.draft('sms_body', 'Selam'))
      expect(after.drafts).toEqual({ sms_body: { text: 'Selam', attempt: 1 } })
      expect(changed(before, after)).toEqual(['drafts'])
    })

    it('replaces a field with its newer whole value, and leaves the other fields alone', () => {
      const run = play([ev.draft('sms_body', 'Sel'), ev.draft('email_subject', 'Konu'), ev.draft('sms_body', 'Selam')])
      expect(run.drafts).toEqual({ sms_body: { text: 'Selam', attempt: 1 }, email_subject: { text: 'Konu', attempt: 1 } })
    })

    it('ignores the fields the screen has no tape for (name, audience_summary) and returns the same state', () => {
      const before = fresh()
      expect(reduceRun(before, ev.draft('name', 'Sepet'))).toBe(before)
      expect(reduceRun(before, ev.draft('audience_summary', 'Kişiler'))).toBe(before)
      expect(reduceRun(before, ev.draft('something_new', 'x'))).toBe(before)
    })

    it('restarts after a failed validation: the next text belongs to the next draft, and the old one stays visible until it is replaced', () => {
      const run = play([
        ev.draft('sms_body', 'Selam, uzun uzun bir metin'),
        ev.validation(false, 1, [{ field: 'sms_body', code: 'too_long_worst_case', message: 'sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160' }]),
      ])
      expect(run.attempt).toBe(2)
      expect(run.drafts.sms_body).toEqual({ text: 'Selam, uzun uzun bir metin', attempt: 1 })
      const again = reduceRun(run, ev.draft('sms_body', 'Selam'))
      expect(again.drafts.sms_body).toEqual({ text: 'Selam', attempt: 2 })
    })
  })

  describe('validation', () => {
    it('a failed one is recorded with its issues and starts the next draft', () => {
      const issues = [{ field: 'sms_body', code: 'too_long_worst_case', message: 'sms_body is 171 characters; the limit is 160' }]
      const before = fresh()
      const after = reduceRun(before, ev.validation(false, 1, issues))
      expect(after.failed).toEqual([{ repair: 1, issues }])
      expect(after.attempt).toBe(2)
      expect(after.repaired).toBeNull()
      expect(changed(before, after)).toEqual(['attempt', 'failed'])
    })

    it('a passed one after repairs says how many it took, and a first-time pass says none', () => {
      const twice = play([ev.validation(false, 1, []), ev.validation(false, 2, []), ev.validation(true, 2)])
      expect(twice.repaired).toBe(2)
      const base = fresh()
      const never = reduceRun(base, ev.validation(true, 0))
      expect(never.repaired).toBe(0)
      expect(changed(base, never)).toEqual(['repaired'])
    })
  })

  describe('proposal, question, error, done', () => {
    it('proposal stores the whole event as the proposal slice', () => {
      const proposal = ev.proposal()
      const before = fresh()
      const after = reduceRun(before, proposal)
      expect(after.proposal).toBe(proposal)
      expect(changed(before, after)).toEqual(['proposal'])
    })

    it('question stores Claude\'s question', () => {
      const before = fresh()
      const after = reduceRun(before, ev.question('Which city?'))
      expect(after.question).toBe('Which city?')
      expect(changed(before, after)).toEqual(['question'])
    })

    it('error stores the code and the message', () => {
      const before = fresh()
      const after = reduceRun(before, ev.error('declined', 'Claude declined this request.'))
      expect(after.error).toEqual({ code: 'declined', message: 'Claude declined this request.' })
      expect(changed(before, after)).toEqual(['error'])
    })

    it.each(['proposed', 'question', 'failed', 'canceled'] as const)('done ends the run as %s', (end) => {
      const before = fresh()
      const after = reduceRun(before, ev.done(end))
      expect(after.end).toBe(end)
      expect(changed(before, after)).toEqual(['end'])
    })
  })

  it('never changes the request it was made for', () => {
    const run = play(happyRun())
    for (const k of REQUEST) expect(run[k as keyof RunView]).toBe(fresh()[k as keyof RunView])
  })

  it('is pure: the state it was given is not touched, however many events come', () => {
    const start = fresh()
    const snapshot = JSON.stringify(start)
    play(happyRun(), start)
    expect(JSON.stringify(start)).toBe(snapshot)
    // A deep freeze catches a write the JSON comparison could miss (a pushed array element, a sorted array).
    const frozen = deepFreeze(fresh())
    expect(() => play(happyRun(), frozen)).not.toThrow()
  })

  it('a whole run, event by event, ends where the screen expects', () => {
    const run = play(happyRun())
    expect(run.runId).toBe('run-1')
    expect(run.slip.map((r) => [r.tool, r.state, r.stamp])).toEqual([
      ['count_audience', 'done', undefined],
      ['sample_audience', 'done', undefined],
      ['propose_campaign', 'done', 'valid'],
    ])
    expect(run.audiences).toHaveLength(1)
    expect(run.drafts.sms_body?.text).toBe(SMS)
    expect(run.repaired).toBe(0)
    expect(run.proposal?.version).toBe(2)
    expect(run.end).toBe('proposed')
  })
})

function deepFreeze<T>(value: T): T {
  if (value !== null && typeof value === 'object') {
    Object.freeze(value)
    for (const v of Object.values(value)) deepFreeze(v)
  }
  return value
}

describe('outcomeOf (FE4 row 1: the done ends map to the states of the screen)', () => {
  const ended = (end: 'proposed' | 'question' | 'failed' | 'canceled', error?: [string, string]) =>
    play([...(error ? [ev.error(...error)] : []), ev.done(end)])

  it('is running until the done event', () => {
    expect(outcomeOf(play([ev.run(), ev.step(1, 'count_audience', 'start'), ev.audience()]))).toBe('running')
  })

  it('maps the three ends that are not failures', () => {
    expect(outcomeOf(ended('proposed'))).toBe('proposed')
    expect(outcomeOf(ended('question'))).toBe('asked')
    expect(outcomeOf(ended('canceled'))).toBe('canceled')
  })

  // Every code of internal/composer/types.go and runner/execute.go that can end a run.
  it.each([
    ['declined', 'declined'],
    ['invalid_after_repairs', 'invalid'],
    ['crm_unavailable', 'crm_down'],
    ['llm_unavailable', 'llm_down'],
    ['llm_auth', 'llm_auth'],
    ['llm_invalid_request', 'llm_rejected'],
    ['token_budget', 'limits'],
    ['timeout', 'limits'],
    ['turn_budget', 'limits'],
    ['output_limit', 'limits'],
    ['no_proposal', 'unclear'],
    ['unexpected_stop', 'unclear'],
    ['invalid_json', 'unclear'],
    ['internal', 'unclear'],
    ['persist_failed', 'not_saved'],
    ['lease_lost', 'replaced'],
    ['not_draft', 'replaced'],
    ['a_code_from_the_future', 'failed'],
  ] as const)('a failed run with code %s is %s', (code, outcome) => {
    expect(outcomeOf(ended('failed', [code, 'in words']))).toBe(outcome)
  })

  it('a failed run without an error event is still a failure', () => {
    expect(outcomeOf(ended('failed'))).toBe('failed')
  })

  it('the code decides only for a failed run', () => {
    // A stray error event before a proposed end (it cannot happen on the wire) must not change a success into a failure.
    expect(outcomeOf(play([ev.error('declined', 'x'), ev.done('proposed')]))).toBe('proposed')
  })
})
