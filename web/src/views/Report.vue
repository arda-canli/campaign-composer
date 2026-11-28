<script setup lang="ts">
// The campaign report (FE7, the approved app-report.html): the page a reviewer reads to check S1, S2, A2 and F5 for
// one campaign. Every claim on it is a number the server sent, with its source named: never above the cap (measured
// at the provider), every message one final state, no duplicates across the retries, consent re-checked, delivery
// reports applied. A campaign that has not finished shows its partial numbers, labelled. Nothing here is simulated.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import type { Channel } from '@/api'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpStatusPill from '@/components/ds/DpStatusPill.vue'
import { useAppStore } from '@/stores/app'
import { useReportStore } from '@/stores/report'
import { useSystemStore } from '@/stores/system'
import { problemText } from '@/utils/errors'
import { clockTime } from '@/utils/time'
import ClaimsStrip from './report/ClaimsStrip.vue'
import DraftingCard from './report/DraftingCard.vue'
import FunnelCard from './report/FunnelCard.vue'
import HeadlineTiles from './report/HeadlineTiles.vue'
import LanguagesCard from './report/LanguagesCard.vue'
import PeopleRow from './report/PeopleRow.vue'
import PrintRun from './report/PrintRun.vue'
import ReasonsCard from './report/ReasonsCard.vue'
import RetriesCard from './report/RetriesCard.vue'
import './report/report.css'
import { claimsOf } from './report/claims'
import { headlineOf } from './report/headline'
import { estimateOf, peopleOf } from './report/people'
import { receiptOf } from './report/receipt'
import type { ReasonRow } from './report/reasons'
import './shared/shared.css'
import MessageDrawer from './shared/MessageDrawer.vue'
import ThroughputCard from './shared/ThroughputCard.vue'
import type { ListTarget } from './shared/useMessageList'

const route = useRoute()
const store = useReportStore()
const app = useAppStore()
const system = useSystemStore()

const id = computed(() => String(route.params.id))
watch(id, (value) => void store.open(value), { immediate: true })
onMounted(() => void app.load())
onBeforeUnmount(() => store.leave())

const campaign = computed(() => store.campaign)
const finished = computed(() => store.finished)

// --- the numbers ------------------------------------------------------------------------------------------
const runs = computed(() => {
  const stats = store.stats
  return stats ? store.channels.flatMap((channel) => (stats.channels[channel] ? [{ channel, run: stats.channels[channel] }] : [])) : []
})
const gates = computed<Record<Channel, number> | null>(() => {
  const p = app.info?.pacing
  return p ? { sms: p.sms_per_sec, email: p.email_per_sec } : null
})
const targets = computed<Record<Channel, number> | null>(() => {
  const p = app.info?.pacing
  return p ? { sms: p.target_sms_per_sec, email: p.target_email_per_sec } : null
})
const claims = computed(() => (store.stats ? claimsOf({ channels: store.channels, stats: store.stats, provider: store.provider, caps: gates.value, finished: finished.value }) : []))
const people = computed(() => (store.stats ? peopleOf(store.stats.people, finished.value) : null))
const estimate = computed(() => (campaign.value ? estimateOf(campaign.value) : null))
const tiles = computed(() => headlineOf({ runs: runs.value, provider: store.provider, finished: finished.value }))
const receipts = computed(() =>
  runs.value.map(({ channel, run }, i) => {
    const service = `${channel}-service`
    const mode = system.service(service)?.mode
    return {
      channel,
      rows: receiptOf({
        channel,
        index: i + 1,
        run,
        provider: store.provider?.[channel] ?? null,
        cap: gates.value?.[channel],
        approvedBy: campaign.value?.approved_by ?? null,
        approvedAt: campaign.value?.approved_at ?? null,
        service: mode ? `${service} · ${mode}` : service,
        finished: finished.value,
      }),
    }
  }),
)
// Duplicates at the providers, for the retries card: a count only when every channel's provider said.
const duplicates = computed<number | null>(() => {
  const provider = store.provider
  if (!provider || runs.value.some(({ channel }) => provider[channel] == null)) return null
  return runs.value.reduce((n, { channel }) => n + (provider[channel]?.duplicate_recipients ?? 0), 0)
})

