import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type Campaign, type CampaignStatus, type Channel, type Counts, type LiveHandle, type LiveState, type ProviderStats, type RunStats, type Snapshot } from '@/api'
import { isAbort } from '@/api/problem'
import { useSystemStore } from '@/stores/system'
import { createPoller } from '@/utils/polling'
import { problemText } from '@/utils/errors'
import { isInFlight } from '@/views/campaigns/rows'
import { totalOf } from '@/views/shared/counts'
import { cancelSchedule as cancelScheduleOf } from './unschedule'
import { pauseEntries, pausedOf, retryEntries, skipEntries, skippedOf, statusEntries, type LogEntry, type NewEntry } from '@/views/live/log'

const STATS_EVERY_MS = 3000
const PROVIDER_EVERY_MS = 5000
// As on the Campaigns screen: the strip of service health is a probe the backend counts.
const SYSTEM_EVERY_MS = 15_000

const CHANNELS: readonly Channel[] = ['sms', 'email']
/** The log keeps the newest of this many: a run that flaps for an hour must not grow the page without end. */
const MAX_LOG = 200

function blank() {
  return { status: null as CampaignStatus | null, paused: { sms: false, email: false }, skipped: { sms: 0, email: 0 }, stats: null as RunStats | null }
}

const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))

/**
 * The live screen's data (FE6, F4 F5 S1 S2): the campaign, its one stream of snapshots, and the two
 * reads that explain the numbers (the run's statistics, and what the providers themselves counted).
 *
 * Only a campaign that is still moving (approving, sending) is followed and polled, and only while
 * the page is visible: a finished campaign is read once, because nothing about it changes, and a
 * hidden tab asks for nothing, since the backend counts probes. When the run ends the polling stops
 * after one last read of each, so the page keeps the final numbers. Nothing here is simulated.
 */
