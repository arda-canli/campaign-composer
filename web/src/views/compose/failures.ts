import { ApiError, ClientCode } from '@/api'
import { format } from '@/motion'
import { outcomeOf, type RunView } from '@/stores/composeRun'
import { problemText } from '@/utils/errors'
import { fieldLabel, issueText, ladderOf, MAX_REPAIRS, parseLength } from './issues'
import { inVoice, type Who } from './voice'

// Every way a compose can end badly, in words: what happened, what was kept, and what to do next
// (the frames 01 to 05 of app-states.html). The wording of the cause is the server's (`message`,
// `detail`): it is written for the marketer. This adds the title, what was kept and the next step.

export type ActionId = 'edit_brief' | 'retry' | 'try_again' | 'edit_field' | 'ask_again' | 'reload' | 'stop' | 'system' | 'new_campaign'

export interface Action {
  id: ActionId
  label: string
  /** The action to take first. At most one. */
  primary?: boolean
  /** `edit_field`: the field of the proposal to open in review. */
  field?: string
}

export interface Notice {
  /** info is cobalt and calm (a refusal is an answer, not an alarm), warning is Signal, error is alarm red. */
  tone: 'info' | 'warning' | 'error'
  title: string
  text: string
  /** What the failure left as it was. */
  kept: string | null
  /** A line about what the page is doing about it (watching crm). */
  status: string | null
  actions: Action[]
}

export interface NoticeContext {
  who: Who
  /** A conversation with Claude exists: a proposal or a question was reached, here or in an earlier visit. */
  hasConversation: boolean
  /** The campaign has a saved draft. */
  hasSaved: boolean
  /** What `/v1/system` last said of the crm; null before the first look. */
  crmUp: boolean | null
}

const notice = (tone: Notice['tone'], title: string, text: string, rest: Partial<Pick<Notice, 'kept' | 'status' | 'actions'>> = {}): Notice => ({
  tone,
  title,
  text,
  kept: rest.kept ?? null,
  status: rest.status ?? null,
  actions: rest.actions ?? [],
})

const sentence = (text: string): string => (text.endsWith('.') ? text : `${text}.`)
const capital = (text: string): string => (text === '' ? text : text[0]!.toUpperCase() + text.slice(1))

/** What a failed run left as it was: the brief on a first try, the draft after that. */
function kept(run: RunView, ctx: NoticeContext): string {
  if (run.kind === 'brief' && !ctx.hasConversation) return 'Your brief is kept. Nothing was saved.'
  return ctx.hasSaved ? 'Your draft is unchanged.' : 'Nothing was saved.'
}

const tryAgain = (primary = true): Action => ({ id: 'try_again', label: 'Try again', ...(primary && { primary }) })

const EDIT_LABEL: Readonly<Record<string, string>> = { sms_body: 'Edit the SMS', email_subject: 'Edit the subject', email_body: 'Edit the email',
  alt_sms_body: 'Edit the alternate SMS',
  alt_email_subject: 'Edit the alternate subject',
  alt_email_body: 'Edit the alternate email',
}

function declined(run: RunView, ctx: NoticeContext, message: string): Notice {
  const what = run.kind === 'brief' ? 'brief' : run.kind === 'message' ? 'change' : 'answer'
  return notice('info', `${ctx.who} declined this ${what}`, message, {
    kept: run.kind === 'brief' ? 'Nothing was drafted, nothing was saved, nothing was sent.' : ctx.hasSaved ? 'Your draft is unchanged.' : 'Nothing was saved.',
    // A refusal is an answer, not a fault: retrying the same words would only be refused again.
    actions: run.kind === 'brief' ? [{ id: 'edit_brief', label: 'Edit the brief' }] : [],
  })
}