// --- the header -------------------------------------------------------------------------------------------
const sendingStart = computed(() => {
  const at = runs.value.flatMap(({ run }) => (run.timing.first_accepted ? [Date.parse(run.timing.first_accepted)] : []))
  return at.length > 0 ? new Date(Math.min(...at)).toISOString() : null
})
const lastReport = computed(() => {
  const at = runs.value.flatMap(({ run }) => (run.timing.last_finished ? [Date.parse(run.timing.last_finished)] : []))
  return at.length > 0 ? new Date(Math.max(...at)).toISOString() : null
})
const approval = computed(() => {
  const c = campaign.value
  if (!c) return ''
  const who = c.approved_by ? `Approved by ${c.approved_by}` : 'Approved'
  const at = c.approved_at ? ` at ${clockTime(c.approved_at)}` : ''
  const start = sendingStart.value
  if (!start) return `${who}${at}`
  if (!finished.value) return `${who}${at} · sending since ${clockTime(start)} · still running`
  const end = lastReport.value
  return `${who}${at} · sending ${clockTime(start)}${end ? ` → last delivery report ${clockTime(end)}` : ''}`
})
const asOf = computed(() => (store.stats ? clockTime(store.stats.generated_at) : null))
// The reason is the server's own sentence (a campaign fails while its messages are being queued, before any is sent).
const reason = computed(() => {
  const text = (campaign.value?.failure_reason ?? '').replace(/[.\s]+$/, '')
  return text === '' ? 'The server did not say why.' : `Reason: ${text}.`
})

// --- the drawer a reason opens ----------------------------------------------------------------------------
const listing = ref<ListTarget | null>(null)
function openReason(row: ReasonRow): void {
  listing.value = { channel: row.channel, state: row.state, code: row.code, count: row.count }
}
</script>

