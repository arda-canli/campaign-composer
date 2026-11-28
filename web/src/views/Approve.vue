<script setup lang="ts">
// Sign off (FE5, the approved app-approve.html): the last read before the send. The sheet is made of what
// the API says (the saved draft, the server's check of it, the pacing and the mode of /v1/app); the
// signature is a versioned POST that carries no name, because who signs is the signed-in user (D-017);
// the stamp is the server's word on who approved and when; and the press that follows is fed by the
// campaign's own live stream. Nothing is queued until the signature, and every refusal is said in words.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import ScheduledBanner from '@/components/ScheduledBanner.vue'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpStatusPill from '@/components/ds/DpStatusPill.vue'
import { format, reduced } from '@/motion'
import { useAppStore } from '@/stores/app'
import { useApprovalStore } from '@/stores/approval'
import { useSessionStore } from '@/stores/session'
import { problemText } from '@/utils/errors'
import { useNow } from '@/utils/now'
import { createPoller } from '@/utils/polling'
import { checkSendAt, defaultSendAt, inputValue, scheduledAtText, timeZoneName, untilText } from '@/utils/schedule'
import { clockMinutes } from '@/utils/time'
import { whoOf } from './compose/voice'
import './approve/approve.css'
import PressCard from './approve/PressCard.vue'
import { sheetRows } from './approve/sheet'
import ScheduledCard from './approve/ScheduledCard.vue'
import SignOffSheet from './approve/SignOffSheet.vue'
import WhenChoice from './approve/WhenChoice.vue'

const route = useRoute()
const router = useRouter()
const store = useApprovalStore()
const app = useAppStore()
const session = useSessionStore()

const id = computed(() => String(route.params.id))
const who = computed(() => whoOf(app.llm?.mode))
const signAs = computed(() => session.user?.display_name || app.info?.user.display_name || 'you')
onMounted(() => void app.load())

// --- which campaign, and where it belongs when it is not a draft ---------------------------------------------
watch(id, (value) => void store.open(value), { immediate: true })
watch(
  () => store.redirect,
  (where) => {
    if (where) void router.replace({ name: where, params: { id: id.value } })
  },
)

// --- Claude holds the draft: look again every few seconds until it lets go ------------------------------------
const lease = createPoller({ intervalMs: 3000, run: () => store.refresh() })
watch(() => store.composing, (on) => (on ? lease.start({ immediate: false }) : lease.stop()), { immediate: true })

// --- when: now, or at a time of the marketer's choosing (D-023) --------------------------------------------------------
const clock = useNow(10_000)
const mode = ref<'now' | 'later'>('now')
const local = ref('')
const zone = timeZoneName()
// What the server said about the time (422/400), kept until the marketer changes it.
const serverTimeError = ref<string | null>(null)
function chooseMode(next: 'now' | 'later') {
  mode.value = next
  // The first look at the field is a time that works, not an empty box.
  if (next === 'later' && local.value === '') local.value = inputValue(defaultSendAt(clock.refresh()))
}
watch(local, () => (serverTimeError.value = null))
const sendCheck = computed(() => (mode.value === 'later' ? checkSendAt(local.value, clock.value) : null))
const timeError = computed(() => (sendCheck.value && !sendCheck.value.ok ? sendCheck.value.message : serverTimeError.value))
const timePreview = computed(() => {
  const c = sendCheck.value
  return c?.ok ? `Starts ${scheduledAtText(c.iso, clock.value)} (${untilText(c.iso, clock.value)})` : null
})
const scheduling = computed(() => mode.value === 'later')
const timeOk = computed(() => !scheduling.value || sendCheck.value?.ok === true)

