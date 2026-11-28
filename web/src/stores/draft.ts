import { defineStore } from 'pinia'
import { computed, reactive, ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type AltCopy, type Campaign, type CampaignStatus, type Check, type Condition, type DraftPatch, type Issue, type LanguageCount, type Proposal, type Rule, type Sample } from '@/api'
import { isAbort } from '@/api/problem'
import { diffWords, type DiffPart } from '@/utils/diff'
import type { Insight } from './compose'
import { cancelSchedule as cancelScheduleOf } from './unschedule'

/** How long the editor waits after the last keystroke before it asks the server to check the text. */
export const CHECK_DEBOUNCE_MS = 300

/** How many people the preview offers: the most the sample route gives, so that a minority language is likely to be among them. */
const SAMPLE_PEOPLE = 10

export const COPY_FIELDS = ['sms_body', 'email_subject', 'email_body'] as const
export type CopyField = (typeof COPY_FIELDS)[number]
/** The copy in the other language (D-024): the same three fields, edited beside the main ones. */
export const ALT_FIELDS = ['alt_sms_body', 'alt_email_subject', 'alt_email_body'] as const
export type AltField = (typeof ALT_FIELDS)[number]
export type EditableField = 'name' | CopyField | AltField
const ALT_KEY = { alt_sms_body: 'sms_body', alt_email_subject: 'email_subject', alt_email_body: 'email_body' } as const satisfies Record<AltField, CopyField>

/** The alternate as the editor holds it. `present: false` is "no alternate"; its text is kept so that removing it can be taken back. */
export interface AltWorking {
  present: boolean
  language: string
  sms_body: string
  email_subject: string
  email_body: string
}
const noAlt = (): AltWorking => ({ present: false, language: '', sms_body: '', email_subject: '', email_body: '' })
const altBlank = (a: Pick<AltWorking, CopyField>): boolean => COPY_FIELDS.every((f) => a[f].trim() === '')
/** The languages the product can write copy in: the only ones the server accepts for an alternate. */
const WRITABLE = ['tr', 'en']

/**
 * What the screen has to tell the marketer about the draft, apart from the problems of the text
 * itself. `conflict`: someone saved first. `composing`: Claude holds the draft. `invalid`: the
 * server refused the save. `unavailable`: the save could not be done. `missing`: the campaign is gone.
 */
export type DraftNotice = 'conflict' | 'composing' | 'invalid' | 'unavailable' | 'missing'

export interface ConditionView {
  condition: Condition
  /** Taken off in the editor and not saved yet: it can still be put back. */
  removed: boolean
}

const idle = <T>(): Insight<T> => ({ status: 'idle', data: null, error: null, version: null })
const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))

/** A campaign that is no longer a draft is somewhere else now: its send, or its report. */
function whereTo(status: CampaignStatus): 'live' | 'report' | null {
  if (status === 'approving' || status === 'sending') return 'live'
  if (status === 'completed' || status === 'failed') return 'report'
  return null
}

/**
 * The review screen's data (FE5): the saved draft, what the marketer has changed in the editor, and
 * the server's answer to "is this text all right?" for exactly that text. The counters, the issues
 * and the audience on screen are the server's (`POST .../check`, debounced, the latest asked wins);
 * the screen counts nothing the server could count. A save is a versioned PATCH of what changed.
 *
 * It never saves by itself: saving is the marketer's press, so what is on screen and what is stored
 * never drift apart without a button between them.
 */