export const useLiveStore = defineStore('live', () => {
  const system = useSystemStore()

  const campaignId = ref<string | null>(null)
  const campaign = ref<Campaign | null>(null)
  const loadStatus = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const loadError = ref<ApiError | null>(null)

  const snapshot = ref<Snapshot | null>(null)
  const liveState = ref<LiveState | null>(null)

  const stats = ref<RunStats | null>(null)
  /** The last read of the statistics failed: what is on screen is the last good one. */
  const statsFailed = ref(false)
  const provider = ref<ProviderStats | null>(null)
  const providerFailed = ref(false)

  /** Newest first. Only changes this page watched happen: it starts empty and nothing is added for the time before it opened. */
  const log = ref<LogEntry[]>([])

  // The newest word on the campaign is the stream's; until the first snapshot it is the campaign's own.
  const status = computed<CampaignStatus | null>(() => snapshot.value?.status ?? campaign.value?.status ?? null)
  const counts = computed<Counts | null>(() => snapshot.value?.counts ?? campaign.value?.counts ?? null)
  /** The channels the campaign sends on: the ones whose copy is written, else the ones that have messages. */
  const channels = computed<Channel[]>(() => {
    const c = campaign.value
    if (c && c.channels.length > 0) return c.channels
    const counted = counts.value
    return counted ? CHANNELS.filter((ch) => totalOf(counted[ch]) > 0) : []
  })
  const active = computed(() => status.value !== null && isInFlight(status.value))
  const finished = computed(() => status.value === 'completed' || status.value === 'failed')
  /** It waits for its time (D-023): followed on its stream, but there is no run to read yet. */
  const scheduled = computed(() => status.value === 'scheduled')
  const sendAt = computed(() => (scheduled.value ? (campaign.value?.send_at ?? null) : null))
  const cancelling = ref(false)
  /** Why the last cancel of the schedule did not go through. */
  const cancelError = ref<string | null>(null)

  // Not state: nothing renders from these.
  let epoch = 0
  let handle: LiveHandle | null = null
  // 'polling' while the run moves; 'read' once the one read of a finished campaign is made.
  let phase: 'none' | 'polling' | 'read' = 'none'
  let finalReads: AbortController | null = null
  let lines = 0
  // What the log has already said, so a snapshot that repeats a state (the heartbeat does) says nothing twice.
  let seen: { status: CampaignStatus | null; paused: Record<Channel, boolean>; skipped: Record<Channel, number>; stats: RunStats | null } = blank()

  /** Puts what a diff found at the top of the log, the newest of a batch first. */
  function say(entries: NewEntry[]): void {
    if (entries.length === 0) return
    const added = entries.map((e) => ({ ...e, id: ++lines })).reverse()
    log.value = [...added, ...log.value].slice(0, MAX_LOG)
  }

  function note(s: Snapshot): void {
    say([...(seen.status ? statusEntries(seen.status, s) : []), ...pauseEntries(seen.paused, s), ...skipEntries(seen.skipped, s)])
    seen = { ...seen, status: s.status, paused: pausedOf(seen.paused, s), skipped: skippedOf(s.counts) }
  }

  async function readStats(signal?: AbortSignal): Promise<void> {
    const id = campaignId.value
    if (!id) return
    const mine = epoch
    try {
      const got = await api.getCampaignStats(id, signal)
      if (mine !== epoch) return
      // The first read is what the page starts from; only a rise after it is a change.
      if (seen.stats) say(retryEntries(seen.stats, got))
      seen.stats = got
      stats.value = got
      statsFailed.value = false
    } catch (e) {
      // An abort is the page being hidden or left, not a failure.
      if (isAbort(e) || mine !== epoch) return
      statsFailed.value = true
    }
  }

  async function readProvider(signal?: AbortSignal): Promise<void> {
    const id = campaignId.value
    if (!id) return
    const mine = epoch
    try {
      const got = await api.getProviderStats(id, signal)
      if (mine !== epoch) return
      provider.value = got
      providerFailed.value = false
    } catch (e) {
      if (isAbort(e) || mine !== epoch) return
      providerFailed.value = true
    }
  }

  const pollers = [
    createPoller({ intervalMs: STATS_EVERY_MS, run: (signal) => readStats(signal) }),
    createPoller({ intervalMs: PROVIDER_EVERY_MS, run: (signal) => readProvider(signal) }),
    createPoller({ intervalMs: SYSTEM_EVERY_MS, run: (signal) => system.refresh(signal) }),
  ]

  function readOnce(): void {
    finalReads?.abort()
    const own = new AbortController()
    finalReads = own
    void Promise.all([readStats(own.signal), readProvider(own.signal), system.refresh(own.signal)])
  }

  /** Brings the reading in line with the campaign's status; called after the campaign loads and after every snapshot. */
  function sync(): void {
    if (active.value) {
      if (phase === 'polling') return
      phase = 'polling'
      for (const p of pollers) p.start()
      return
    }
    // A draft has no run to read, and neither has a campaign still waiting for its time.
    if (status.value === null || status.value === 'draft' || status.value === 'scheduled') return
    if (phase === 'polling') for (const p of pollers) p.stop()
    if (phase !== 'read') {
      phase = 'read'
      readOnce()
    }
  }

  function closeStream(): void {
    handle?.close()
    handle = null
  }

  function follow(): void {
    const id = campaignId.value
    if (handle || !id) return
    handle = api.liveStream(
      id,
      (s) => {
        note(s)
        snapshot.value = s
        sync()
        // The last snapshot of a run says everything there is to say: the stream has nothing more to give.
        if (finished.value) closeStream()
      },
      (state) => (liveState.value = state),
    )
  }

  /**
   * What an error code of a message means in words, as the server wrote it for the statistics; null for
   * a code it has not counted yet. The messages carry only the code.
   */
  function reasonLabel(channel: Channel, code: string): string | null {
    return stats.value?.channels[channel]?.reasons.find((r) => r.code === code)?.label ?? null
  }

  /** Forgets everything and stops everything: what the screen does when it goes, and before it opens another campaign. */
  function leave(): void {
    epoch++
    closeStream()
    for (const p of pollers) p.stop()
    finalReads?.abort()
    finalReads = null
    phase = 'none'
    campaignId.value = null
    campaign.value = null
    loadStatus.value = 'idle'
    loadError.value = null
    snapshot.value = null
    liveState.value = null
    stats.value = null
    statsFailed.value = false
    provider.value = null
    providerFailed.value = false
    log.value = []
    seen = blank()
  }

  async function open(id: string): Promise<void> {
    leave()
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
    campaign.value = got
    loadStatus.value = 'ready'
    seen = { ...seen, status: got.status, skipped: skippedOf(got.counts) }
    if (isInFlight(got.status) || got.status === 'scheduled') follow()
    sync()
  }

  /** Takes the schedule off: the campaign is a draft again, and there is nothing left to follow. */
  async function cancelSchedule(): Promise<void> {
    const id = campaignId.value
    const c = campaign.value
    if (!id || !c || cancelling.value || status.value !== 'scheduled') return
    cancelling.value = true
    cancelError.value = null
    const mine = epoch
    try {
      const result = await cancelScheduleOf(id, c.version)
      if (mine !== epoch) return
      if (result.kind === 'failed') {
        cancelError.value = problemText(result.error)
        return
      }
      // A cancel that lost to the start comes back as the campaign it now is; the stream keeps following it.
      const now = result.campaign
      if (now === null) {
        cancelError.value = 'We could not tell whether the schedule was cancelled. Reload the page.'
        return
      }
      campaign.value = now
      snapshot.value = null
      seen = { ...seen, status: now.status }
      if (isInFlight(now.status)) follow()
      else closeStream()
      sync()
    } finally {
      if (mine === epoch) cancelling.value = false
    }
  }

  return {
    campaignId, campaign, loadStatus, loadError,
    snapshot, liveState, stats, statsFailed, provider, providerFailed, log,
    status, counts, channels, active, finished, scheduled, sendAt, cancelling, cancelError,
    reasonLabel, open, cancelSchedule, leave,
  }
})
