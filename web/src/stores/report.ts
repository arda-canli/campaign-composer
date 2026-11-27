import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as api from '@/api'
import { ApiError, ClientCode, type Campaign, type CampaignStatus, type Channel, type ComposeRun, type ProviderStats, type RunStats } from '@/api'
import { isAbort } from '@/api/problem'
import { useSystemStore } from '@/stores/system'

const CHANNELS: readonly Channel[] = ['sms', 'email']

const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))

/**
 * The campaign report's data (FE7, F5 S1 S2 A2): the campaign, then what explains it, each read once: the run's
 * statistics, what the providers themselves counted, and how the campaign was drafted. A finished campaign does not
 * change, so nothing polls; one still being sent is read as it stands and read again when the person asks. Each part
 * fails on its own: a number that could not be read is missing, never zero, and the page says which.
 */
export const useReportStore = defineStore('report', () => {
  const system = useSystemStore()

  const campaignId = ref<string | null>(null)
  const campaign = ref<Campaign | null>(null)
  const loadStatus = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
  const loadError = ref<ApiError | null>(null)

  const stats = ref<RunStats | null>(null)
  /** The last read of the statistics failed: what is shown, if anything, is the last good one. */
  const statsFailed = ref(false)
  const provider = ref<ProviderStats | null>(null)
  const providerFailed = ref(false)
  /** Newest first, as the server lists them; null until read (an empty list is a campaign drafted by hand). */
  const runs = ref<ComposeRun[] | null>(null)
  const runsFailed = ref(false)
  const refreshing = ref(false)

  const status = computed<CampaignStatus | null>(() => campaign.value?.status ?? null)
  const finished = computed(() => status.value === 'completed' || status.value === 'failed')
  /** The channels that sent something, in the order of the page: a channel with no messages has no print run. */
  const channels = computed<Channel[]>(() => CHANNELS.filter((c) => stats.value?.channels[c] != null))

  // Not state: nothing renders from it. A new open or a leave makes every read still in flight stale.
  let epoch = 0

  async function readPart<T>(mine: number, read: () => Promise<T>, done: (value: T) => void, failed: (flag: boolean) => void): Promise<void> {
    try {
      const got = await read()
      if (mine !== epoch) return
      done(got)
      failed(false)
    } catch (e) {
      if (isAbort(e) || mine !== epoch) return
      failed(true)
    }
  }

  async function readAll(id: string, mine: number): Promise<void> {
    await Promise.all([
      readPart(mine, () => api.getCampaignStats(id), (v) => (stats.value = v), (f) => (statsFailed.value = f)),
      readPart(mine, () => api.getProviderStats(id), (v) => (provider.value = v), (f) => (providerFailed.value = f)),
      readPart(mine, () => api.getComposeRuns(id), (v) => (runs.value = v.runs), (f) => (runsFailed.value = f)),
      // The services' modes name the provider on a print run; a failure is no news here.
      system.refresh(),
    ])
  }

  function leave(): void {
    epoch++
    campaignId.value = null
    campaign.value = null
    loadStatus.value = 'idle'
    loadError.value = null
    stats.value = null
    statsFailed.value = false
    provider.value = null
    providerFailed.value = false
    runs.value = null
    runsFailed.value = false
    refreshing.value = false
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
    // A draft has not been sent: there is no run to report.
    if (got.status === 'draft') return
    await readAll(id, mine)
  }

  /** Reads everything again, the campaign too, so a campaign that finished meanwhile says so. Keeps what is shown when a read fails. */
  async function refresh(): Promise<void> {
    const id = campaignId.value
    if (!id || loadStatus.value !== 'ready') return
    const mine = epoch
    refreshing.value = true
    try {
      await Promise.all([
        readPart(mine, () => api.getCampaign(id), (v) => (campaign.value = v), () => undefined),
        readAll(id, mine),
      ])
    } finally {
      if (mine === epoch) refreshing.value = false
    }
  }

  /**
   * What an error code of a message means in words, as the server wrote it for the statistics; null for a code it
   * has not counted. The message list carries only the code.
   */
  function reasonLabel(channel: Channel, code: string): string | null {
    return stats.value?.channels[channel]?.reasons.find((r) => r.code === code)?.label ?? null
  }

  return { campaignId, campaign, loadStatus, loadError, stats, statsFailed, provider, providerFailed, runs, runsFailed, refreshing, status, finished, channels, open, refresh, leave, reasonLabel }
})
