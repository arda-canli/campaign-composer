<script setup lang="ts">
// The Campaigns home (the approved mock app-campaigns.html) on live data: the list with its
// per-row live updates, the headline tiles, the service strip, the filters (kept in the URL) and
// the first-run empty state. Every number on it comes from the API; a number the API cannot give
// is a tile that is left out, never a guess.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpCircledZero from '@/components/ds/DpCircledZero.vue'
import DpFlap from '@/components/ds/DpFlap.vue'
import DpTally, { type TallyItem } from '@/components/ds/DpTally.vue'
import { MAX_LIVE, useCampaignsStore } from '@/stores/campaigns'
import { useSystemStore } from '@/stores/system'
import { problemText } from '@/utils/errors'
import { usePolling } from '@/utils/polling'
import CampaignTable from './campaigns/CampaignTable.vue'
import EmptyCampaigns from './campaigns/EmptyCampaigns.vue'
import ServicesStrip from './campaigns/ServicesStrip.vue'
import './campaigns/campaigns.css'
import { FILTERS, filterCounts, inFilter, isInFlight, matchesSearch, needsYou, type FilterKey } from './campaigns/rows'

const store = useCampaignsStore()
const system = useSystemStore()
const route = useRoute()
const router = useRouter()

// --- filter and search, kept in the URL ------------------------------------------------------
const filter = computed<FilterKey>(() => FILTERS.find((f) => f.key === route.query.filter)?.key ?? 'all')
const search = computed(() => (typeof route.query.q === 'string' ? route.query.q : ''))

function patchQuery(patch: Record<string, string | undefined>) {
  const query: Record<string, unknown> = { ...route.query, ...patch }
  for (const key of Object.keys(query)) if (query[key] === undefined || query[key] === '') delete query[key]
  // replace, not push: a filter is a view of the page, not a place to go back to.
  void router.replace({ query: query as Record<string, string> })
}
const setFilter = (key: FilterKey) => patchQuery({ filter: key === 'all' ? undefined : key })
const showAll = () => patchQuery({ filter: undefined, q: undefined })

// The input keeps what was typed; the URL follows it (and back/forward feeds it), so the caret
// never waits on a navigation.
const typed = ref(search.value)
watch(search, (value) => {
  if (value !== typed.value) typed.value = value
})
watch(typed, (value) => patchQuery({ q: value }))

// --- the list --------------------------------------------------------------------------------
const counts = computed(() => filterCounts(store.rows))
const visible = computed(() => store.rows.filter((r) => inFilter(r, filter.value) && matchesSearch(r, search.value)))

// Streams belong to the rows in view: a row the filter hides gets no stream, and one that
// finishes drops out of "in flight" and loses its stream the moment its last snapshot lands.
const streamIds = computed(() => visible.value.filter((r) => isInFlight(r.status)).map((r) => r.id).slice(0, MAX_LIVE))
watch(streamIds, (ids) => store.syncLive(ids), { immediate: true })

// The relative times move when the rows do (every refresh), which is often enough for "3 min ago".
const now = computed(() => {
  void store.rows
  return new Date()
})

onMounted(() => void store.load())
onBeforeUnmount(() => store.stopLive())
// The list is read again every 10 s: it is how rows without a stream (past the third) stay current.
usePolling(() => store.refresh(), 10_000, { immediate: false })
usePolling((signal) => system.refresh(signal), 15_000)

// --- headline --------------------------------------------------------------------------------
const inFlightRows = computed(() => store.rows.filter((r) => isInFlight(r.status)))

const nowSub = computed(() => {
  const [first, ...rest] = inFlightRows.value
  if (!first) return 'nothing sending'
  return rest.length === 0 ? first.name : `${first.name} and ${rest.length} more`
})

const tiles = computed<TallyItem[]>(() => {
  const waiting = store.rows.filter(needsYou).length
  const items: TallyItem[] = [{ key: 'now', label: 'Sending now', value: inFlightRows.value.length, tone: 'sms', sub: nowSub.value }]
  const week = store.week
  if (week) {
    items.push({
      key: 'week',
      label: 'Sent, last 7 days',
      value: week.sent,
      sub: week.capped ? 'SMS and email · of the last 200 campaigns' : `SMS and email · ${week.campaigns} ${week.campaigns === 1 ? 'campaign' : 'campaigns'}`,
    })
  }
  items.push({ key: 'waiting', label: 'Waiting for you', value: waiting, tone: 'email', sub: waiting > 0 ? 'proposals ready to review' : 'nothing waiting' })
  const dup = store.duplicates
  if (dup) {
    const missing = dup.missing.length > 0 ? ` · ${dup.missing.join(' and ')} not reported` : ''
    items.push({ key: 'duplicates', label: 'Duplicates', value: dup.value, tone: 'leaf', sub: `on the last completed campaign · measured at the provider${missing}` })
  }
  return items
})

