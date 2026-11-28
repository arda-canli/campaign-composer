import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type Campaign, type ComposeEvent, type ComposeRequest, type Funnel, type Sample } from '@/api'
import { format } from '@/motion'
import { problemText } from '@/utils/errors'
import { fromProposal, fromSaved, type ProposalView } from '@/views/compose/proposal'
import { newRun, outcomeOf, reduceRun, type RequestKind, type RunView } from './composeRun'
import { cancelSchedule as cancelScheduleOf } from './unschedule'

/** What the server limits a brief, a message and an answer to (the compose route and POST /v1/campaigns), in characters. */
export const MAX_TEXT = 1000

/** The funnel and the sample are read after the proposal, so each has a state of its own and a failure of one hides nothing else. */
export interface Insight<T> {
  status: 'idle' | 'loading' | 'ready' | 'error'
  data: T | null
  error: ApiError | null
  /** The version of the draft it was read for, so an answer for an older one is never shown against a newer. */
  version: number | null
}
const idle = <T>(): Insight<T> => ({ status: 'idle', data: null, error: null, version: null })

const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))
/** What the page says when a run it did not start holds the campaign: the same words as the server's refusal of a second run. */
const heldElsewhere = (): ApiError => new ApiError({ status: 409, code: 'composing', detail: 'a compose run holds this campaign' })
const requestBody = (kind: RequestKind, text: string): ComposeRequest => (kind === 'brief' ? { brief: text } : kind === 'message' ? { message: text } : { answer: text })

/** Why a brief cannot be sent, or null. Counted in characters, as the server counts them (a character outside the BMP is one). */
function briefProblem(text: string): string | null {
  if (text === '') return 'Write one sentence about who should hear from you and why.'
  const n = Array.from(text).length
  return n > MAX_TEXT ? `The brief is ${format(n)} characters; the limit is ${format(MAX_TEXT)}.` : null
}

/**
 * The compose screen's data (FE4): the campaign, this session's runs and what the screen shows of
 * them, the saved draft after a reload, and the insight read around the proposal. A run's events are
 * folded into screen state by `reduceRun`, which is pure; this store does the I/O around it: it
 * starts the stream, reads it to the end, stops it, and recovers when it is cut.
 *
 * It never starts a run by itself. Every run spends model tokens, so a run starts only when a
 * person asks (Draft it, Send, Retry), and a stream that is cut is recovered by reading the
 * campaign, not by sending the request again.
 */