/** The cause of an invalid proposal that ran out of repairs, from the last draft's issues. */
function invalidText(run: RunView): string {
  const issue = run.failed.at(-1)?.issues[0]
  if (!issue) return 'The proposal could not be made valid.'
  const length = parseLength(issue)
  if (!length) return sentence(issueText(issue))
  const label = fieldLabel(issue.field)
  const noun = label.toLowerCase().replace(/\bsms\b/, 'SMS')
  const whom = length.longestName === null ? '' : ` for the longest first name (${length.longestName} letters)`
  return `The ${noun} is ${length.chars} characters${whom}; the limit is ${length.limit}.`
}

function invalid(run: RunView, ctx: NoticeContext): Notice {
  const counted = run.audiences.at(-1)?.total
  const keptText =
    `Nothing was approved or sent${ctx.hasSaved ? ', and your saved draft is unchanged' : ''}. Your brief is kept` +
    (counted === undefined ? '.' : `, and so is the audience that was counted: ${format(counted)} people.`)
  const field = ladderOf(run.failed)?.field
  const actions: Action[] = []
  // Review opens on a saved draft. A run that failed saved nothing, so with no draft there is nothing there to edit.
  if (ctx.hasSaved && field !== undefined && EDIT_LABEL[field]) actions.push({ id: 'edit_field', label: EDIT_LABEL[field], field, primary: true })
  const again: Action = { id: 'ask_again', label: ctx.hasConversation ? 'Ask again' : 'Try again' }
  actions.push(actions.length === 0 ? { ...again, primary: true } : again)
  return notice('error', `Proposal still invalid after ${MAX_REPAIRS} repairs`, invalidText(run), { kept: keptText, actions })
}

function crmDown(run: RunView, ctx: NoticeContext): Notice {
  const status = ctx.crmUp === null ? 'Checking crm…' : ctx.crmUp ? "crm is back. Retry when you're ready." : 'Checking crm every 5 s. It is still down.'
  return notice('error', "crm isn't answering", `${ctx.who} won't write copy for people it can't count.`, {
    kept: kept(run, ctx),
    status,
    // The page never re-runs by itself: a run spends model tokens. When crm is back the retry is only offered, and highlighted.
    actions: [{ id: 'retry', label: 'Retry now', ...(ctx.crmUp === true && { primary: true }) }, { id: 'system', label: 'Health' }],
  })
}

const LIMIT_TITLES: Readonly<Record<string, string>> = {
  timeout: 'That took too long',
  token_budget: 'That needed more AI capacity than one campaign may use',
  turn_budget: "It couldn't finish within its step limit",
  output_limit: 'The answer was cut off',
}

const UNCLEAR_TITLES: Readonly<Record<string, string>> = {
  no_proposal: 'No proposal came back',
  unexpected_stop: 'It stopped unexpectedly',
  invalid_json: 'The proposal could not be read',
  internal: 'Something went wrong on our side',
}

/**
 * The notice a finished run needs, or null for one that has nothing to say (still running, a
 * proposal, a question). The server's message is shown in the name of whoever wrote.
 */