// --- the sheet -----------------------------------------------------------------------------------------------
const campaign = computed(() => store.campaign)
const schedule = computed(() => (scheduling.value ? { at: sendCheck.value?.ok ? sendCheck.value.iso : null, now: clock.value } : null))
const rows = computed(() => (campaign.value ? sheetRows({ campaign: campaign.value, check: store.check, app: app.info, schedule: schedule.value }) : []))
const audience = computed(() => store.check?.audience ?? campaign.value?.audience ?? null)
// The sheet shows itself as approved when the stamp has landed, not the moment the server answers: the
// signature is still being drawn until then, and what is stamped is the server's word on it.
const stamped = ref(false)
const approvedAt = computed(() => (stamped.value && campaign.value?.approved_at ? clockMinutes(campaign.value.approved_at) : null))
const queued = computed(() => {
  const s = store.snapshot
  if (!s) return 0
  return Object.values(s.totals).reduce((n, v) => n + v, 0)
})
const sheetState = computed(() => {
  if (!stamped.value) return 'awaiting signature'
  const head = `approved ${approvedAt.value ?? ''}`.trim()
  if (store.scheduledHere) return store.sendAt ? `${head} · scheduled for ${scheduledAtText(store.sendAt, clock.value)}` : head
  return store.snapshot?.materialized_at && queued.value > 0 ? `${head} · ${format(queued.value)} messages queued` : head
})
// The pill is the server's word: the campaign's own status, then the live stream's.
const status = computed(() => (stamped.value ? (store.snapshot?.status ?? campaign.value?.status) : campaign.value?.status) ?? 'draft')

// --- what the signature needs, and why it is not given -------------------------------------------------------
const sheet = useTemplateRef<InstanceType<typeof SignOffSheet>>('sheet')
const ink = ref(false)
const problem = computed(() => store.problem)
const locked = computed(() => !store.canSign || !timeOk.value)
// From the press of the button until the stamp lands: the request is out and the pen is on the line.
const working = ref(false)
const label = computed(() => {
  if (stamped.value) return store.scheduledHere ? 'Scheduled' : 'Approved'
  if (working.value) return 'Signing…'
  if (scheduling.value) return ink.value ? 'Schedule with my signature' : 'Sign and schedule'
  return ink.value ? 'Approve with my signature' : 'Sign and approve'
})
const help = computed(() => {
  if (stamped.value) return store.scheduledHere ? 'Scheduled. Nothing is queued until its time.' : 'Approved. The send is running.'
  if (store.scheduled) return 'Cancel the schedule to sign again.'
  if (scheduling.value && !timeOk.value) return 'Signing is locked until the time is one the server will take.'
  if (store.composing) return `Signing is locked while ${who.value} is drafting this campaign.`
  if (store.blockers.length > 0) return 'Signing is locked until every check in Review passes.'
  if (store.check === null) return 'Signing is locked until the sheet has been filled in.'
  if (ink.value) return 'Signed by hand. Press Approve to stamp it, or clear and sign again.'
  // A name that ends in a full stop ("Elif K.") already closes the sentence.
  return `Draw on the line, or press Sign and approve to sign as ${signAs.value}${/[.!?]$/.test(signAs.value) ? '' : '.'}`
})
const tip = computed(() => {
  if (store.approvedHere || working.value) return 'Already approved'
  if (store.scheduled) return 'It is scheduled: cancel the schedule first'
  if (!timeOk.value) return 'Choose a time from 1 minute to 30 days ahead'
  if (store.composing) return `${who.value} is still drafting`
  if (store.check === null) return 'The sheet is not filled in yet'
  return 'Fix what is marked in Review first'
})

// --- the signature, the stamp, and the press ----------------------------------------------------------------
const started = ref(false)
const stayed = ref(false)
const countdown = ref<number | null>(null)
let timer: ReturnType<typeof setTimeout> | undefined

async function sign() {
  if (!store.canSign || working.value) return
  // The time is judged as it is now, not as it was at the last tick of the clock: a time typed a minute
  // ago may have slipped under the server's lead.
  const at = scheduling.value ? checkSendAt(local.value, clock.refresh()) : null
  if (at && !at.ok) return
  working.value = true
  // The signature draws while the request is in flight: the stamp waits for both, because it is the
  // server's word (who, when) that is stamped, and a refusal takes the signature off the line again.
  const drawing = sheet.value?.sign() ?? Promise.resolve(true)
  const [accepted] = await Promise.all([store.approve(at?.ok ? at.iso : undefined), drawing])
  working.value = false
  if (!accepted) {
    sheet.value?.reset()
    return
  }
  stamped.value = true
  // A schedule has no press to follow (the store opens no stream for it): nothing is queued until its time.
  store.follow()
}

function tick() {
  timer = setTimeout(() => {
    const next = (countdown.value ?? 1) - 1
    if (next <= 0) {
      countdown.value = null
      void router.push({ name: 'live', params: { id: id.value } })
      return
    }
    countdown.value = next
    tick()
  }, 1000)
}