export const useComposeStore = defineStore('compose', () => {
  // --- the campaign
  const campaignId = ref<string | null>(null)
  const campaign = ref<Campaign | null>(null)
  const loadStatus = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const loadError = ref<ApiError | null>(null)
  const creating = ref(false)

  // --- what the marketer is writing, kept here so a refused request does not lose it
  const brief = ref('')
  const briefError = ref<string | null>(null)
  const refineText = ref('')
  const answerText = ref('')

  // --- this session's runs, oldest first, and what a reload found saved
  const runs = ref<RunView[]>([])
  const saved = ref<ProposalView | null>(null)
  const inFlight = ref(false)
  /** The server has a conversation for this campaign, whatever this page has seen (a 422 said so). */
  const serverConversation = ref(false)
  /** Claude is waiting for an answer to a question this page does not have (a 422 said so). */
  const questionLost = ref(false)

  // --- what the page itself has to say
  const problem = ref<ApiError | null>(null)
  /** The stream ended without its `done`: the run may still be going at the server. */
  const cut = ref(false)
  /** Another tab or run holds the campaign. */
  const elsewhere = ref(false)
  const stopping = ref(false)
  const stopError = ref<string | null>(null)

  const funnel = ref<Insight<Funnel>>(idle())
  const sample = ref<Insight<Sample>>(idle())
  const cancelling = ref(false)
  /** Why the last cancel of a schedule did not go through. */
  const scheduleError = ref<string | null>(null)

  // Not state: nothing renders from these.
  let controller: AbortController | null = null
  let lastRequest: { kind: RequestKind; text: string } | null = null
  /** The page left while a run was streaming, so what it holds is half a run. */
  let abandoned = false
  let insightGeneration = 0

  const last = computed(() => runs.value.at(-1) ?? null)
  const streaming = computed(() => inFlight.value)
  const recovering = computed(() => cut.value || elsewhere.value)
  /** The campaign waits for its time (D-023): nothing can be asked of Claude until the schedule is cancelled. */
  const scheduled = computed(() => campaign.value?.status === 'scheduled')
  const sendAt = computed(() => (scheduled.value ? (campaign.value?.send_at ?? null) : null))

  /** The latest proposal of a run of this session, else the draft a reload found. */
  const proposal = computed<ProposalView | null>(() => {
    const run = runs.value.findLast((r) => r.proposal !== null)
    return run?.proposal ? fromProposal(run.proposal) : saved.value
  })
  const hasSaved = computed(() => proposal.value !== null)
  const hasConversation = computed(() => serverConversation.value || saved.value !== null || runs.value.some((r) => r.end === 'proposed' || r.end === 'question'))
  const questionOpen = computed(() => questionLost.value || (last.value !== null && outcomeOf(last.value) === 'asked'))

  function forget(): void {
    controller?.abort()
    controller = null
    runs.value = []
    saved.value = null
    inFlight.value = false
    serverConversation.value = false
    questionLost.value = false
    problem.value = null
    cut.value = false
    elsewhere.value = false
    stopping.value = false
    stopError.value = null
    funnel.value = idle()
    sample.value = idle()
    lastRequest = null
    abandoned = false
    insightGeneration++
  }

  function openNew(prefill = ''): void {
    forget()
    campaignId.value = null
    campaign.value = null
    loadStatus.value = 'idle'
    loadError.value = null
    brief.value = prefill
    briefError.value = null
    refineText.value = ''
    answerText.value = ''
  }

  async function createCampaign(text: string): Promise<string | null> {
    const body = text.trim()
    briefError.value = briefProblem(body)
    if (briefError.value) return null
    // The brief of a campaign cannot be changed, so the same brief is the same campaign (a retry), and an edited one is a new one.
    if (campaign.value?.brief === body) return campaign.value.id
    creating.value = true
    try {
      const made = await api.createCampaign(body)
      forget()
      campaign.value = made
      campaignId.value = made.id
      loadStatus.value = 'ready'
      loadError.value = null
      return made.id
    } catch (e) {
      const error = asApiError(e)
      briefError.value = error.problem.errors?.[0]?.message ?? problemText(error)
      return null
    } finally {
      creating.value = false
    }
  }

  /**
   * What a campaign shows as the server has it now: held by a run elsewhere, or its saved draft with
   * the server's own check of it, or nothing to show but the brief.
   */
  async function settle(c: Campaign): Promise<void> {
    if (c.composing) {
      elsewhere.value = true
      problem.value ??= heldElsewhere()
      return
    }
    elsewhere.value = false
    if (!c.rule || c.rule.conditions.length === 0) {
      saved.value = null
      return
    }
    // A check the crm could not answer leaves the draft without the numbers it would have given: it never invents them.
    // A scheduled campaign is read-only: the server refuses its check, so none is asked for.
    const check = c.status === 'scheduled' ? null : await api.checkCampaign(c.id, {}).catch(() => null)
    if (campaignId.value !== c.id) return
    saved.value = fromSaved(c, check)
    await loadInsights()
  }

  async function open(id: string): Promise<void> {
    // The route changes under a run that has just begun (/app/new to /app/c/:id/compose), and the screen comes back after a visit elsewhere.
    if (campaignId.value === id && campaign.value !== null && !abandoned) return
    forget()
    campaignId.value = id
    campaign.value = null
    loadStatus.value = 'loading'
    loadError.value = null
    try {
      const got = await api.getCampaign(id)
      if (campaignId.value !== id) return
      campaign.value = got
      brief.value = got.brief
      loadStatus.value = 'ready'
      await settle(got)
    } catch (e) {
      if (campaignId.value !== id) return
      loadError.value = asApiError(e)
      loadStatus.value = 'error'
    }
  }

  /** Reads the campaign again: the Reload of a dropped connection, and what the page does every few seconds while a run is held elsewhere. */
  async function refresh(): Promise<void> {
    const id = campaignId.value
    if (!id) return
    let got: Campaign
    try {
      got = await api.getCampaign(id)
    } catch {
      return // the connection is still down: stay as we are
    }
    if (campaignId.value !== id) return
    campaign.value = got
    if (got.composing) {
      if (!cut.value) {
        elsewhere.value = true
        problem.value ??= heldElsewhere()
      }
      return
    }
    // The run is over. What it left is what the campaign has, and this page's half of it is stale.
    cut.value = false
    elsewhere.value = false
    problem.value = null
    runs.value = []
    await settle(got)
  }

  const replaceLast = (run: RunView): void => {
    runs.value = [...runs.value.slice(0, -1), run]
  }
  const apply = (event: ComposeEvent): void => {
    const run = runs.value.at(-1)
    if (run) replaceLast(reduceRun(run, event))
  }

  async function compose(kind: RequestKind, text: string): Promise<void> {
    const id = campaignId.value
    const body = text.trim()
    if (!id || inFlight.value || body === '' || scheduled.value) return

    lastRequest = { kind, text: body }
    problem.value = null
    cut.value = false
    elsewhere.value = false
    questionLost.value = false
    stopError.value = null
    abandoned = false
    inFlight.value = true
    runs.value = [...runs.value, newRun(kind, body, Date.now())]
    const own = new AbortController()
    controller = own
    let events = 0

    try {
      for await (const event of api.composeStream(id, requestBody(kind, body), own.signal)) {
        events++
        apply(event)
        // The text has been taken, so the box can be emptied: a request the server refused keeps it.
        if (event.type === 'run') {
          if (kind === 'message') refineText.value = ''
          if (kind === 'answer') answerText.value = ''
        }
      }
    } catch (e) {
      conclude(asApiError(e), events > 0)
    } finally {
      if (controller === own) controller = null
      inFlight.value = false
      stopping.value = false
    }

    // Leaving the screen aborts the read; the run goes on at the server and the page reads the campaign when it is back.
    if (own.signal.aborted) return
    const run = last.value
    if (run && run.end === null && !cut.value && problem.value === null) cut.value = true
    if (run && outcomeOf(run) === 'proposed') {
      saved.value = null
      void loadInsights()
    }
  }

  /** What a stream that threw means: refused before it began, or cut once it had. */
  function conclude(error: ApiError, started: boolean): void {
    if (started || error.code === ClientCode.StreamEnded || error.code === ClientCode.BadStream) {
      const run = last.value
      // The server said how the run failed and the connection went before its `done`: the run failed, as it said.
      if (run && run.error && run.end === null) {
        apply({ type: 'done', end: 'failed' })
        return
      }
      cut.value = true
      problem.value = error
      return
    }
    // Nothing began, so the turn it would have been is not left in the thread.
    runs.value = runs.value.slice(0, -1)
    if (error.code === 'scheduled') {
      // Scheduled while this page was open: the page says so as it says it for any scheduled campaign, by reading it again.
      problem.value = null
      void refresh()
      return
    }
    problem.value = error
    switch (error.code) {
      case 'composing':
        elsewhere.value = true
        break
      case 'conversation_exists':
        serverConversation.value = true
        break
      case 'question_pending':
        serverConversation.value = true
        questionLost.value = true
        break
    }
  }

  async function refine(): Promise<void> {
    await compose('message', refineText.value)
  }

  async function answer(): Promise<void> {
    await compose('answer', answerText.value)
  }

  /** Runs the last request again, because a person pressed Retry. Never called by the store itself. */
  async function retry(): Promise<void> {
    if (lastRequest) await compose(lastRequest.kind, lastRequest.text)
  }

  async function stop(): Promise<void> {
    const id = campaignId.value
    if (!id || stopping.value || (!inFlight.value && !elsewhere.value)) return
    stopping.value = true
    stopError.value = null
    try {
      await api.cancelCompose(id)
      // The run ends on its own stream, which is what clears `stopping`. With no stream (a run held elsewhere) there is nothing to wait for.
      if (!inFlight.value) stopping.value = false
    } catch (e) {
      const error = asApiError(e)
      // 409: no run is live any more. It ended between the press and the request, which is what was asked for.
      if (error.status !== 409) stopError.value = `The run could not be stopped: ${problemText(error)}`
      stopping.value = false
    }
  }

  /** Takes a scheduled campaign back to a draft, so it can be refined again. */
  async function cancelSchedule(): Promise<void> {
    const id = campaignId.value
    const c = campaign.value
    if (!id || !c || cancelling.value || c.status !== 'scheduled') return
    cancelling.value = true
    scheduleError.value = null
    try {
      const result = await cancelScheduleOf(id, c.version)
      if (campaignId.value !== id) return
      if (result.kind === 'failed') {
        scheduleError.value = problemText(result.error)
        return
      }
      // Whatever it is now (a draft again, or already sending) is what the page reads and shows.
      if (result.campaign) {
        campaign.value = result.campaign
        await settle(result.campaign)
      } else {
        await refresh()
      }
    } finally {
      cancelling.value = false
    }
  }

  /** Reads the funnel and the sample of the draft that is on screen. Each fails on its own. */
  async function loadInsights(): Promise<void> {
    const id = campaignId.value
    const p = proposal.value
    if (!id || !p || p.rule.conditions.length === 0) return
    const generation = ++insightGeneration
    const version = p.version
    funnel.value = { ...idle<Funnel>(), status: 'loading', version }
    sample.value = { ...idle<Sample>(), status: 'loading', version }
    const [f, s] = await Promise.allSettled([api.getFunnel(id), api.getSample(id, 5)])
    // A newer draft (or another campaign) has been asked about since: this answer is for something no longer on screen.
    if (generation !== insightGeneration) return
    funnel.value = f.status === 'fulfilled' ? { status: 'ready', data: f.value, error: null, version } : { status: 'error', data: null, error: asApiError(f.reason), version }
    sample.value = s.status === 'fulfilled' ? { status: 'ready', data: s.value, error: null, version } : { status: 'error', data: null, error: asApiError(s.reason), version }
  }

  /** The screen is going. A run that is streaming goes on at the server. */
  function leave(): void {
    // Whatever is on the page may be out of date by the time it is back (a review edits the draft), so the page reads the campaign again.
    abandoned = true
    controller?.abort()
  }

  return {
    campaignId, campaign, loadStatus, loadError, creating,
    brief, briefError, refineText, answerText,
    runs, saved, problem, cut, elsewhere, stopping, stopError, funnel, sample, cancelling, scheduleError,
    last, streaming, recovering, scheduled, sendAt, proposal, hasSaved, hasConversation, questionOpen,
    openNew, createCampaign, open, refresh, compose, refine, answer, retry, stop, cancelSchedule, loadInsights, leave,
  }
})
