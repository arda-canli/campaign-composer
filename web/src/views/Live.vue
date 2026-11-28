<script setup lang="ts">
// The live send (FE6, the approved app-live.html): the press as the server's own numbers say it is
// running. One stream of snapshots feeds the counts and the throttle; the run's statistics and what
// the providers counted are read beside it while the campaign moves (stores/live.ts). Nothing here is
// simulated: a figure the server has not given is a dash, and the event log lists only changes this
// page watched happen.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import type { Channel, MessageState } from '@/api'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpCircledZero from '@/components/ds/DpCircledZero.vue'
import DpFlap from '@/components/ds/DpFlap.vue'
import DpStatusPill from '@/components/ds/DpStatusPill.vue'
import DpTally from '@/components/ds/DpTally.vue'
import { format, type FollowTicketInfo } from '@/motion'
import { useAppStore } from '@/stores/app'
import { useLiveStore } from '@/stores/live'
import { problemText } from '@/utils/errors'
import { useNow } from '@/utils/now'
import { scheduleFailureLabel, scheduledAtText, untilText } from '@/utils/schedule'
import { clockTime } from '@/utils/time'
import ServicesStrip from './campaigns/ServicesStrip.vue'
import './live/live.css'
import './shared/shared.css'
import { totalOf } from './shared/counts'
import MessageDrawer from './shared/MessageDrawer.vue'
import EventLog from './live/EventLog.vue'
import PressCard from './live/PressCard.vue'
import StateCard from './live/StateCard.vue'
import ThroughputCard from './shared/ThroughputCard.vue'
import { pressOf, ticketState } from './live/press'
import { m } from './live/messages'
import { signalOf } from './live/signal'
import { tallyItems, type LiveTally } from './live/tallies'
import type { ListTarget } from './shared/useMessageList'

const route = useRoute()
const store = useLiveStore()
const app = useAppStore()

const id = computed(() => String(route.params.id))
watch(id, (value) => void store.open(value), { immediate: true })
onMounted(() => void app.load())
onBeforeUnmount(() => store.leave())

const campaign = computed(() => store.campaign)
const status = computed(() => store.status ?? 'draft')

// --- the header -------------------------------------------------------------------------------------------
const queued = computed(() => {
  const c = store.counts
  return c ? totalOf(c.sms) + totalOf(c.email) : 0
})
const materialized = computed(() => store.snapshot?.materialized_at ?? campaign.value?.materialized_at ?? null)
// --- a campaign waiting for its time (D-023) ----------------------------------------------------------------------------
const clock = useNow()
const startsAt = computed(() => {
  const at = store.sendAt
  return at ? m().scheduledAt(scheduledAtText(at, clock.value), untilText(at, clock.value)) : m().scheduled
})
// A draft that had a schedule which could not start says why: the work is kept, and it can be scheduled again.
const didNotStart = computed(() => scheduleFailureLabel(store.snapshot?.failure_reason ?? campaign.value?.failure_reason))

const approval = computed(() => {
  const c = campaign.value
  if (!c) return ''
  if (store.scheduled) return m().signedBy(c.approved_by)
  const who = m().approvedBy(c.approved_by)
  const when = c.approved_at ? m().approvedAt(clockTime(c.approved_at)) : ''
  const messages = materialized.value ? m().queuedCount(format(queued.value)) : m().queueing
  return `${who}${when}${messages}`
})

// --- a campaign that failed -------------------------------------------------------------------------------
// The reason is the server's own sentence (it fails while the messages are being queued, before any is sent).
const reason = computed(() => {
  const text = (store.snapshot?.failure_reason ?? campaign.value?.failure_reason ?? '').replace(/[.\s]+$/, '')
  return text === '' ? m().noReason : m().reason(text)
})

// --- the signal line and the press -----------------------------------------------------------------------
const gates = computed<Record<Channel, number> | null>(() => {
  const p = app.info?.pacing
  return p ? { sms: p.sms_per_sec, email: p.email_per_sec } : null
})
const signal = computed(() =>
  signalOf({
    status: status.value,
    counts: store.counts,
    pacing: store.snapshot?.pacing ?? null,
    channels: store.channels,
    gates: gates.value,
    finishedAt: store.snapshot?.completed_at ?? campaign.value?.completed_at ?? store.snapshot?.at ?? null,
  }),
)
const targets = computed<Record<Channel, number> | null>(() => {
  const p = app.info?.pacing
  return p ? { sms: p.target_sms_per_sec, email: p.target_email_per_sec } : null
})
const press = computed(() => {
  const counts = store.counts
  return store.channels.map((channel) =>
    pressOf(channel, {
      counts: counts?.[channel] ?? { queued: 0, sending: 0, accepted: 0, delivered: 0, undelivered: 0, failed: 0, skipped: 0 },
      pacing: store.snapshot?.pacing?.[channel],
      status: status.value,
      reach: campaign.value?.audience?.[channel] ?? 0,
    }),
  )
})

// --- the drawer a ticket opens ----------------------------------------------------------------------------
const listing = ref<ListTarget | null>(null)
function openTicket(channel: Channel, info: FollowTicketInfo): void {
  listing.value = { channel, state: ticketState(info.state) }
}
function openState(channel: Channel, state: MessageState): void {
  listing.value = { channel, state }
}

