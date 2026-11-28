import { describe, expect, it } from 'vitest'
import { ApiError, ClientCode } from '@/api'
import { newRun, reduceRun, type RunView } from '@/stores/composeRun'
import { ev } from '@/test/composeFixtures'
import { outcomeNotice, problemNotice, type NoticeContext } from './failures'

const ctx = (over: Partial<NoticeContext> = {}): NoticeContext => ({ who: 'Claude', hasConversation: false, hasSaved: false, crmUp: null, ...over })
const run = (events: Parameters<typeof reduceRun>[1][], kind: 'brief' | 'message' | 'answer' = 'brief'): RunView => events.reduce(reduceRun, newRun(kind, 'x', 0))
const failed = (code: string, message: string, ...before: Parameters<typeof reduceRun>[1][]) => run([...before, ev.error(code, message), ev.done('failed')])
const ids = (n: { actions: Array<{ id: string }> }) => n.actions.map((a) => a.id)
const problem = (status: number, code: string, detail: string, retryAfter?: number) =>
  new ApiError({ status, code, detail }, retryAfter === undefined ? {} : { retryAfter })

describe('outcomeNotice: a run that has nothing to say gets no notice (FE4 row 8)', () => {
  it('while it runs, when it proposed and when it asked', () => {
    expect(outcomeNotice(run([ev.run()]), ctx())).toBeNull()
    expect(outcomeNotice(run([ev.done('proposed')]), ctx())).toBeNull()
    expect(outcomeNotice(run([ev.question(), ev.done('question')]), ctx())).toBeNull()
  })
})

describe('refusal (frame 03): calm, in the stated words, with no retry', () => {
  const declined = () => failed('declined', 'Claude declined this request (a health claim nobody can back up).', ev.step(1, 'count_audience', 'start'))
  const refusal = (kind: 'brief' | 'message' | 'answer') =>
    run([ev.error('declined', 'Claude declined this request (a health claim nobody can back up).'), ev.done('failed')], kind)

  it('is cobalt information, not an alarm, with the stated reason and what was kept', () => {
    const n = outcomeNotice(declined(), ctx())!
    expect(n).toMatchObject({
      tone: 'info',
      title: 'Claude declined this brief',
      text: 'Claude declined this request (a health claim nobody can back up).',
      kept: 'Nothing was drafted, nothing was saved, nothing was sent.',
    })
  })

  it('offers to edit the brief, and no way to retry the same one', () => {
    const n = outcomeNotice(declined(), ctx())!
    expect(n.actions).toEqual([{ id: 'edit_brief', label: 'Edit the brief' }])
  })

  it('is the mock LLM that declined when it was the mock', () => {
    const n = outcomeNotice(declined(), ctx({ who: 'Mock LLM' }))!
    expect(n.title).toBe('Mock LLM declined this brief')
    expect(n.text).toBe('Mock LLM declined this request (a health claim nobody can back up).')
  })

  it('a refused change leaves the draft as it was, and the box to ask again stays where it is', () => {
    const n = outcomeNotice(refusal('message'), ctx({ hasConversation: true, hasSaved: true }))!
    expect(n).toMatchObject({ tone: 'info', title: 'Claude declined this change', kept: 'Your draft is unchanged.' })
    expect(n.actions).toEqual([])
  })

  it('a refused answer says so too', () => {
    expect(outcomeNotice(refusal('answer'), ctx({ hasConversation: true }))!.title).toBe('Claude declined this answer')
  })
})

