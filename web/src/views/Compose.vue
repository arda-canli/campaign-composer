<script setup lang="ts">
// Compose (FE4, the approved app-compose.html and the compose frames of app-states.html): the
// marketer writes a brief and watches the model work through the real compose stream. The audience
// is counted before any copy is written, the SMS and the email print as they are written, and what
// arrives is what the backend verified: the counters, the checks and the rule are the server's.
// Every way it can fail says what happened, what was kept and what to do next. A run spends model
// tokens, so nothing here starts one by itself: a run starts only when a person presses a button.
import { computed, onBeforeUnmount, onMounted, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import ScheduledBanner from '@/components/ScheduledBanner.vue'
import DpBanner from '@/components/ds/DpBanner.vue'
import { format } from '@/motion'
import { useAppStore } from '@/stores/app'
import { useComposeStore } from '@/stores/compose'
import { outcomeOf } from '@/stores/composeRun'
import { useSessionStore } from '@/stores/session'
import { useSystemStore } from '@/stores/system'
import { initials } from '@/utils/initials'
import { createPoller } from '@/utils/polling'
import AudienceCard from './compose/AudienceCard.vue'
import BriefSection from './compose/BriefSection.vue'
import './compose/compose.css'
import Conversation from './compose/Conversation.vue'
import { outcomeNotice, problemNotice, type Action, type Notice } from './compose/failures'
import { issueText, ladderOf, repairedPhrase } from './compose/issues'
import MessagesCard from './compose/MessagesCard.vue'
import NoticeBanner from './compose/NoticeBanner.vue'
import ProposalBar from './compose/ProposalBar.vue'
import { checksOf, warningTitle } from './compose/proposal'
import { tapesOf } from './compose/tapes'
import { whoOf } from './compose/voice'

const route = useRoute()
const router = useRouter()
const store = useComposeStore()
const app = useAppStore()
const system = useSystemStore()
const session = useSessionStore()

const briefSection = useTemplateRef<InstanceType<typeof BriefSection>>('briefSection')
const conversation = useTemplateRef<InstanceType<typeof Conversation>>('conversation')

// --- who is writing ------------------------------------------------------------------------------
const who = computed(() => whoOf(app.llm?.mode))
const mock = computed(() => app.llm?.mode === 'demo')
// Until the app has said which model is in use, nothing may be drafted: every label depends on it.
const ready = computed(() => app.info !== null || app.error !== null)
const model = computed(() => (mock.value ? 'scripted' : (app.llm?.model ?? '')))
const userName = computed(() => session.user?.display_name || 'You')
const userInitials = computed(() => initials(userName.value))

// --- which campaign --------------------------------------------------------------------------------
// The create flow starts on /app/new and moves to the campaign's own address once it exists. The
// screen is the same component on both, so it is not rebuilt under a run: the store, not the route,
// holds the stream.
function sync() {
  if (route.name === 'compose') void store.open(String(route.params.id))
  else store.openNew(typeof route.query.brief === 'string' ? route.query.brief : '')
}
watch(() => [route.name, route.params.id] as const, sync, { immediate: true })
onMounted(() => void app.load())

// --- the two things the page keeps an eye on ---------------------------------------------------------
// crm: while "crm isn't answering" is shown, look at /v1/system every 5 s, so the retry can be offered
// the moment it is back. It only watches: a run spends tokens, so a person presses Retry.
const crmDown = computed(() => store.last !== null && outcomeOf(store.last) === 'crm_down')
const crmUp = computed<boolean | null>(() => {
  const crm = system.service('crm')
  return crm ? crm.status === 'up' : null
})
const crmWatch = createPoller({ intervalMs: 5000, run: (signal) => system.refresh(signal) })
watch(crmDown, (down) => (down ? crmWatch.start() : crmWatch.stop()), { immediate: true })

// A run that went on without us (a dropped connection, another tab) finishes at the server: read the campaign until it does.
const recovery = createPoller({ intervalMs: 3000, run: () => store.refresh() })
watch(() => store.recovering, (on) => (on ? recovery.start({ immediate: false }) : recovery.stop()), { immediate: true })

onBeforeUnmount(() => {
  crmWatch.stop()
  recovery.stop()
  store.leave()
})

// --- what to show ----------------------------------------------------------------------------------
const locked = computed(() => store.hasConversation || store.streaming || store.recovering || store.scheduled)
const showWork = computed(() => store.runs.length > 0 || store.proposal !== null || store.recovering)
const title = computed(() => (route.name === 'new' ? 'What do you want to send?' : (store.proposal?.name ?? store.campaign?.name ?? 'What do you want to send?')))
const unchangedAfterRefusal = computed(() => {
  const run = store.last
  return run !== null && run.kind === 'brief' && outcomeOf(run) === 'declined' && store.brief.trim() === run.text
})

const ctx = computed(() => ({ who: who.value, hasConversation: store.hasConversation, hasSaved: store.hasSaved, crmUp: crmUp.value }))
const notice = computed<Notice | null>(() => {
  if (store.loadError) return problemNotice(store.loadError, ctx.value)
  if (store.problem) return problemNotice(store.problem, ctx.value)
  return store.last ? outcomeNotice(store.last, ctx.value) : null
})
const ladder = computed(() => (store.last && outcomeOf(store.last) === 'invalid' ? ladderOf(store.last.failed) : null))

// The audience on screen: what the run in flight has counted, else the draft's own count. A run that
// ended without a proposal changed nothing, so the draft's count stands; with no draft, what it counted is all there is.
const audience = computed(() => {
  const run = store.last
  const view = store.proposal
  const fromView = view ? { seq: null, total: view.count.total, sms: view.count.sms, email: view.count.email, both: null, description: view.description } : null
  const live = run?.audiences.at(-1) ?? null
  if (run && run.end === null) return live ?? fromView
  return run?.proposal || fromView ? fromView : live
})
const writing = computed(() => store.last !== null && store.last.end === null)
// The numbers under the tapes belong to a finished proposal: while a refinement writes, they would be the old draft's.
const settled = computed(() => (writing.value ? null : store.proposal))
const tapes = computed(() => tapesOf(store.last, store.proposal))
// The paper is shown while something is being written or has been; a run that failed before writing a word has none to show.
const hasPaper = computed(() => store.streaming || store.proposal !== null || [tapes.value.sms, tapes.value.subject, tapes.value.body].some((t) => t.text !== ''))
const sampleName = computed(() => {
  const p = store.proposal
  return p && store.sample.status === 'ready' && store.sample.version === p.version ? (store.sample.data?.customers[0]?.first_name ?? null) : null
})
// The variables of the alternate copy stand for someone who speaks its language: the sample's first such person.
const altSampleName = computed(() => {
  const p = store.proposal
  const code = tapes.value.altLanguage
  if (!p || !code || store.sample.status !== 'ready' || store.sample.version !== p.version) return null
  return store.sample.data?.customers.find((c) => c.language === code)?.first_name ?? null
})
const repaired = computed(() => {
  const run = store.last
  const phrase = run?.proposal && run.repaired ? repairedPhrase(run.repaired) : null
  return run && phrase ? { phrase, why: run.failed.map((f) => f.issues.map(issueText).join('; ')) } : null
})
const checks = computed(() => (store.proposal ? checksOf(store.proposal) : []))
const messages = computed(() => {
  const p = store.proposal
  if (!p || p.channels.length === 0) return null
  return (p.channels.includes('sms') ? p.count.sms : 0) + (p.channels.includes('email') ? p.count.email : 0)
})
const warnings = computed(() => (writing.value ? [] : (store.proposal?.warnings ?? [])))
const announcement = computed(() => {
  const run = store.last
  if (!run || run.end === null) return ''
  if (run.end === 'proposed' && store.proposal) return `Proposal ready and validated. ${format(store.proposal.count.total)} people match.`
  return notice.value?.title ?? ''
})

// --- what the buttons do -----------------------------------------------------------------------------
async function draft() {
  const text = store.brief
  const id = await store.createCampaign(text)
  if (!id) return
  if (route.name !== 'compose' || route.params.id !== id) await router.replace({ name: 'compose', params: { id } })
  await store.compose('brief', text)
}

function askAgainText(): string {
  const found = store.last ? ladderOf(store.last.failed) : null
  const limit = found?.rungs[0]?.limit
  if (found?.field === 'sms_body' && limit) return `Please make the SMS shorter: it must fit in ${limit} characters for the longest first name.`
  if (found?.field === 'email_subject' && limit) return `Please make the email subject shorter: it must fit in ${limit} characters for the longest first name.`
  return 'Please fix what was wrong with the last draft.'
}

async function onAction(action: Action) {
  const id = store.campaignId
  switch (action.id) {
    case 'edit_brief':
      briefSection.value?.focus()
      break
    case 'retry':
    case 'try_again':
      await store.retry()
      break
    case 'ask_again':
      // With a conversation, a changed request is what Claude is asked; the text is shown and waits for the press.
      if (store.hasConversation) {
        store.refineText = askAgainText()
        await conversation.value?.focusRefine()
      } else await store.retry()
      break
    case 'edit_field':
      if (id) await router.push({ name: 'review', params: { id }, query: { focus: action.field } })
      break
    case 'reload':
      await store.refresh()
      break
    case 'stop':
      await store.stop()
      break
    case 'system':
      await router.push({ name: 'system' })
      break
    case 'new_campaign':
      await router.push({ name: 'new' })
      break
  }
}

// Taking a rule off is not a save: the review opens with it dropped, where the edit is checked and saved.
async function drop(index: number) {
  if (store.campaignId) await router.push({ name: 'review', params: { id: store.campaignId }, query: { drop: String(index) } })
}
</script>

<template>
  <div class="cp-head">
    <div class="cp-head__lead">
      <p class="dp-eyebrow">{{ route.name === 'new' ? 'New campaign' : 'Campaign' }} · draft</p>
      <h1 id="brief-title" class="dp-pagehead__title">{{ title }}</h1>
    </div>
    <div class="cp-head__side">
      <ol class="cp-steps" aria-label="Campaign steps">
        <li aria-current="step">1 Draft</li>
        <li>2 Review</li>
        <li>3 Approve</li>
        <li>4 Send</li>
      </ol>
    </div>
  </div>

  <p v-if="store.loadStatus === 'loading'" class="cp-quiet" role="status">Loading the campaign…</p>

  <NoticeBanner v-if="notice && store.loadError" :notice="notice" @action="onAction" />

  <template v-else-if="store.loadStatus !== 'loading'">
    <BriefSection
      ref="briefSection"
      v-model="store.brief"
      title-id="brief-title"
      :error="store.briefError"
      :busy="store.creating"
      :ready="ready"
      :locked="locked"
      :unchanged-after-refusal="unchangedAfterRefusal"
      @draft="draft"
    />

    <ScheduledBanner
      v-if="store.scheduled"
      class="cp-notice"
      :send-at="store.sendAt"
      :busy="store.cancelling"
      :error="store.scheduleError"
      @cancel="store.cancelSchedule()"
    />

    <NoticeBanner v-if="notice" :notice="notice" :ladder="ladder" @action="onAction" />

    <div v-if="showWork" class="cp-work">
      <Conversation
        ref="conversation"
        v-model:refine-text="store.refineText"
        v-model:answer-text="store.answerText"
        :runs="store.runs"
        :brief-text="locked ? (store.campaign?.brief ?? null) : null"
        :who="who"
        :meta="model"
        :mock="mock"
        :user-name="userName"
        :user-initials="userInitials"
        :streaming="store.streaming"
        :stopping="store.stopping"
        :stop-error="store.stopError"
        :can-refine="store.proposal !== null && !store.questionOpen && !store.scheduled"
        :question-open="store.questionOpen"
        @refine="store.refine()"
        @answer="store.answer()"
        @stop="store.stop()"
      />
      <div class="cp-proposal">
        <div v-if="warnings.length > 0" class="cp-warns">
          <DpBanner v-for="w in warnings" :key="w.code" tone="warning" :title="warningTitle(w.code)" data-cp="warning">{{ w.message }}</DpBanner>
        </div>
        <AudienceCard
          :audience="audience"
          :view="store.proposal"
          :population="app.info?.customers ?? null"
          :funnel="store.funnel"
          :sample="store.sample"
          :crm-down="crmDown"
          :streaming="store.streaming"
          :ended="store.last !== null && store.last.end !== null"
          :who="who"
          @drop="drop"
          @reload-insights="store.loadInsights()"
        />
        <MessagesCard
          v-if="hasPaper"
          :tapes="tapes"
          :view="settled"
          :sample-name="sampleName"
          :alt-sample-name="altSampleName"
          :languages="store.proposal?.count.languages ?? null"
          :main-language="store.proposal?.language ?? null"
          :who="who"
          :repaired="repaired"
        />
      </div>
    </div>

    <ProposalBar v-if="store.proposal && store.campaignId" :items="checks" :messages="messages" :campaign-id="store.campaignId" :waiting="store.streaming" />
  </template>

  <p class="dp-sr" role="status">{{ announcement }}</p>
</template>