// --- states ----------------------------------------------------------------------------------
const empty = computed(() => store.status === 'ready' && store.rows.length === 0 && store.next === null)
const loading = computed(() => (store.status === 'idle' || store.status === 'loading') && store.rows.length === 0)

const servicesDown = computed(() => system.status?.services.filter((s) => s.status === 'down').length ?? 0)
const lede = computed(() => {
  if (empty.value) return servicesDown.value > 0 ? 'Nothing sent yet. A service is down: check Health before your first send.' : system.status ? 'Nothing sent yet. Services are up.' : 'Nothing sent yet.'
  const n = inFlightRows.value.length
  if (n === 0) return 'Nothing is sending right now.'
  if (n === 1) return 'One campaign is sending right now. Its row updates live.'
  return n <= MAX_LIVE ? `${n} campaigns are sending right now. Their rows update live.` : `${n} campaigns are sending right now. The newest ${MAX_LIVE} update live; the rest refresh every 10 seconds.`
})

const announcement = computed(() => (store.status === 'ready' ? `${visible.value.length} of ${store.rows.length} campaigns shown.` : ''))
</script>

<template>
  <div class="dp-pagehead">
    <div>
      <p class="dp-eyebrow">Workspace</p>
      <h1 class="dp-pagehead__title" style="margin-top: 6px">Campaigns</h1>
      <p class="dp-pagehead__sub">{{ lede }}</p>
    </div>
    <div class="dp-pagehead__actions">
      <DpButton variant="primary" :to="{ name: 'new' }"><i class="dp-ico dp-ico--plus" aria-hidden="true"></i>New campaign</DpButton>
    </div>
  </div>

  <DpBanner v-if="store.status === 'error' && store.error" tone="error" title="We could not load your campaigns" role="alert" class="app-banner">
    {{ problemText(store.error) }}
    <template #actions>
      <DpButton size="sm" @click="store.load()"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Retry</DpButton>
    </template>
  </DpBanner>

  <p v-else-if="loading" class="pg-loading" role="status">Loading your campaigns…</p>

  <EmptyCampaigns v-else-if="empty" />

  <template v-else-if="store.status === 'ready'">
    <section class="pg-tally" aria-label="At a glance">
      <DpTally :items="tiles">
        <template #value="{ item }">
          <DpCircledZero v-if="item.key === 'duplicates'" :value="item.value" play />
          <DpFlap v-else :value="item.value" plain :duration="0.5" />
        </template>
      </DpTally>
    </section>

    <ServicesStrip />

    <p v-if="store.refreshFailed" class="pg-note" style="margin-bottom: 10px">Could not refresh just now; showing the last list we could read.</p>

    <div class="pg-tools">
      <div class="dp-filter pg-filter" role="group" aria-label="Show campaigns">
        <button v-for="f in FILTERS" :key="f.key" type="button" :aria-pressed="filter === f.key ? 'true' : 'false'" @click="setFilter(f.key)">
          {{ f.label }}<b>{{ counts[f.key] }}</b>
        </button>
      </div>
      <div class="pg-search">
        <label class="dp-sr" for="campaign-search">Search campaigns</label>
        <input id="campaign-search" v-model="typed" class="dp-input" type="search" placeholder="Search campaigns" autocomplete="off" />
      </div>
    </div>

    <CampaignTable
      :rows="visible"
      :now="now"
      :streams="store.liveState"
      :has-more="store.next !== null"
      :cancelling="store.cancelling"
      :notes="store.notes"
      @show-all="showAll"
      @cancel-schedule="store.cancelSchedule"
    />

    <div v-if="store.next !== null" class="pg-more">
      <span v-if="store.moreError" class="pg-more__err" role="alert">{{ problemText(store.moreError) }}</span>
      <DpButton :loading="store.loadingMore" @click="store.loadMore()">Show more</DpButton>
    </div>
    <p class="dp-sr" role="status">{{ announcement }}</p>
  </template>
</template>