describe('invalid after repairs (frame 04): which field, by how much, for whom', () => {
  const sms = (n: number) => ({ field: 'sms_body', code: 'too_long_worst_case', message: `sms_body is ${n} characters for the longest first name in this audience (9 characters); the limit is 160` })
  const exhausted = (...extra: Parameters<typeof reduceRun>[1][]) =>
    failed('invalid_after_repairs', 'Claude could not produce a valid proposal after trying again.', ev.audience(1284, 1102, 968), ev.validation(false, 1, [sms(171)]), ev.validation(false, 2, [sms(166)]), ev.validation(false, 3, [sms(163)]), ...extra)

  it('says the field, the length, the limit and the name it is the worst for', () => {
    const n = outcomeNotice(exhausted(), ctx({ hasSaved: true }))!
    expect(n).toMatchObject({
      tone: 'error',
      title: 'Proposal still invalid after 2 repairs',
      text: 'The SMS is 163 characters for the longest first name (9 letters); the limit is 160.',
    })
  })

  it('says what was kept, with the audience that was counted', () => {
    const n = outcomeNotice(exhausted(), ctx({ hasSaved: true }))!
    expect(n.kept).toBe('Nothing was approved or sent, and your saved draft is unchanged. Your brief is kept, and so is the audience that was counted: 1,284 people.')
  })

  it('leaves out the audience when none was counted, and the saved draft when there is none', () => {
    const n = outcomeNotice(failed('invalid_after_repairs', 'x', ev.validation(false, 3, [sms(163)])), ctx())!
    expect(n.kept).toBe('Nothing was approved or sent. Your brief is kept.')
  })

  it('offers to edit the field it failed on and to ask again, when there is a draft to edit', () => {
    const n = outcomeNotice(exhausted(), ctx({ hasSaved: true, hasConversation: true }))!
    expect(n.actions).toEqual([
      { id: 'edit_field', label: 'Edit the SMS', field: 'sms_body', primary: true },
      { id: 'ask_again', label: 'Ask again' },
    ])
  })

  it('has nothing to edit in review when nothing was ever saved, so it only offers another try', () => {
    const n = outcomeNotice(exhausted(), ctx())!
    expect(n.actions).toEqual([{ id: 'ask_again', label: 'Try again', primary: true }])
  })

  it('a run that ran out of repairs on the alternate copy offers to edit that copy, and says which field it was', () => {
    const alt = { field: 'alt_sms_body', code: 'too_long_worst_case', message: 'alt_sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160' }
    const n = outcomeNotice(failed('invalid_after_repairs', 'x', ev.validation(false, 3, [alt])), ctx({ hasSaved: true, hasConversation: true }))!
    expect(n.actions[0]).toMatchObject({ id: 'edit_field', label: 'Edit the alternate SMS', field: 'alt_sms_body' })
    expect(n.text).toBe('The alternate SMS is 171 characters for the longest first name (9 letters); the limit is 160.')
  })

  it('the edit button is named for the field: the subject, the email', () => {
    const subject = { field: 'email_subject', code: 'too_long', message: 'email_subject is 90 characters; the limit is 80' }
    const n = outcomeNotice(failed('invalid_after_repairs', 'x', ev.validation(false, 3, [subject])), ctx({ hasSaved: true, hasConversation: true }))!
    expect(n.actions[0]).toMatchObject({ id: 'edit_field', label: 'Edit the subject', field: 'email_subject' })
    expect(n.text).toBe('The email subject is 90 characters; the limit is 80.')
  })

  it('a failure that is not a length is shown in the server\'s words, with no field to edit', () => {
    const other = { field: 'rule.conditions[0].values[0]', code: 'unknown_value', message: '"Istanbull" is not an allowed value for city' }
    const n = outcomeNotice(failed('invalid_after_repairs', 'x', ev.validation(false, 3, [other])), ctx({ hasSaved: true, hasConversation: true }))!
    expect(n.text).toBe('Audience rule: "Istanbull" is not an allowed value for city.')
    expect(ids(n)).toEqual(['ask_again'])
  })
})

describe('crm unavailable (frame 05): offered a retry, never given one', () => {
  const down = () => failed('crm_unavailable', 'The customer database is not reachable right now. Try again in a moment.', ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'error'))

  it('says what happened and what was kept', () => {
    const n = outcomeNotice(down(), ctx({ crmUp: false }))!
    expect(n).toMatchObject({
      tone: 'error',
      title: "crm isn't answering",
      text: "Claude won't write copy for people it can't count.",
      kept: 'Your brief is kept. Nothing was saved.',
    })
  })

  it('while crm is down the retry is there but not the highlighted action, and the page says it is watching', () => {
    const n = outcomeNotice(down(), ctx({ crmUp: false }))!
    expect(n.actions).toEqual([{ id: 'retry', label: 'Retry now' }, { id: 'system', label: 'Health' }])
    expect(n.status).toBe('Checking crm every 5 s. It is still down.')
  })

  it('once crm is up the retry is the highlighted action, and nothing runs until it is pressed', () => {
    const n = outcomeNotice(down(), ctx({ crmUp: true }))!
    expect(n.actions[0]).toEqual({ id: 'retry', label: 'Retry now', primary: true })
    expect(n.status).toBe("crm is back. Retry when you're ready.")
  })

  it('before the first look at crm it says it is looking', () => {
    expect(outcomeNotice(down(), ctx({ crmUp: null }))!.status).toBe('Checking crm…')
  })

  it('names the mock LLM when it is the mock that will not write', () => {
    expect(outcomeNotice(down(), ctx({ who: 'Mock LLM' }))!.text).toBe("Mock LLM won't write copy for people it can't count.")
  })
})