// --- the tallies ------------------------------------------------------------------------------------------
const tiles = computed(() => tallyItems({ counts: store.counts, stats: store.stats, provider: store.provider, finished: store.finished }))
// The ring is drawn when the run is over and every provider could say there were none.
const settled = computed(() => store.status === 'completed')
const ringed = (item: LiveTally) => !item.unknown && item.missing?.length === 0 && item.value === 0
</script>

<template>
  <div v-if="store.loadStatus === 'loading' || store.loadStatus === 'idle'" class="lv-quiet" role="status">{{ m().opening }}</div>

  <template v-else-if="store.loadStatus === 'error'">
    <div class="dp-pagehead">
      <div>
        <p class="dp-eyebrow">{{ m().liveSend }}</p>
        <h1 class="dp-pagehead__title">{{ m().liveSend }}</h1>
      </div>
    </div>
    <DpBanner tone="error" :title="m().couldNotOpen" role="alert" data-lv="load-error">
      {{ problemText(store.loadError) }}
      <template #actions>
        <DpButton size="sm" :to="{ name: 'campaigns' }" data-lv="to-campaigns">{{ m().campaigns }}</DpButton>
        <DpButton size="sm" data-lv="load-retry" @click="store.open(id)">{{ m().tryAgain }}</DpButton>
      </template>
    </DpBanner>
  </template>

  <template v-else-if="campaign">
    <div class="dp-pagehead">
      <div>
        <p class="dp-eyebrow">{{ m().liveSend }}</p>
        <h1 class="dp-pagehead__title"><span lang="tr" data-lv="name">{{ campaign.name }}</span></h1>
        <p v-if="status !== 'draft'" class="dp-pagehead__sub" data-lv="sub">{{ approval }} · <DpStatusPill :status="status" data-lv="pill" /></p>
      </div>
      <div class="dp-pagehead__actions">
        <DpButton v-if="store.finished" variant="primary" size="sm" :to="{ name: 'report', params: { id } }" data-lv="report">{{ m().openReport }}<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></DpButton>
      </div>
    </div>

    <DpBanner v-if="status === 'scheduled'" tone="info" :title="startsAt" role="status" data-lv="scheduled">
      {{ m().scheduledBody }}
      <span v-if="store.cancelError" class="lv-cancel-error" role="alert" data-lv="cancel-error">{{ store.cancelError }}</span>
      <template #actions>
        <DpButton size="sm" :to="{ name: 'campaigns' }" data-lv="to-campaigns-scheduled">{{ m().campaigns }}</DpButton>
        <DpButton size="sm" variant="danger" :loading="store.cancelling" data-lv="cancel-schedule" @click="store.cancelSchedule()">{{ m().cancelSchedule }}</DpButton>
      </template>
    </DpBanner>

    <DpBanner v-else-if="status === 'draft'" tone="info" :title="m().notSent" data-lv="draft">
      <template v-if="didNotStart">{{ m().notStarted(didNotStart) }}</template>
      {{ m().stillDraft }}
      <template #actions><DpButton size="sm" :to="{ name: 'review', params: { id } }" data-lv="to-draft">{{ m().backToDraft }}</DpButton></template>
    </DpBanner>

    <div v-else class="lv">
      <DpBanner v-if="status === 'failed'" tone="error" :title="m().pressStopped" role="alert" data-lv="failed">
        {{ reason }} {{ m().stoppedBody }}
        <template #actions><DpButton size="sm" :to="{ name: 'new' }" data-lv="failed-new">{{ m().newCampaign }}</DpButton></template>
      </DpBanner>

      <div class="lv-signal" :data-phase="signal.phase" data-lv="signal">
        <i class="lv-signal__led" aria-hidden="true"></i>
        <p class="lv-signal__text" role="status" data-lv="signal-text"><b>{{ signal.lead }}</b> {{ signal.rest }}</p>
        <ServicesStrip />
      </div>

      <DpTally :items="tiles" :label="m().headline" class="lv-tally" data-lv="tallies">
        <template #value="{ item }">
          <span v-if="(item as LiveTally).unknown" class="lv-unknown" data-lv="unknown">—</span>
          <DpCircledZero v-else-if="item.key === 'duplicates' && ringed(item as LiveTally)" :value="item.value" :play="settled" size="md" />
          <DpFlap v-else :value="item.value" plain :duration="0.5" :tone="item.key === 'duplicates' && item.value > 0 ? 'alarm' : undefined" />
          <span v-if="(item as LiveTally).of !== undefined" class="lv-of" data-lv="of">/ {{ format((item as LiveTally).of ?? 0) }}</span>
        </template>
      </DpTally>

      <PressCard :channels="press" :gates="gates" :stats="store.stats" @ticket="openTicket" />

      <StateCard :channels="store.channels" :counts="store.counts" @open="openState" />

      <div class="lv-lower">
        <ThroughputCard :channels="store.channels" :stats="store.stats" :provider="store.provider" :gates="gates" :targets="targets" />
        <EventLog :entries="store.log" />
      </div>
    </div>

    <MessageDrawer v-model:target="listing" :campaign-id="id" :counts="store.counts" :reason-label="store.reasonLabel" />
  </template>
</template>
