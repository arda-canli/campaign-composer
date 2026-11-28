import { ApiError, ClientCode } from '@/api'
import { format } from '@/motion'
import { outcomeOf, type RunView } from '@/stores/composeRun'
import { problemText } from '@/utils/errors'
import { fieldLabel, issueText, ladderOf, MAX_REPAIRS, parseLength } from './issues'
import { m, serverProblemText, serverRunMessage } from './messages'
import { inVoice, whoName, type Who } from './voice'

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
  const n = m().notice
  if (run.kind === 'brief' && !ctx.hasConversation) return n.keptBrief
  return ctx.hasSaved ? n.draftUnchanged : n.nothingSaved
}

const tryAgain = (primary = true): Action => ({ id: 'try_again', label: m().notice.actions.retry, ...(primary && { primary }) })

function declined(run: RunView, ctx: NoticeContext, message: string): Notice {
  const what = run.kind === 'brief' ? 'brief' : run.kind === 'message' ? 'change' : 'answer'
  const n = m().notice
  return notice('info', n.declinedTitle(whoName(ctx.who), what), message, {
    kept: run.kind === 'brief' ? n.nothingDrafted : ctx.hasSaved ? n.draftUnchanged : n.nothingSaved,
    // A refusal is an answer, not a fault: retrying the same words would only be refused again.
    actions: run.kind === 'brief' ? [{ id: 'edit_brief', label: n.actions.editBrief }] : [],
  })
}

/** The cause of an invalid proposal that ran out of repairs, from the last draft's issues. */
function invalidText(run: RunView): string {
  const issue = run.failed.at(-1)?.issues[0]
  if (!issue) return m().issue.cannotFix
  const length = parseLength(issue)
  if (!length) return sentence(issueText(issue))
  return m().issue.cause(fieldLabel(issue.field), length.chars, length.limit, length.longestName)
}

function invalid(run: RunView, ctx: NoticeContext): Notice {
  const counted = run.audiences.at(-1)?.total
  const n = m().notice
  const keptText = n.keptInvalid(ctx.hasSaved, counted === undefined ? null : format(counted))
  const field = ladderOf(run.failed)?.field
  const actions: Action[] = []
  // Review opens on a saved draft. A run that failed saved nothing, so with no draft there is nothing there to edit.
  const editLabel = field === undefined ? undefined : n.actions.edit[field]
  if (ctx.hasSaved && field !== undefined && editLabel) actions.push({ id: 'edit_field', label: editLabel, field, primary: true })
  const again: Action = { id: 'ask_again', label: ctx.hasConversation ? n.actions.askAgain : n.actions.retry }
  actions.push(actions.length === 0 ? { ...again, primary: true } : again)
  return notice('error', n.invalidTitle(MAX_REPAIRS), invalidText(run), { kept: keptText, actions })
}

function crmDown(run: RunView, ctx: NoticeContext): Notice {
  const n = m().notice
  const status = ctx.crmUp === null ? n.crmChecking : ctx.crmUp ? n.crmBack : n.crmDown
  return notice('error', n.crmTitle, n.crmText(whoName(ctx.who)), {
    kept: kept(run, ctx),
    status,
    // The page never re-runs by itself: a run spends model tokens. When crm is back the retry is only offered, and highlighted.
    actions: [{ id: 'retry', label: n.actions.retryNow, ...(ctx.crmUp === true && { primary: true }) }, { id: 'system', label: n.actions.health }],
  })
}

/**
 * The notice a finished run needs, or null for one that has nothing to say (still running, a
 * proposal, a question). The server's message is shown in the name of whoever wrote.
 */