describe('the AI service (FE4 row 8: each in words, with the next step)', () => {
  it('unreachable: try later; the server\'s own sentence says how soon', () => {
    const n = outcomeNotice(failed('llm_unavailable', 'The AI service is overloaded right now. Try again in a minute.'), ctx())!
    expect(n).toMatchObject({ tone: 'warning', title: "The AI service isn't answering", text: 'The AI service is overloaded right now. Try again in a minute.', kept: 'Your brief is kept. Nothing was saved.' })
    expect(n.actions).toEqual([{ id: 'try_again', label: 'Try again', primary: true }])
  })

  it('credentials: where the key is set, and a try once it is fixed', () => {
    const n = outcomeNotice(failed('llm_auth', 'The AI service rejected our credentials. Ask an administrator to check the API key.'), ctx())!
    expect(n).toMatchObject({ tone: 'error', title: 'The AI service rejected our credentials' })
    expect(n.text).toBe('The AI service rejected our credentials. Ask an administrator to check the API key. The key is ANTHROPIC_API_KEY in .env: check it, restart the api, then try again.')
    expect(ids(n)).toEqual(['try_again'])
  })

  it('a request the service refused is our bug, and says so', () => {
    const n = outcomeNotice(failed('llm_invalid_request', 'The AI service rejected the request. This is a bug on our side; please report it.'), ctx())!
    expect(n).toMatchObject({ tone: 'error', title: 'The AI service rejected the request' })
  })
})

describe('budgets and limits', () => {
  it.each([
    ['timeout', 'That took too long'],
    ['token_budget', 'That needed more AI capacity than one campaign may use'],
    ['turn_budget', "It couldn't finish within its step limit"],
    ['output_limit', 'The answer was cut off'],
  ])('%s is "%s", with the server\'s advice', (code, title) => {
    const n = outcomeNotice(failed(code, 'Try a shorter brief.'), ctx())!
    expect(n).toMatchObject({ tone: 'warning', title, text: 'Try a shorter brief.', kept: 'Your brief is kept. Nothing was saved.' })
    expect(ids(n)).toEqual(['edit_brief', 'try_again'])
  })

  it('a refinement that hit a limit has no brief to edit', () => {
    const n = outcomeNotice(failed('timeout', 'x'), ctx({ hasConversation: true, hasSaved: true }))!
    expect(ids(n)).toEqual(['try_again'])
    expect(n.kept).toBe('Your draft is unchanged.')
  })
})

describe('everything else a run can fail with', () => {
  it.each([
    ['no_proposal', 'No proposal came back'],
    ['unexpected_stop', 'It stopped unexpectedly'],
    ['invalid_json', 'The proposal could not be read'],
    ['internal', 'Something went wrong on our side'],
  ])('%s is "%s"', (code, title) => {
    const n = outcomeNotice(failed(code, 'Try again.'), ctx())!
    expect(n).toMatchObject({ tone: 'error', title, text: 'Try again.' })
    expect(ids(n)).toEqual(['try_again'])
  })

  it('a result that could not be saved says nothing was saved', () => {
    const n = outcomeNotice(failed('persist_failed', 'Claude finished, but the result could not be saved. Try again.'), ctx())!
    expect(n).toMatchObject({ tone: 'error', title: 'Finished, but not saved', kept: 'Nothing was saved. Your brief is kept.' })
  })

  it('a run that was replaced or outdated asks for a reload, not a retry', () => {
    expect(outcomeNotice(failed('lease_lost', 'This run was replaced by a newer one, so its result was discarded.'), ctx())!).toMatchObject({ tone: 'warning', title: 'This run was replaced by a newer one' })
    const n = outcomeNotice(failed('not_draft', 'The campaign was changed while Claude was working, so its proposal was not saved.'), ctx())!
    expect(n.title).toBe('The campaign changed while it was working')
    expect(ids(n)).toEqual(['reload'])
  })

  it('a code from the future is still a failure, in the server\'s words', () => {
    const n = outcomeNotice(failed('a_code_from_the_future', 'It broke in a new way.'), ctx())!
    expect(n).toMatchObject({ tone: 'error', title: "That didn't work", text: 'It broke in a new way.' })
    expect(ids(n)).toEqual(['try_again'])
  })

  it('the mock LLM is not called Claude in any of the server\'s sentences', () => {
    const n = outcomeNotice(failed('persist_failed', 'Claude finished, but the result could not be saved. Try again.'), ctx({ who: 'Mock LLM' }))!
    expect(n.text).toBe('Mock LLM finished, but the result could not be saved. Try again.')
  })
})

describe('stopped (frame 01): a calm note that nothing was saved', () => {
  it('the first run: the brief is kept, nothing was saved', () => {
    const n = outcomeNotice(run([ev.done('canceled')]), ctx())!
    expect(n).toMatchObject({ tone: 'info', title: 'You stopped it', text: 'Stopped. Your brief is kept; nothing was saved.', actions: [] })
  })

  it('a later run says the draft stays at its previous version', () => {
    const n = outcomeNotice(run([ev.done('canceled')], 'message'), ctx({ hasConversation: true, hasSaved: true }))!
    expect(n.text).toBe('Stopped. Your brief is kept; nothing was saved. The draft stays at its previous version.')
  })
})