export function outcomeNotice(run: RunView, ctx: NoticeContext): Notice | null {
  const outcome = outcomeOf(run)
  if (outcome === 'running' || outcome === 'proposed' || outcome === 'asked') return null
  const code = run.error?.code ?? ''
  const message = inVoice(run.error?.message ?? '', ctx.who)

  switch (outcome) {
    case 'canceled':
      return notice('info', 'You stopped it', `Stopped. Your brief is kept; nothing was saved.${ctx.hasSaved ? ' The draft stays at its previous version.' : ''}`)
    case 'declined':
      return declined(run, ctx, message)
    case 'invalid':
      return invalid(run, ctx)
    case 'crm_down':
      return crmDown(run, ctx)
    case 'llm_down':
      return notice('warning', "The AI service isn't answering", message, { kept: kept(run, ctx), actions: [tryAgain()] })
    case 'llm_auth':
      return notice('error', 'The AI service rejected our credentials', `${message} The key is ANTHROPIC_API_KEY in .env: check it, restart the api, then try again.`, {
        kept: kept(run, ctx),
        actions: [tryAgain()],
      })
    case 'llm_rejected':
      return notice('error', 'The AI service rejected the request', message, { kept: kept(run, ctx), actions: [tryAgain()] })
    case 'limits':
      return notice('warning', LIMIT_TITLES[code] ?? 'It hit a limit', message, {
        kept: kept(run, ctx),
        actions: run.kind === 'brief' && !ctx.hasConversation ? [{ id: 'edit_brief', label: 'Edit the brief' }, tryAgain()] : [tryAgain()],
      })
    case 'unclear':
      return notice('error', UNCLEAR_TITLES[code] ?? 'No usable proposal came back', message, { kept: kept(run, ctx), actions: [tryAgain()] })
    case 'not_saved':
      return notice('error', 'Finished, but not saved', message, { kept: 'Nothing was saved. Your brief is kept.', actions: [tryAgain()] })
    case 'replaced':
      return notice('warning', code === 'lease_lost' ? 'This run was replaced by a newer one' : 'The campaign changed while it was working', message, {
        actions: [{ id: 'reload', label: 'Reload', primary: true }],
      })
    case 'failed':
      return notice('error', "That didn't work", message, { kept: kept(run, ctx), actions: [tryAgain()] })
  }
}

/**
 * The notice for a compose that never produced a run: the server refused it before the stream began
 * (409, 422, 503, ...), or the connection broke. These say what the page will do next, because for
 * a dropped connection or a run held elsewhere the run may still finish without us.
 */
export function problemNotice(error: ApiError, ctx: NoticeContext): Notice {
  const detail = error.problem.detail ?? ''
  switch (error.code) {
    case 'composing':
      return notice('info', `${ctx.who} is already drafting this campaign`, 'Another tab or run is working on it. Stop it, or wait: this page checks every few seconds and shows the result when it is done.', {
        actions: [{ id: 'stop', label: 'Stop it' }, { id: 'reload', label: 'Reload' }],
      })
    case 'run_limit':
      return notice('warning', 'This campaign has used all its compose runs', sentence(capital(detail)), { actions: [{ id: 'new_campaign', label: 'New campaign', primary: true }] })
    case 'not_draft':
      return notice('warning', 'This campaign is no longer a draft', sentence(capital(detail)), { actions: [{ id: 'new_campaign', label: 'New campaign' }] })
    case 'busy':
    case 'shutting_down': {
      const wait = error.retryAfter === undefined ? '' : ` Try again in ${error.retryAfter} s.`
      return notice('warning', 'The server is busy drafting for others', `${sentence(capital(detail))}${wait}`, { actions: [tryAgain()] })
    }
    // The page and the server disagree about where the conversation is (a reload forgets a question, say). Not a fault: it says where to go on.
    case 'conversation_exists':
      return notice('info', 'This campaign already has a conversation', `Tell ${ctx.who} what to change in the box below.`)
    case 'question_pending':
      return notice('info', `${ctx.who} is waiting for your answer`, 'Answer its question below to go on.')
    case 'no_question':
      return notice('info', 'There is no question to answer', 'Send a message to change the draft instead.')
    case 'no_conversation':
      return notice('info', 'There is nothing to refine yet', 'Write the brief first, then press Draft it.')
    case ClientCode.Network:
      return notice('error', "We couldn't reach the server", 'Check your connection and try again.', { actions: [tryAgain()] })
    case ClientCode.StreamEnded:
    case ClientCode.BadStream:
      return notice('warning', 'The connection dropped', 'The draft may still finish. This page checks every few seconds; you can also reload it.', { actions: [{ id: 'reload', label: 'Reload' }] })
    case 'not_found':
      return notice('error', 'This campaign no longer exists', 'It may have been removed. Start a new campaign from your brief.', { actions: [{ id: 'new_campaign', label: 'New campaign', primary: true }] })
  }
  return notice('error', "That didn't start", problemText(error), { actions: [tryAgain()] })
}