<template>
  <div v-if="store.loadStatus === 'loading' || store.loadStatus === 'idle'" class="rp-quiet" role="status">Printing the report…</div>

  <template v-else-if="store.loadStatus === 'error'">
    <div class="dp-pagehead">
      <div>
        <p class="dp-eyebrow">Report</p>
        <h1 class="dp-pagehead__title">Campaign report</h1>
      </div>
    </div>
    <DpBanner tone="error" title="This campaign could not be opened" role="alert" data-rp="load-error">
      {{ problemText(store.loadError) }}
      <template #actions>
        <DpButton size="sm" :to="{ name: 'campaigns' }" data-rp="to-campaigns">Campaigns</DpButton>
        <DpButton size="sm" data-rp="load-retry" @click="store.open(id)">Try again</DpButton>
      </template>
    </DpBanner>
  </template>

  <template v-else-if="campaign">
    <div class="dp-pagehead">
      <div>
        <p class="dp-eyebrow">Report · <span class="rp-ids"><span class="dp-tag">F5</span><span class="dp-tag">S1</span><span class="dp-tag">S2</span></span></p>
        <h1 class="dp-pagehead__title"><span lang="tr" data-rp="name">{{ campaign.name }}</span></h1>
        <p v-if="campaign.status !== 'draft'" class="dp-pagehead__sub" data-rp="sub">{{ approval }} · <DpStatusPill :status="campaign.status" data-rp="pill" /></p>
      </div>
      <div class="dp-pagehead__actions">
        <DpButton size="sm" :to="{ name: 'live', params: { id } }" data-rp="live-link">Live send</DpButton>
        <DpButton variant="primary" size="sm" :to="{ name: 'campaigns' }" data-rp="campaigns-link">Campaigns<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></DpButton>
      </div>
    </div>

    <DpBanner v-if="campaign.status === 'draft'" tone="info" title="This campaign has not been sent" data-rp="draft">
      It is still a draft, so there is no run to report. The report is printed once the press has run.
      <template #actions><DpButton size="sm" :to="{ name: 'review', params: { id } }" data-rp="to-draft">Back to the draft</DpButton></template>
    </DpBanner>

    <div v-else class="rp">
      <DpBanner v-if="campaign.status === 'failed'" tone="error" title="The press stopped" role="alert" data-rp="failed">
        {{ reason }} Nothing more was sent. Messages that were still queued were failed, so none is left waiting.
      </DpBanner>

      <DpBanner v-if="!finished && campaign.status !== 'failed'" tone="warning" title="This campaign is still sending" data-rp="sending">
        <template v-if="asOf && store.channels.length > 0">These numbers are as of {{ asOf }}: they are partial, and they keep changing until the last delivery report arrives.</template>
        <template v-else>The numbers will appear as soon as the first message has been queued.</template>
        <template #actions>
          <DpButton size="sm" :to="{ name: 'live', params: { id } }" data-rp="to-live">Open the live send</DpButton>
          <DpButton size="sm" :loading="store.refreshing" data-rp="read-again" @click="store.refresh()">Read again</DpButton>
        </template>
      </DpBanner>

      <DpBanner v-if="store.statsFailed && !store.stats" tone="error" title="The numbers of this run could not be read" role="alert" data-rp="stats-error">
        Nothing on this page is claimed until they can be: a number that was not read is not a zero.
        <template #actions><DpButton size="sm" data-rp="stats-retry" @click="store.refresh()">Try again</DpButton></template>
      </DpBanner>
      <p v-else-if="!store.stats" class="rp-quiet" role="status" data-rp="reading">Reading the numbers of this run…</p>

      <!-- A campaign still being queued has nothing yet, and its banner above says so; only a finished one with nothing queued needs this. -->
      <DpBanner v-else-if="store.channels.length === 0 && finished" tone="info" title="Nothing was queued" data-rp="nothing">
        There was nobody to send to, so no message was created and there is no run to report.
        <template #actions><DpButton size="sm" :to="{ name: 'campaigns' }">Campaigns</DpButton></template>
      </DpBanner>

      <template v-else-if="store.channels.length > 0">
        <p v-if="store.statsFailed" class="rp-quiet" role="status" data-rp="stale">The last read of the numbers failed, so these are from the read before it{{ asOf ? ` (${asOf})` : '' }}.</p>

        <ClaimsStrip :claims="claims" />
        <p class="rp-caption" data-rp="messages-head">Messages · every SMS and email counted on its own</p>
        <HeadlineTiles :tiles="tiles" :finished="finished" />
        <PeopleRow v-if="people" :people="people" :estimate="estimate" />
        <PrintRun :receipts="receipts" />

        <div class="rp-two">
          <FunnelCard :runs="runs" />
          <ThroughputCard
            :channels="store.channels"
            :stats="store.stats"
            :provider="store.provider"
            :gates="gates"
            :targets="targets"
            title="Rate against the limit"
            aside="messages per second · the limit and target of the app's own pacing"
            :tags="['S1']"
          />
        </div>

        <LanguagesCard v-if="runs.some((r) => r.run.languages.length > 0)" :runs="runs" />

        <div class="rp-two">
          <ReasonsCard :runs="runs" :approved-by="campaign.approved_by" @open="openReason" />
          <RetriesCard :runs="runs" :duplicates="duplicates" />
        </div>
      </template>

      <DraftingCard :runs="store.runs" :failed="store.runsFailed" @retry="store.refresh()" />

      <div class="rp-actions">
        <DpButton :to="{ name: 'live', params: { id } }" data-rp="back-to-live">Back to the live send</DpButton>
      </div>
    </div>

    <MessageDrawer v-model:target="listing" :campaign-id="id" :counts="campaign.counts" :reason-label="store.reasonLabel" />
  </template>
</template>