describe('problemNotice: a refusal before the stream starts', () => {
  it('409 composing: another run holds the campaign, so stop it or wait', () => {
    const n = problemNotice(problem(409, 'composing', 'Claude is already working on this campaign; wait for it to finish'), ctx())
    expect(n).toMatchObject({ tone: 'info', title: 'Claude is already drafting this campaign' })
    expect(n.text).toBe('Another tab or run is working on it. Stop it, or wait: this page checks every few seconds and shows the result when it is done.')
    expect(n.actions).toEqual([{ id: 'stop', label: 'Stop it' }, { id: 'reload', label: 'Reload' }])
  })

  it('409 composing, for the mock', () => {
    expect(problemNotice(problem(409, 'composing', 'x'), ctx({ who: 'Mock LLM' })).title).toBe('Mock LLM is already drafting this campaign')
  })

  it('409 run_limit: no more runs on this campaign, start another', () => {
    const n = problemNotice(problem(409, 'run_limit', 'this campaign has reached its limit of 30 compose runs; start a new campaign'), ctx())
    expect(n).toMatchObject({ tone: 'warning', title: 'This campaign has used all its compose runs', text: 'This campaign has reached its limit of 30 compose runs; start a new campaign.' })
    expect(ids(n)).toEqual(['new_campaign'])
  })

  it('409 not_draft: it was approved or is sending, so Claude cannot change it', () => {
    const n = problemNotice(problem(409, 'not_draft', 'only a draft can be composed'), ctx())
    expect(n).toMatchObject({ tone: 'warning', title: 'This campaign is no longer a draft', text: 'Only a draft can be composed.' })
  })

  it.each([
    ['conversation_exists', 'This campaign already has a conversation', 'Tell Claude what to change in the box below.'],
    ['question_pending', 'Claude is waiting for your answer', 'Answer its question below to go on.'],
    ['no_question', 'There is no question to answer', 'Send a message to change the draft instead.'],
    ['no_conversation', 'There is nothing to refine yet', 'Write the brief first, then press Draft it.'],
  ])('422 %s: the page was out of step with the conversation, and says where to go on', (code, title, text) => {
    const n = problemNotice(problem(422, code, 'the server\'s own sentence'), ctx())
    expect(n).toMatchObject({ tone: 'info', title, text })
    expect(n.actions).toEqual([])
  })

  it('503: the server is busy, and the wait it asked for is said', () => {
    const n = problemNotice(problem(503, 'busy', 'too many compose runs are in progress on this server; try again shortly', 5), ctx())
    expect(n).toMatchObject({ tone: 'warning', title: 'The server is busy drafting for others' })
    expect(n.text).toBe('Too many compose runs are in progress on this server; try again shortly. Try again in 5 s.')
    expect(ids(n)).toEqual(['try_again'])
  })

  it('no connection at all', () => {
    const n = problemNotice(new ApiError({ status: 0, code: ClientCode.Network, detail: 'We could not reach the server. Check your connection and try again.' }), ctx())
    expect(n).toMatchObject({ tone: 'error', title: "We couldn't reach the server", text: 'Check your connection and try again.' })
    expect(ids(n)).toEqual(['try_again'])
  })

  it('a connection that dropped mid-run: the draft may still finish', () => {
    const n = problemNotice(new ApiError({ status: 0, code: ClientCode.StreamEnded, detail: 'x' }), ctx())
    expect(n).toMatchObject({ tone: 'warning', title: 'The connection dropped', text: 'The draft may still finish. This page checks every few seconds; you can also reload it.' })
    expect(n.actions).toEqual([{ id: 'reload', label: 'Reload' }])
  })

  it('a stream that could not be read is the same: the run goes on without us', () => {
    expect(problemNotice(new ApiError({ status: 0, code: ClientCode.BadStream, detail: 'x' }), ctx()).title).toBe('The connection dropped')
  })

  it('404: the campaign is gone', () => {
    const n = problemNotice(problem(404, 'not_found', 'no such campaign'), ctx())
    expect(n).toMatchObject({ tone: 'error', title: 'This campaign no longer exists' })
    expect(ids(n)).toEqual(['new_campaign'])
  })

  it('an answer that is not a problem document is shown without leaking what it was', () => {
    const n = problemNotice(new ApiError({ status: 502, code: ClientCode.UnexpectedResponse, detail: 'Bad Gateway' }), ctx())
    expect(n.text).toBe('The server sent an answer we could not read. Try again in a moment.')
  })

  it('anything else: its detail, and a way to try again', () => {
    const n = problemNotice(problem(500, 'internal', 'the request could not be processed; try again'), ctx())
    expect(n).toMatchObject({ tone: 'error', title: "That didn't start", text: 'the request could not be processed; try again' })
    expect(ids(n)).toEqual(['try_again'])
  })
})
