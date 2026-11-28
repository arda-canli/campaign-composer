import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type Campaign, type CampaignStatus, type Channel, type Check, type LiveHandle, type LiveState, type Snapshot } from '@/api'
import { isAbort } from '@/api/problem'
import { common } from '@/i18n'
import { problemText } from '@/utils/errors'
import { m } from '@/views/approve/messages'
import { issueText, warningText } from '@/views/review/serverText'
import { cancelSchedule as cancelScheduleOf } from './unschedule'

/**
 * Why the signature did not go through, in the cases the screen words differently. `invalid`: the
 * server found the campaign not approvable, and `items` are its reasons. `conflict`: the draft moved
 * on. `composing`: Claude holds it. `unavailable`: nothing is known to have been approved, so it can be
 * tried again. `missing`: the campaign is gone. `send_at`: the server refused the time of a schedule
 * (out of range, or not a time); `message` is its own sentence.
 */
export type ApprovalProblem =
  | { kind: 'invalid'; items: string[] }
  | { kind: 'conflict' }
  | { kind: 'composing' }
  | { kind: 'unavailable'; readonly message: string }
  | { kind: 'send_at'; message: string }
  | { kind: 'missing' }

/** One line of the press's log, newest first. `at` is the server's time for what happened. */
export interface LogLine {
  id: number
  at: string
  /** Said in the language on screen when it is read, so a switch re-words the log. */
  readonly text: string
  kind: '' | 'human' | 'ok' | 'err'
}

/** One channel of the press, as its conveyor shows it. */
export interface PressChannel {
  total: number
  /** Handled: everything that is no longer waiting or in flight. */
  sent: number
  paused: boolean
  pausedUntil: string | null
  done: boolean
}

const CHANNELS: readonly Channel[] = ['sms', 'email']
const label = (channel: Channel): string => common().channel[channel]
const MAX_LOG = 50

const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))

function whereTo(status: CampaignStatus): 'live' | 'report' | null {
  if (status === 'approving' || status === 'sending') return 'live'
  if (status === 'completed' || status === 'failed') return 'report'
  return null
}

/** An `unavailable` problem whose sentence is worded when it is read, so it follows a language switch. */
const unavailable = (say: () => string): ApprovalProblem => ({
  kind: 'unavailable',
  get message() {
    return say()
  },
})

const sumOf = (counts: Record<string, number>): number => Object.values(counts).reduce((n, v) => n + v, 0)

/**
 * The sign-off screen's data (FE5): the campaign as it is now with the server's check of it, the
 * signature (a versioned POST that carries no name: the server records the signed-in user), every way
 * the server can refuse it, and, once it is accepted, the live stream of this campaign that feeds the
 * press. Nothing here is simulated: the meters are the server's counts, the log is what its snapshots
 * said happened.
 */