export const useDraftStore = defineStore('draft', () => {
  // --- the saved draft, and the page's own edits on top of it
  const campaignId = ref<string | null>(null)
  const campaign = ref<Campaign | null>(null)
  const loadStatus = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const loadError = ref<ApiError | null>(null)
  const working = reactive({ name: '', sms_body: '', email_subject: '', email_body: '' })
  const alt = reactive<AltWorking>(noAlt())
  /** Positions in the saved rule that the marketer has taken off and not saved. */
  const removed = ref<number[]>([])

  // --- what the server said about the text on screen
  const check = ref<Check | null>(null)
  /** The request body `check` is the answer to: the answer is fresh only while the text on screen is still that. */
  const checkKey = ref<string | null>(null)
  const checkState = ref<'idle' | 'pending' | 'error'>('idle')
  const checkError = ref<ApiError | null>(null)
  const sample = ref<Insight<Sample>>(idle())
  /** Claude's last proposal; null when there is none, or it could not be read (the editor works without it). */
  const proposal = ref<Proposal | null>(null)

  // --- the page's own news
  const saving = ref(false)
  const notice = ref<DraftNotice | null>(null)
  const noticeError = ref<ApiError | null>(null)
  /** A compose run holds the draft: it is not editable until the lease ends. */
  const held = ref(false)
  const redirect = ref<'live' | 'report' | null>(null)
  /** The schedule is being cancelled. */
  const cancelling = ref(false)

  // Not state: nothing renders from these.
  let timer: ReturnType<typeof setTimeout> | undefined
  let controller: AbortController | null = null
  let checkSeq = 0
  let sampleSeq = 0
  let epoch = 0

  const composing = computed(() => held.value)
  /** The campaign waits for its time (D-023): read-only, and the way back is to cancel the schedule. */
  const scheduled = computed(() => campaign.value?.status === 'scheduled')
  const sendAt = computed(() => (scheduled.value ? (campaign.value?.send_at ?? null) : null))
  /** Nothing may be edited: Claude holds the draft, or it is scheduled. */
  const locked = computed(() => held.value || scheduled.value)
  const conditions = computed<ConditionView[]>(() => (campaign.value?.rule?.conditions ?? []).map((condition, i) => ({ condition, removed: removed.value.includes(i) })))
  /** The rule as it would be saved: the saved one without what was taken off. Null while the campaign has no rule. */
  const workingRule = computed<Rule | null>(() => {
    const rule = campaign.value?.rule
    return rule ? { conditions: rule.conditions.filter((_, i) => !removed.value.includes(i)) } : null
  })
  const dirty = computed(() => {
    const c = campaign.value
    if (!c) return false
    return removed.value.length > 0 || working.name !== c.name || COPY_FIELDS.some((f) => working[f] !== c[f]) || altPatch() !== undefined
  })

  /**
   * What the alternate says in a PATCH or a check, as the API reads it: undefined (absent) leaves what is
   * saved alone, null clears it, an object replaces it. Blank text where nothing is saved is no change.
   */
  function altPatch(): AltCopy | null | undefined {
    const saved = campaign.value?.alt_copy ?? null
    if (!alt.present) return saved === null ? undefined : null
    const now: AltCopy = { language: alt.language, sms_body: alt.sms_body, email_subject: alt.email_subject, email_body: alt.email_body }
    if (saved === null) return altBlank(now) ? undefined : now
    return COPY_FIELDS.some((f) => now[f] !== saved[f]) || now.language !== saved.language ? now : undefined
  }

  // The same body for the check and for the key: whatever the check was asked about is whatever the editor shows.
  function checkBody(): DraftPatch {
    const body: DraftPatch = { name: working.name, sms_body: working.sms_body, email_subject: working.email_subject, email_body: working.email_body }
    if (workingRule.value) body.rule = workingRule.value
    // Always said outright, so that what was checked and what is on screen are the same thing, saved or not.
    body.alt_copy = alt.present && !altBlank(alt) ? { language: alt.language, sms_body: alt.sms_body, email_subject: alt.email_subject, email_body: alt.email_body } : null
    return body
  }
  const fresh = computed(() => check.value !== null && checkKey.value === JSON.stringify(checkBody()))
  const issues = computed<Issue[]>(() => check.value?.issues ?? [])
  // The server's own warnings say when there is nothing to approve yet: it passes the check (no problem
  // in what is there) and is still refused by the approval, so the way on stays shut for it.
  const incomplete = computed(() => check.value?.warnings.some((w) => w.code === 'no_rule' || w.code === 'no_copy') ?? false)
  /** The languages the audience speaks that the copy leaves to the main text, with their counts: the server's own warning. */
  const uncovered = computed<LanguageCount[]>(() => check.value?.warnings.find((w) => w.code === 'missing_language_copy')?.languages ?? [])
  /**
   * The language an alternate could be added in: one the audience has and can be reached in on the
   * channels the copy is for, other than the main one. Null when there is nothing to add: the audience's
   * languages are unknown, the main language is, or an alternate is already there.
   */
  const addableLanguage = computed<string | null>(() => {
    const c = campaign.value
    const langs = (check.value?.audience ?? c?.audience)?.languages
    if (!c || !langs || !c.language || alt.present) return null
    const smsOn = working.sms_body.trim() !== ''
    const emailOn = working.email_subject.trim() !== '' || working.email_body.trim() !== ''
    const found = langs.find((l) => l.language !== c.language && WRITABLE.includes(l.language) && ((smsOn && l.sms > 0) || (emailOn && l.email > 0)))
    return found?.language ?? null
  })
  const canContinue = computed(
    () => check.value?.ok === true && fresh.value && !incomplete.value && !dirty.value && !saving.value && !composing.value && !scheduled.value && notice.value !== 'conflict',
  )

  const diffs = computed<Record<CopyField, DiffPart[]> | null>(() => {
    const p = proposal.value
    if (!p) return null
    return { sms_body: diffWords(p.sms_body, working.sms_body), email_subject: diffWords(p.email_subject, working.email_subject), email_body: diffWords(p.email_body, working.email_body) }
  })
  /** What Claude's draft holds for the alternate: nothing (no alternate) is `null`. */
  const proposalAlt = computed<AltCopy | null>(() => {
    const p = proposal.value
    if (!p || !p.alt_language) return null
    return { language: p.alt_language, sms_body: p.alt_sms_body ?? '', email_subject: p.alt_email_subject ?? '', email_body: p.alt_email_body ?? '' }
  })
  const altDiffs = computed<Record<CopyField, DiffPart[]> | null>(() => {
    if (!proposal.value || !alt.present) return null
    const base = proposalAlt.value
    return { sms_body: diffWords(base?.sms_body ?? '', alt.sms_body), email_subject: diffWords(base?.email_subject ?? '', alt.email_subject), email_body: diffWords(base?.email_body ?? '', alt.email_body) }
  })
  const altDiffersFromProposal = computed(() => {
    if (proposal.value === null) return false
    const base = proposalAlt.value
    if (!alt.present) return base !== null
    if (base === null) return !altBlank(alt)
    return base.language !== alt.language || COPY_FIELDS.some((f) => alt[f] !== base[f])
  })
  const differsFromProposal = computed(() => proposal.value !== null && (COPY_FIELDS.some((f) => working[f] !== proposal.value![f]) || altDiffersFromProposal.value))

  // --- loading

  function forget(): void {
    clearTimeout(timer)
    timer = undefined
    controller?.abort()
    controller = null
    checkSeq++
    sampleSeq++
    epoch++
    campaign.value = null
    Object.assign(alt, noAlt())
    removed.value = []
    check.value = null
    checkKey.value = null
    checkState.value = 'idle'
    checkError.value = null
    sample.value = idle()
    proposal.value = null
    saving.value = false
    notice.value = null
    noticeError.value = null
    held.value = false
    redirect.value = null
    cancelling.value = false
    loadError.value = null
  }

  /** Makes a campaign the saved draft, and the editor's text its text. */
  function install(got: Campaign): void {
    campaign.value = got
    working.name = got.name
    for (const f of COPY_FIELDS) working[f] = got[f]
    installAlt(got.alt_copy)
    removed.value = []
    held.value = got.composing
  }

  function installAlt(saved: AltCopy | null): void {
    Object.assign(alt, saved ? { present: true, ...saved } : noAlt())
  }

  async function loadSample(): Promise<void> {
    const id = campaignId.value
    const c = campaign.value
    if (!id || !c?.rule || c.rule.conditions.length === 0) return
    const seq = ++sampleSeq
    const version = c.version
    sample.value = { ...idle<Sample>(), status: 'loading', version }
    try {
      const got = await api.getSample(id, SAMPLE_PEOPLE)
      if (seq === sampleSeq) sample.value = { status: 'ready', data: got, error: null, version }
    } catch (e) {
      if (seq === sampleSeq) sample.value = { status: 'error', data: null, error: asApiError(e), version }
    }
  }

  async function loadProposal(): Promise<void> {
    const id = campaignId.value
    const mine = epoch
    if (!id) return
    try {
      const got = await api.getProposal(id)
      if (mine === epoch) proposal.value = got.proposal
    } catch {
      // Claude's draft is a convenience (the diff, the reset): the editor works without it.
      if (mine === epoch) proposal.value = null
    }
  }

  /** Reads what the screen shows around a draft: the server's check, the sample and Claude's draft. Each fails on its own. */
  async function settle(): Promise<void> {
    if (locked.value) return
    await Promise.all([runCheck(), loadSample(), loadProposal()])
  }

  async function open(id: string, opts: { drop?: number | null } = {}): Promise<void> {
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
    // A scheduled campaign is read-only: the server refuses its check, and there is nothing to sample.
    if (got.status === 'scheduled') return
    const drop = opts.drop
    // The conditions of the saved rule are numbered from zero; anything else is not one of them.
    if (drop !== undefined && drop !== null && Number.isInteger(drop) && drop >= 0 && drop < (got.rule?.conditions.length ?? 0)) removed.value = [drop]
    await settle()
  }

  /** Takes the server's version of the draft and drops every edit of this page. */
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
      notice.value = null
      noticeError.value = null
      if (got.status !== 'scheduled') await settle()
    } catch (e) {
      if (mine !== epoch) return
      notice.value = 'unavailable'
      noticeError.value = asApiError(e)
    }
  }

  /**
   * Reads the campaign again: what the page does every few seconds while Claude holds the draft.
   * When the lease ends, what Claude wrote is taken as the draft, unless the marketer has unsaved
   * edits: then theirs stay on screen and the page says the draft moved on under them.
   */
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
    if (got.status === 'scheduled') {
      held.value = false
      install(got)
      return
    }
    const wasHeld = held.value
    held.value = false
    if (!wasHeld) return
    if (!dirty.value) {
      install(got)
      notice.value = null
      await settle()
    } else if (got.version !== campaign.value?.version) {
      notice.value = 'conflict'
    } else {
      notice.value = null
      await settle()
    }
  }

  // --- the check loop

  /** Asks again only when what is on screen is no longer what the last answer was for: a blank alternate opened or closed changes nothing the server would see. */
  function recheck(): void {
    if (checkKey.value !== JSON.stringify(checkBody())) scheduleCheck()
  }

  function scheduleCheck(): void {
    clearTimeout(timer)
    // The answer in flight is for text that is already out of date.
    controller?.abort()
    controller = null
    checkState.value = 'pending'
    timer = setTimeout(() => {
      timer = undefined
      void runCheck()
    }, CHECK_DEBOUNCE_MS)
  }

  async function runCheck(): Promise<void> {
    const id = campaignId.value
    if (!id || locked.value) return
    clearTimeout(timer)
    timer = undefined
    controller?.abort()
    const own = new AbortController()
    controller = own
    const seq = ++checkSeq
    const body = checkBody()
    checkState.value = 'pending'
    try {
      const got = await api.checkCampaign(id, body, own.signal)
      // The latest asked wins: an answer for an older request is for text that is no longer on screen.
      if (seq !== checkSeq) return
      check.value = got
      checkKey.value = JSON.stringify(body)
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

  /** Asks the check again, because a person pressed Try again. */
  async function retryCheck(): Promise<void> {
    await runCheck()
  }

  // --- editing

  function edit(field: EditableField, value: string): void {
    if (locked.value) return
    if (field === 'name' || (COPY_FIELDS as readonly string[]).includes(field)) {
      const own = field as 'name' | CopyField
      if (working[own] === value) return
      working[own] = value
    } else {
      const own = ALT_KEY[field as AltField]
      if (!alt.present || alt[own] === value) return
      alt[own] = value
    }
    // Fixing what was refused or could not be saved is the answer to the notice about it.
    if (notice.value === 'invalid' || notice.value === 'unavailable') {
      notice.value = null
      noticeError.value = null
    }
    scheduleCheck()
  }

  function removeCondition(index: number): void {
    if (locked.value || saving.value || removed.value.includes(index) || index < 0 || index >= (campaign.value?.rule?.conditions.length ?? 0)) return
    removed.value = [...removed.value, index].sort((a, b) => a - b)
    scheduleCheck()
  }

  function restoreCondition(index: number): void {
    if (locked.value || saving.value || !removed.value.includes(index)) return
    removed.value = removed.value.filter((i) => i !== index)
    scheduleCheck()
  }

  /** Puts every removed rule back: the marketer's Undo. One check, not one for each. */
  function restoreAll(): void {
    if (locked.value || saving.value || removed.value.length === 0) return
    removed.value = []
    scheduleCheck()
  }

  /** Asks for the sample again, because a person pressed Try again: nothing else on the screen is touched. */
  async function retrySample(): Promise<void> {
    await loadSample()
  }

  /** Takes the alternate away: everyone then gets the main copy. Its text stays in the editor, so adding it back is an undo. */
  function removeAlt(): void {
    if (locked.value || saving.value || !alt.present) return
    alt.present = false
    recheck()
  }

  /** Opens the alternate in the language the audience calls for; text that was taken away comes back. */
  function addAlt(): void {
    if (locked.value || saving.value || alt.present) return
    const language = alt.language !== '' ? alt.language : addableLanguage.value
    if (language === null) return
    alt.language = language
    alt.present = true
    recheck()
  }

  /** Puts Claude's text back in the editor, in both languages. Nothing is saved: that is a press of Save, as for any edit. */
  function resetToProposal(): void {
    const p = proposal.value
    if (!p || locked.value || !differsFromProposal.value) return
    for (const f of COPY_FIELDS) working[f] = p[f]
    installAlt(proposalAlt.value)
    scheduleCheck()
  }

  // --- saving

  /** What differs from the saved draft: the only thing a save sends. */
  function changes(): DraftPatch {
    const c = campaign.value!
    const out: DraftPatch = {}
    if (working.name !== c.name) out.name = working.name
    for (const f of COPY_FIELDS) if (working[f] !== c[f]) out[f] = working[f]
    if (removed.value.length > 0 && workingRule.value) out.rule = workingRule.value
    const a = altPatch()
    if (a !== undefined) out.alt_copy = a
    return out
  }

  /**
   * A 409 says the campaign is not as this page thinks. Which way, only the campaign can say: the
   * API gives one code for a stale version and for Claude holding the draft, so it is read again.
   */
  async function explainConflict(error: ApiError): Promise<void> {
    const id = campaignId.value
    if (!id) return
    if (error.code === 'composing') {
      held.value = true
      notice.value = 'composing'
      return
    }
    const mine = epoch
    let got: Campaign
    try {
      got = await api.getCampaign(id)
    } catch (e) {
      if (mine !== epoch) return
      notice.value = 'unavailable'
      noticeError.value = asApiError(e)
      return
    }
    if (mine !== epoch) return
    const where = whereTo(got.status)
    if (where) {
      redirect.value = where
    } else if (got.status === 'scheduled') {
      // Scheduled under us (another tab): not a conflict to reload, but where the campaign is now.
      held.value = false
      install(got)
      notice.value = null
    } else if (got.composing) {
      held.value = true
      notice.value = 'composing'
    } else if (got.version !== campaign.value?.version) {
      notice.value = 'conflict'
    } else {
      // The same version, a draft, nobody drafting: a lease that lapsed between the two statements. Pressing Save again will do.
      notice.value = 'unavailable'
      noticeError.value = error
    }
  }

  async function save(): Promise<boolean> {
    const id = campaignId.value
    const c = campaign.value
    if (!id || !c || saving.value || locked.value || !dirty.value) return false
    const edit = changes()
    const sent = { ...working }
    const sentAlt = { ...alt }
    const ruleChanged = edit.rule !== undefined
    saving.value = true
    notice.value = null
    noticeError.value = null
    const mine = epoch
    try {
      const saved = await api.patchCampaign(id, { version: c.version, ...edit })
      if (mine !== epoch) return false
      campaign.value = saved
      held.value = saved.composing
      // The server trims a name and clears blank copy: take its spelling, unless the marketer has typed on since.
      if (working.name === sent.name) working.name = saved.name
      for (const f of COPY_FIELDS) if (working[f] === sent[f]) working[f] = saved[f]
      // Likewise the alternate: the server's spelling, unless the marketer has typed on since.
      if (JSON.stringify(alt) === JSON.stringify(sentAlt)) installAlt(saved.alt_copy)
      removed.value = []
      if (ruleChanged) void loadSample()
      return true
    } catch (e) {
      if (mine !== epoch) return false
      const error = asApiError(e)
      if (error.status === 422 && error.code === 'invalid_draft') {
        notice.value = 'invalid'
        // The refusal names its problems; the check names them too, with the numbers, for the text on screen.
        await runCheck()
      } else if (error.status === 409) {
        await explainConflict(error)
      } else if (error.status === 404) {
        notice.value = 'missing'
      } else {
        notice.value = 'unavailable'
        noticeError.value = error
      }
      return false
    } finally {
      if (mine === epoch) saving.value = false
    }
  }

  /** Takes a scheduled campaign back to a draft, editable again and checked afresh. */
  async function cancelSchedule(): Promise<void> {
    const id = campaignId.value
    const c = campaign.value
    if (!id || !c || cancelling.value || c.status !== 'scheduled') return
    cancelling.value = true
    notice.value = null
    noticeError.value = null
    const mine = epoch
    try {
      const result = await cancelScheduleOf(id, c.version)
      if (mine !== epoch) return
      if (result.kind === 'failed') {
        notice.value = 'unavailable'
        noticeError.value = result.error
        return
      }
      if (result.campaign === null) {
        // We cannot tell where it is now: read it again, which says.
        await reload()
        return
      }
      const where = whereTo(result.campaign.status)
      if (where) {
        redirect.value = where
        return
      }
      install(result.campaign)
      if (result.campaign.status !== 'scheduled') await settle()
    } finally {
      if (mine === epoch) cancelling.value = false
    }
  }

  /** The screen is going: nothing scheduled or in flight may touch it after this. */
  function leave(): void {
    clearTimeout(timer)
    timer = undefined
    controller?.abort()
    controller = null
    checkSeq++
    sampleSeq++
    epoch++
  }

  return {
    campaignId, campaign, loadStatus, loadError, working, alt, removed,
    check, checkState, checkError, sample, proposal,
    saving, notice, noticeError, redirect,
    composing, scheduled, sendAt, locked, cancelling, conditions, workingRule, dirty, fresh, issues, incomplete, canContinue, diffs, altDiffs, uncovered, addableLanguage, differsFromProposal,
    open, reload, refresh, edit, removeAlt, addAlt, removeCondition, restoreCondition, restoreAll, resetToProposal, save, retryCheck, retrySample, cancelSchedule, leave,
  }
})