// The stamp has landed: the press is running, and the way on is a countdown, or, with reduced motion,
// nothing moves by itself and the button is where the keyboard is.
async function onStamped() {
  if (store.scheduledHere) return
  started.value = true
  if (reduced()) {
    await nextTick()
    document.querySelector<HTMLElement>('[data-ap="to-live"]')?.focus()
    return
  }
  countdown.value = 3
  tick()
}

function stay() {
  clearTimeout(timer)
  timer = undefined
  countdown.value = null
  stayed.value = true
}

const go = computed(() => {
  if (!started.value) return null
  if (stayed.value) return { text: 'Staying here. The send keeps running; open it whenever you like.', countdown: null, stay: false }
  if (countdown.value !== null) return { text: '', countdown: countdown.value, stay: true }
  return { text: 'Press started. Open the live send when you are ready.', countdown: null, stay: false }
})

const reach = computed(() => (store.press.sms.total || 0) + (store.press.email.total || 0))
const gate = computed(() => {
  const p = app.info?.pacing
  if (!p) return ''
  return p.sms_per_sec === p.email_per_sec ? ` Each channel feeds through a ${format(p.sms_per_sec)}/s gate.` : ` Each channel feeds through its own gate: SMS ${format(p.sms_per_sec)}/s, email ${format(p.email_per_sec)}/s.`
})
const lede = computed(() =>
  stamped.value
    ? `Queued by your signature, each message with its own idempotency key.${gate.value}`
    : `Your signature queues up to ${format(reach.value)} messages, each with its own idempotency key.${gate.value}`,
)
const pressState = computed(() => {
  if (!stamped.value) return 'waiting for your signature'
  const p = app.info?.pacing
  if (!p) return 'running'
  const [sms, email] = [+p.target_sms_per_sec.toFixed(1), +p.target_email_per_sec.toFixed(1)]
  return sms === email ? `running · ${sms}/s per channel` : `running · SMS ${sms}/s · email ${email}/s`
})

onBeforeUnmount(() => {
  clearTimeout(timer)
  lease.stop()
  store.leave()
})

// --- what to say when something is not as it should be ----------------------------------------------------------
interface Notice {
  tone: 'info' | 'warning' | 'error'
  title: string
  text: string
  action?: { label: string; hook: string; run: () => void }
}
// The server refused the time of a schedule: it is said beside the field, not in a banner.
watch(
  () => store.problem,
  (p) => {
    if (p?.kind === 'send_at') serverTimeError.value = p.message
  },
)
// A cancel that did not go through is said by the banner that has the button.
const cancelError = computed(() => (store.scheduled && problem.value?.kind === 'unavailable' ? problem.value.message : null))
const notice = computed<Notice | null>(() => {
  const p = problem.value
  if (p) {
    if (p.kind === 'send_at' || cancelError.value) return null
    switch (p.kind) {
      case 'conflict':
        return {
          tone: 'warning',
          title: 'This draft changed since you opened it',
          text: 'Someone saved a newer version, or it was edited in another tab. Reload to see the latest version, then sign again.',
          action: { label: 'Reload', hook: 'problem-action', run: () => void store.reload() },
        }
      case 'composing':
        return { tone: 'info', title: `${who.value} is drafting this campaign right now`, text: 'You can sign when it has finished. This page looks again every few seconds.' }
      case 'unavailable':
        return { tone: 'error', title: 'Nothing was approved', text: `${p.message} Nothing was queued, so you can sign again.` }
      case 'missing':
        return { tone: 'error', title: 'This campaign no longer exists', text: 'It may have been deleted. Go back to the list of campaigns.' }
      default:
        return null
    }
  }
  // A draft opened while Claude holds it has no failed press behind it: the lease itself is the notice.
  return store.composing ? { tone: 'info', title: `${who.value} is drafting this campaign right now`, text: 'You can sign when it has finished. This page looks again every few seconds.' } : null
})
</script>

