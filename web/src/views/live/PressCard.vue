<script setup lang="ts">
// The press (F4 F5 S1): one conveyor per channel, fed by the campaign's own snapshots. A ticket stands for
// a run of messages as the server has handled them; a 429 pause is the conveyor's jam, and the time it
// ends is the throttle's own. Nothing here is a clock: the belt never shows more than the server has said.
import { computed } from 'vue'
import type { Channel, RunStats } from '@/api'
import DpConveyor from '@/components/ds/DpConveyor.vue'
import { format, type FollowTicketInfo } from '@/motion'
import type { PressChannel } from './press'

const props = defineProps<{
  channels: PressChannel[]
  /** The per-channel gate of /v1/app; null until the app has answered. */
  gates: Record<Channel, number> | null
  stats: RunStats | null
}>()
const emit = defineEmits<{ ticket: [channel: Channel, info: FollowTicketInfo] }>()

const NAME: Record<Channel, string> = { sms: 'SMS', email: 'Email' }
const SERVICE: Record<Channel, string> = { sms: 'sms-service', email: 'email-service' }

/** What the statistics counted for a channel that the marketer should see on its belt: the 429s and the replays. */
function tagOf(channel: Channel): { text: string; tone: 'alarm' | 'cobalt' } | null {
  const by = props.stats?.channels[channel]?.retries_by_cause
  if (!by) return null
  const parts: string[] = []
  if (by.rate_limited > 0) parts.push(`${format(by.rate_limited)} × 429`)
  if (by.replays > 0) parts.push(`${format(by.replays)} replayed`)
  return parts.length > 0 ? { text: parts.join(' · '), tone: by.rate_limited > 0 ? 'alarm' : 'cobalt' } : null
}

const gate = computed(() => {
  const g = props.gates
  if (!g) return 'rate gate'
  const names = props.channels.map((c) => c.channel)
  const rates = names.map((c) => g[c])
  return rates.every((r) => r === rates[0]) ? `${format(rates[0] ?? 0)}/s per channel` : names.map((c) => `${NAME[c]} ${format(g[c])}/s`).join(' · ')
})
</script>

<template>
  <section class="dp-card lv-press dp-cq" aria-labelledby="lv-press-h" data-lv="press">
    <div class="dp-card__head">
      <h2 id="lv-press-h" class="dp-card__title">The press</h2>
      <span class="dp-card__aside">Rate gate → provider · {{ gate }} · each ticket stands for a run of messages · click one to see them</span>
    </div>
    <DpConveyor
      v-for="p in channels"
      :key="p.channel"
      :channel="p.channel"
      :title="NAME[p.channel]"
      :caption="`worker → ${SERVICE[p.channel]}`"
      :total="p.total"
      :sent="p.sent"
      :paused="p.paused"
      :pause-text="p.pauseText"
      :done="p.done"
      :rate-per-sec="gates?.[p.channel] || undefined"
      :data-lv="`belt-${p.channel}`"
      @ticket="(info) => emit('ticket', p.channel, info)"
    >
      <p class="dp-conveyor__rate">
        <span class="dp-state" :class="`dp-state--${p.word.kind}`" :data-lv="`rate-${p.channel}`">{{ p.word.text }}</span>
        <span v-if="tagOf(p.channel)" class="dp-tag" :class="`dp-tag--${tagOf(p.channel)?.tone}`" :data-lv="`tag-${p.channel}`">{{ tagOf(p.channel)?.text }}</span>
      </p>
      <p class="lv-delivered" :data-lv="`delivered-${p.channel}`">{{ format(p.delivered) }} delivered</p>
    </DpConveyor>
    <p class="lv-press__foot">
      Each send carries <code>Idempotency-Key = message id = uuid5(campaign · recipient · channel)</code>. A retry reuses the key, so a service that already accepted it answers with the original 202 and sends nothing. Consent is re-checked right before each send.
    </p>
  </section>
</template>