export const useApprovalStore = defineStore('approval', () => {
  const campaignId = ref<string | null>(null)
  const campaign = ref<Campaign | null>(null)
  const loadStatus = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const loadError = ref<ApiError | null>(null)

  const check = ref<Check | null>(null)
  const checkState = ref<'idle' | 'pending' | 'error'>('idle')
  const checkError = ref<ApiError | null>(null)

  const problem = ref<ApprovalProblem | null>(null)
  const signing = ref(false)
  /** This page got the 202: the campaign is the server's approving one, and the press is running. */
  const approvedHere = ref(false)
  /** This page got the 202 of a schedule: the campaign waits for its time, and there is no press yet (D-023). */
  const scheduledHere = ref(false)
  const cancelling = ref(false)
  const held = ref(false)
  const redirect = ref<'live' | 'report' | null>(null)

  const snapshot = ref<Snapshot | null>(null)
  const liveState = ref<LiveState | null>(null)
  const log = ref<LogLine[]>([])

  // Not state: nothing renders from these.
  let epoch = 0
  let checkSeq = 0
  let controller: AbortController | null = null
  let handle: LiveHandle | null = null
  let lines = 0
  // What the log has already said, so a snapshot that repeats the state (a heartbeat does) says nothing twice.
  let said = { queued: false, ended: false, paused: { sms: false, email: false } }

  const composing = computed(() => held.value)
  /** The campaign waits for its time: read-only, and the way back is to cancel the schedule. */
  const scheduled = computed(() => campaign.value?.status === 'scheduled')
  const sendAt = computed(() => (scheduled.value ? (campaign.value?.send_at ?? null) : null))

  // The server's own warnings say when there is nothing to approve yet; its issues say what is wrong.
  const blockers = computed<string[]>(() => {
    const out: string[] = []
    const add = (message: string) => {
      if (!out.includes(message)) out.push(message)
    }
    if (check.value && !check.value.ok) check.value.issues.forEach((i) => add(issueText(i)))
    check.value?.warnings.filter((w) => w.code === 'no_rule' || w.code === 'no_copy').forEach((w) => add(warningText(w)))
    if (problem.value?.kind === 'invalid') problem.value.items.forEach(add)
    return out
  })
  const canSign = computed(
    () => campaign.value?.status === 'draft' && check.value?.ok === true && blockers.value.length === 0 && !held.value && !signing.value && !approvedHere.value,
  )

  /** The people a channel reaches, as the server counted them: what the press is waiting to send before the first snapshot. */
  function reach(channel: Channel): number {
    const c = campaign.value
    if (!c?.channels.includes(channel)) return 0
    const a = check.value?.audience ?? c.audience
    return a ? a[channel] : 0
  }
  const press = computed<Record<Channel, PressChannel>>(() => {
    const s = snapshot.value
    const of = (channel: Channel): PressChannel => {
      if (!s) return { total: reach(channel), sent: 0, paused: false, pausedUntil: null, done: false }
      const counts = s.counts[channel]
      const total = sumOf(counts)
      const pacing = s.pacing?.[channel]
      return {
        total: total > 0 ? total : reach(channel),
        sent: total - counts.queued - counts.sending,
        paused: pacing?.paused ?? false,
        pausedUntil: pacing?.paused_until ?? null,
        done: s.status === 'completed' || s.status === 'failed',
      }
    }
    return { sms: of('sms'), email: of('email') }
  })

  // --- loading

  function forget(): void {
    controller?.abort()
    controller = null
    handle?.close()
    handle = null
    checkSeq++
    epoch++
    campaign.value = null
    check.value = null
    checkState.value = 'idle'
    checkError.value = null
    problem.value = null
    signing.value = false
    approvedHere.value = false
    scheduledHere.value = false
    cancelling.value = false
    held.value = false
    redirect.value = null
    snapshot.value = null
    liveState.value = null
    log.value = []
    loadError.value = null
    said = { queued: false, ended: false, paused: { sms: false, email: false } }
  }

  function install(got: Campaign): void {
    campaign.value = got
    held.value = got.composing
  }

  async function runCheck(): Promise<void> {
    const id = campaignId.value
    if (!id || held.value) return
    controller?.abort()
    const own = new AbortController()
    controller = own
    const seq = ++checkSeq
    checkState.value = 'pending'
    try {
      // An empty edit: the server's check of the draft as it is saved now.
      const got = await api.checkCampaign(id, {}, own.signal)
      if (seq !== checkSeq) return
      check.value = got
      checkState.value = 'idle'
      checkError.value = null
    } catch (e) {
      if (isAbort(e) || seq !== checkSeq) return
      const error = asApiError(e)
      if (error.status === 409) {
        checkState.value = 'idle'
        await explainConflict(error)
        return
      }
      checkState.value = 'error'
      checkError.value = error
    } finally {
      if (controller === own) controller = null
    }
  }

  async function open(id: string): Promise<void> {
    forget()
    campaignId.value = id
    loadStatus.value = 'loading'
    const mine = epoch
    let got: Campaign
    try {
      got = await api.getCampaign(id)
    } catch (e) {
      if (mine !== epoch) return
      loadError.value = asApiError(e)
      loadStatus.value = 'error'
      return
    }
    if (mine !== epoch) return
    install(got)
    loadStatus.value = 'ready'
    const where = whereTo(got.status)
    if (where) {
      redirect.value = where
      return
    }
    // A scheduled campaign is read-only: the server refuses its check, so there is none to ask for.
    if (got.status === 'scheduled') return
    await runCheck()
  }

  /** Takes the campaign as it is now and checks it again: what the page does after a conflict, when a person presses Reload. */
  async function reload(): Promise<void> {
    const id = campaignId.value
    if (!id) return
    const mine = epoch
    try {
      const got = await api.getCampaign(id)
      if (mine !== epoch) return
      const where = whereTo(got.status)
      if (where) {
        redirect.value = where
        return
      }
      install(got)
      problem.value = null
      if (got.status !== 'scheduled') await runCheck()
    } catch (e) {
      if (mine !== epoch) return
      problem.value = unavailable(() => problemText(e))
    }
  }

  /** What the page does every few seconds while Claude holds the draft: when the lease ends, what it wrote is checked. */
  async function refresh(): Promise<void> {
    const id = campaignId.value
    if (!id) return
    const mine = epoch
    let got: Campaign
    try {
      got = await api.getCampaign(id)
    } catch {
      return // still cannot reach it: stay as we are
    }
    if (mine !== epoch) return
    const where = whereTo(got.status)
    if (where) {
      redirect.value = where
      return
    }
    if (got.composing) {
      held.value = true
      return
    }
    if (!held.value) return
    install(got)
    problem.value = null
    await runCheck()
  }

  async function retryCheck(): Promise<void> {
    await runCheck()
  }

  // --- the signature

  /**
   * A 409 says the campaign is not as this page thinks. The API gives one code for a stale version, for
   * Claude holding the draft and for a campaign already approved, so the campaign says which.
   */
  async function explainConflict(error: ApiError): Promise<void> {
    const id = campaignId.value
    if (!id) return
    if (error.code === 'composing') {
      held.value = true
      problem.value = { kind: 'composing' }
      return
    }
    const mine = epoch
    let got: Campaign
    try {
      got = await api.getCampaign(id)
    } catch (e) {
      if (mine !== epoch) return
      problem.value = unavailable(() => problemText(e))
      return
    }
    if (mine !== epoch) return
    const where = whereTo(got.status)
    if (where) {
      redirect.value = where
    } else if (got.status === 'scheduled') {
      // Scheduled under us (another tab, or this press that we did not hear the answer to): it is not a conflict, it is where it is now.
      install(got)
      problem.value = null
    } else if (got.composing) {
      held.value = true
      problem.value = { kind: 'composing' }
    } else if (got.version !== campaign.value?.version) {
      problem.value = { kind: 'conflict' }
    } else {
      // The same version, a draft, nobody drafting: a lease that lapsed between two statements.
      problem.value = unavailable(() => m().notThrough)
    }
  }

  function say(kind: LogLine['kind'], at: string, words: () => string): void {
    log.value = [{ id: ++lines, at, kind, get text() { return words() } }, ...log.value].slice(0, MAX_LOG)
  }

  /** The reasons of a 422, in the order the server gives them: the copy, the rule, the rest. */
  function reasonsOf(error: ApiError): string[] {
    const out: string[] = []
    const p = error.problem
    for (const message of [...(p.issues ?? []).map(issueText), ...(p.rule_issues ?? []).map(issueText), p.reason ?? '']) {
      if (message !== '' && !out.includes(message)) out.push(message)
    }
    return out.length > 0 ? out : [problemText(error)]
  }

  /**
   * Gives the signature. True when the server accepted it (202): the campaign is then approving, or,
   * with `sendAt` (an RFC 3339 instant), scheduled and waiting for its time.
   */
  async function approve(sendAt?: string): Promise<boolean> {
    const id = campaignId.value
    const c = campaign.value
    if (!id || !c || !canSign.value) return false
    signing.value = true
    problem.value = null
    const mine = epoch
    try {
      // The version only: who signs is the signed-in user, and the server records it.
      const got = await api.approveCampaign(id, c.version, sendAt)
      if (mine !== epoch) return false
      campaign.value = got
      held.value = false
      const at = got.approved_at ?? new Date().toISOString()
      if (got.status === 'scheduled') {
        scheduledHere.value = true
        say('human', at, () => (got.approved_by ? m().log.scheduledBy(got.approved_by) : m().log.scheduled))
      } else {
        approvedHere.value = true
        say('human', at, () => (got.approved_by ? m().log.approvedBy(got.approved_by) : m().log.approved))
      }
      return true
    } catch (e) {
      if (mine !== epoch) return false
      const error = asApiError(e)
      if (error.status === 422 && error.code === 'not_approvable') {
        problem.value = { kind: 'invalid', items: reasonsOf(error) }
      } else if (sendAt !== undefined && (error.code === 'send_at_out_of_range' || error.status === 400)) {
        // The time is the one thing that can be fixed and tried again; the server's sentence says how.
        problem.value = { kind: 'send_at', message: problemText(error) }
      } else if (error.status === 409) {
        await explainConflict(error)
      } else if (error.status === 404) {
        problem.value = { kind: 'missing' }
      } else {
        problem.value = unavailable(() => problemText(error))
      }
      return false
    } finally {
      if (mine === epoch) signing.value = false
    }
  }

  /** Takes a scheduled campaign back to a draft: it is checked again and can be signed afresh. */
  async function cancelSchedule(): Promise<void> {
    const id = campaignId.value
    const c = campaign.value
    if (!id || !c || cancelling.value || c.status !== 'scheduled') return
    cancelling.value = true
    problem.value = null
    const mine = epoch
    try {
      const result = await cancelScheduleOf(id, c.version)
      if (mine !== epoch) return
      if (result.kind === 'failed') {
        problem.value = unavailable(() => problemText(result.error))
        return
      }
      if (result.campaign === null) {
        problem.value = unavailable(() => m().cancelUnknown)
        return
      }
      const where = whereTo(result.campaign.status)
      if (where) {
        redirect.value = where
        return
      }
      scheduledHere.value = false
      install(result.campaign)
      if (result.campaign.status !== 'scheduled') await runCheck()
    } finally {
      if (mine === epoch) cancelling.value = false
    }
  }

  // --- the press

  function note(s: Snapshot): void {
    const total = sumOf(s.totals)
    if (!said.queued && s.materialized_at && total > 0) {
      said.queued = true
      say('ok', s.materialized_at, () => m().log.queued(total))
    }
    for (const channel of CHANNELS) {
      const paused = s.pacing?.[channel]?.paused ?? false
      if (paused === said.paused[channel]) continue
      said.paused[channel] = paused
      say(paused ? 'err' : 'ok', s.at, () => (paused ? m().log.paused(label(channel)) : m().log.resumed(label(channel))))
    }
    if (!said.ended && s.status === 'completed') {
      said.ended = true
      say('ok', s.completed_at ?? s.at, () => m().log.handled(total))
    } else if (!said.ended && s.status === 'failed') {
      said.ended = true
      say('err', s.at, () => m().log.failed(s.failure_reason ?? null))
    }
  }

  /** Opens the campaign's own status stream: the numbers on the press are what it says. */
  function follow(): void {
    const id = campaignId.value
    // A scheduled campaign has no press to feed: it is queued when its time comes.
    if (handle || !id || scheduled.value) return
    handle = api.liveStream(
      id,
      (s) => {
        snapshot.value = s
        note(s)
      },
      (state) => (liveState.value = state),
    )
  }

  /** The screen is going. */
  function leave(): void {
    controller?.abort()
    controller = null
    handle?.close()
    handle = null
    checkSeq++
    epoch++
  }

  return {
    campaignId, campaign, loadStatus, loadError,
    check, checkState, checkError,
    problem, signing, approvedHere, scheduledHere, cancelling, redirect,
    snapshot, liveState, log,
    composing, scheduled, sendAt, blockers, canSign, press,
    open, reload, refresh, retryCheck, approve, cancelSchedule, follow, leave,
  }
})