<template>
  <div class="ap-head">
    <div class="ap-head__lead">
      <p class="dp-eyebrow" data-ap="eyebrow">
        <span lang="tr">{{ campaign?.name ?? '' }}</span><template v-if="audience"> · {{ format(audience.total) }} people</template>
      </p>
      <h1 class="dp-pagehead__title">Sign off <DpStatusPill :status="status" data-ap="pill" /></h1>
      <p class="dp-pagehead__sub">Read it once more. Nothing is queued until you sign; your signature starts the send.</p>
    </div>
    <div class="ap-head__side">
      <ol class="ap-steps" aria-label="Campaign steps">
        <li class="is-done"><RouterLink :to="{ name: 'compose', params: { id } }">1 Draft ✓</RouterLink></li>
        <li class="is-done"><RouterLink :to="{ name: 'review', params: { id } }">2 Review ✓</RouterLink></li>
        <li aria-current="step">3 Approve</li>
        <li>4 Send</li>
      </ol>
    </div>
  </div>

  <div v-if="store.loadStatus === 'loading'" class="ap-quiet" role="status">Loading the sign-off…</div>

  <DpBanner v-else-if="store.loadStatus === 'error'" class="ap-notice" tone="error" title="This campaign could not be opened" role="alert" data-ap="load-error">
    {{ problemText(store.loadError) }}
    <template #actions><DpButton size="sm" data-ap="load-retry" @click="store.open(id)">Try again</DpButton></template>
  </DpBanner>

  <template v-else-if="store.loadStatus === 'ready' && campaign">
    <DpBanner v-if="store.blockers.length > 0 && !store.approvedHere" class="ap-notice" tone="error" title="The copy has a problem" role="alert" data-ap="blocked">
      Fix it in Review before you sign.
      <ul data-ap="blocked-list">
        <li v-for="(b, i) in store.blockers" :key="i">{{ b }}</li>
      </ul>
      <template #actions><DpButton size="sm" :to="{ name: 'review', params: { id } }">Back to review</DpButton></template>
    </DpBanner>

    <DpBanner v-if="store.checkState === 'error'" class="ap-notice" tone="error" title="The sheet could not be filled in" role="alert" data-ap="check-error">
      {{ problemText(store.checkError) }} Nothing can be signed until it can.
      <template #actions><DpButton size="sm" data-ap="check-retry" @click="store.retryCheck()">Try again</DpButton></template>
    </DpBanner>

    <ScheduledBanner
      v-if="store.scheduled && !store.scheduledHere"
      class="ap-notice"
      :send-at="store.sendAt"
      :busy="store.cancelling"
      :error="cancelError"
      @cancel="store.cancelSchedule()"
    />

    <DpBanner v-if="notice" class="ap-notice" :tone="notice.tone" :title="notice.title" :role="notice.tone === 'error' ? 'alert' : 'status'" data-ap="problem">
      {{ notice.text }}
      <template v-if="notice.action" #actions><DpButton size="sm" :data-ap="notice.action.hook" @click="notice.action.run()">{{ notice.action.label }}</DpButton></template>
      <template v-else-if="problem?.kind === 'missing'" #actions><DpButton size="sm" :to="{ name: 'campaigns' }">Campaigns</DpButton></template>
    </DpBanner>

    <div class="ap-approve">
      <div class="dp-stage ap-desk dp-cq">
        <SignOffSheet
          ref="sheet"
          :title="campaign.name"
          :state="sheetState"
          :rows="rows"
          :sign-as="signAs"
          :time="approvedAt"
          :approved-by="stamped ? campaign.approved_by : null"
          :signed="stamped"
          :busy="working"
          :can-sign="!locked"
          :label="label"
          :help="help"
          :tip="tip"
          @ink="ink = $event"
          @sign="sign"
          @stamped="onStamped"
        >
          <template v-if="!store.scheduled && !stamped" #when>
            <WhenChoice
              :mode="mode"
              :local="local"
              :error="timeError"
              :preview="timePreview"
              :now="clock"
              :zone="zone"
              :disabled="working"
              @update:mode="chooseMode"
              @update:local="local = $event"
            />
          </template>
        </SignOffSheet>
      </div>

      <ScheduledCard
        v-if="store.scheduledHere"
        :id="id"
        :send-at="store.sendAt"
        :busy="store.cancelling"
        :error="cancelError"
        @cancel="store.cancelSchedule()"
      />
      <PressCard
        v-else-if="!store.scheduled"
        :environment="app.environment"
        :state="pressState"
        :lede="lede"
        :press="store.press"
        :running="stamped"
        :pacing="app.info?.pacing ?? null"
        :log="store.log"
        :go="go"
        :live-to="{ name: 'live', params: { id } }"
        @stay="stay"
      />
    </div>
  </template>
</template>