export function outcomeNotice(run: RunView, ctx: NoticeContext): Notice | null {
  const outcome = outcomeOf(run)
  if (outcome === 'running' || outcome === 'proposed' || outcome === 'asked') return null
  const code = run.error?.code ?? ''
  const who = whoName(ctx.who)
  // In Turkish the code picks the sentence; a code or wording this build does not know shows the server's own.
  const message = serverRunMessage(code, run.error?.message ?? '', who) ?? inVoice(run.error?.message ?? '', ctx.who)
  const n = m().notice

  switch (outcome) {
    case 'canceled':
      return notice('info', n.canceled, n.canceledText(ctx.hasSaved))
    case 'declined':
      return declined(run, ctx, message)
    case 'invalid':
      return invalid(run, ctx)
    case 'crm_down':
      return crmDown(run, ctx)
    case 'llm_down':
      return notice('warning', n.llmDown, message, { kept: kept(run, ctx), actions: [tryAgain()] })
    case 'llm_auth':
      return notice('error', n.llmAuth, n.llmAuthText(message), {
        kept: kept(run, ctx),
        actions: [tryAgain()],
      })
    case 'llm_rejected':
      return notice('error', n.llmRejected, message, { kept: kept(run, ctx), actions: [tryAgain()] })
    case 'limits':
      return notice('warning', Object.hasOwn(n.limitTitles, code) ? n.limitTitles[code]! : n.limitFallback, message, {
        kept: kept(run, ctx),
        actions: run.kind === 'brief' && !ctx.hasConversation ? [{ id: 'edit_brief', label: n.actions.editBrief }, tryAgain()] : [tryAgain()],
      })
    case 'unclear':
      return notice('error', Object.hasOwn(n.unclearTitles, code) ? n.unclearTitles[code]! : n.unclearFallback, message, { kept: kept(run, ctx), actions: [tryAgain()] })
    case 'not_saved':
      return notice('error', n.notSaved, message, { kept: n.notSavedBrief, actions: [tryAgain()] })
    case 'replaced':
      return notice('warning', code === 'lease_lost' ? n.replacedLease : n.replacedOther, message, {
        actions: [{ id: 'reload', label: n.actions.reload, primary: true }],
      })
    case 'failed':
      return notice('error', n.failed, message, { kept: kept(run, ctx), actions: [tryAgain()] })
  }
}

/**
 * The notice for a compose that never produced a run: the server refused it before the stream began
 * (409, 422, 503, ...), or the connection broke. These say what the page will do next, because for
 * a dropped connection or a run held elsewhere the run may still finish without us.
 */
export function problemNotice(error: ApiError, ctx: NoticeContext): Notice {
  const detail = error.problem.detail ?? ''
  const p = m().notice.problem
  const a = m().notice.actions
  const who = whoName(ctx.who)
  // The server writes these details in English; in Turkish the code picks the sentence.
  const said = () => serverProblemText(error.code) ?? sentence(capital(detail))
  switch (error.code) {
    case 'composing':
      return notice('info', p.composingTitle(who), p.composingText, { actions: [{ id: 'stop', label: a.stopIt }, { id: 'reload', label: a.reload }] })
    case 'run_limit':
      return notice('warning', p.runLimitTitle, said(), {
        actions: [{ id: 'new_campaign', label: a.newCampaign, primary: true }],
      })
    case 'not_draft':
      return notice('warning', p.notDraftTitle, said(), { actions: [{ id: 'new_campaign', label: a.newCampaign }] })
    case 'busy':
    case 'shutting_down': {
      const wait = error.retryAfter === undefined ? p.busyRetry : p.busyWait(error.retryAfter)
      return notice('warning', p.busyTitle, `${said()}${wait}`, { actions: [tryAgain()] })
    }
    // The page and the server disagree about where the conversation is (a reload forgets a question, say). Not a fault: it says where to go on.
    case 'conversation_exists':
      return notice('info', p.conversationExistsTitle, p.conversationExistsText(who))
    case 'question_pending':
      return notice('info', p.questionPendingTitle(who), p.questionPendingText)
    case 'no_question':
      return notice('info', p.noQuestionTitle, p.noQuestionText)
    case 'no_conversation':
      return notice('info', p.noConversationTitle, p.noConversationText)
    case ClientCode.Network:
      return notice('error', p.networkTitle, p.networkText, { actions: [tryAgain()] })
    case ClientCode.StreamEnded:
    case ClientCode.BadStream:
      return notice('warning', p.droppedTitle, p.droppedText, { actions: [{ id: 'reload', label: a.reload }] })
    case 'not_found':
      return notice('error', p.notFoundTitle, p.notFoundText, { actions: [{ id: 'new_campaign', label: a.newCampaign, primary: true }] })
  }
  return notice('error', p.fallbackTitle, problemText(error), { actions: [tryAgain()] })
}
