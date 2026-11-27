<script setup lang="ts">
// The press (F4, F5): two conveyors that wait for the signature and then follow the campaign's own live
// stream, not a simulation. Each channel's meter is what the server's snapshots count as handled; a 429
// pause is the conveyor's jam; the log is what the server said happened. Nothing here is invented.
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpConveyor from '@/components/ds/DpConveyor.vue'
import type { Channel, Pacing } from '@/api'
import type { LogLine, PressChannel } from '@/stores/approval'
import { clockTime } from '@/utils/time'

defineProps<{
  environment: 'demo' | 'uat' | null
  state: string
  lede: string
  press: Record<Channel, PressChannel>
  /** The press has started: the conveyors are fed by the live stream. */
  running: boolean
  pacing: Pacing | null
  log: LogLine[]
  /** The line under the buttons once the press has started; null before. */
  go: { text: string; countdown: number | null; stay: boolean } | null
  liveTo: { name: string; params: { id: string } }
}>()
const emit = defineEmits<{ stay: [] }>()

const CHANNELS = ['sms', 'email'] as const
const TITLE: Record<Channel, string> = { sms: 'SMS', email: 'Email' }

function word(c: PressChannel, running: boolean): { text: string; kind: string } {
  if (c.done) return { text: 'done', kind: 'delivered' }
  if (c.paused) return { text: 'paused', kind: 'failed' }
  if (!running) return { text: 'waiting', kind: 'queued' }
  return c.sent > 0 ? { text: 'sending', kind: 'sending' } : { text: 'queued', kind: 'queued' }
}
</script>

<template>
  <aside class="ap-press" aria-labelledby="press-h">
    <DpBanner v-if="environment === 'uat'" data-ap="mode-banner" title="UAT mode">Email goes through the real provider to the allowlisted inbox only; SMS is still a mock.</DpBanner>
    <DpBanner v-else data-ap="mode-banner" title="Demo mode">Both providers are mocks that answer like Twilio and Resend, with latency, errors and 429s. Nothing reaches a real person.</DpBanner>
    <section class="dp-card ap-pressbox dp-cq">
      <div class="ap-card-h">
        <h2 id="press-h" class="dp-card__title">The press</h2>
        <span class="dp-card__aside" data-ap="press-state">{{ state }}</span>
      </div>
      <p class="ap-lede" data-ap="press-lede">{{ lede }}</p>
      <DpConveyor
        v-for="ch in CHANNELS"
        :key="ch"
        :channel="ch"
        :title="TITLE[ch]"
        :total="press[ch].total"
        :sent="press[ch].sent"
        :paused="press[ch].paused"
        :pause-text="`PAUSED · 429`"
        :done="press[ch].done"
        :rate-per-sec="(ch === 'sms' ? pacing?.sms_per_sec : pacing?.email_per_sec) || undefined"
        :data-ap="`belt-${ch}`"
      >
        <p class="dp-conveyor__rate ap-conveyor-rate"><span class="dp-state" :class="`dp-state--${word(press[ch], running).kind}`" :data-ap="`rate-${ch}`">{{ word(press[ch], running).text }}</span></p>
      </DpConveyor>
      <div v-if="go" class="ap-go" data-ap="go">
        <p class="ap-go__t" data-ap="go-text" role="status">
          <template v-if="go.countdown !== null">Press started. Opening live send in <b data-ap="countdown">{{ go.countdown }}</b> s</template>
          <template v-else>{{ go.text }}</template>
        </p>
        <div class="dp-row">
          <DpButton v-if="go.stay" size="sm" data-ap="stay" @click="emit('stay')">Stay here</DpButton>
          <DpButton variant="primary" size="sm" :to="liveTo" data-ap="to-live">Go to live send<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></DpButton>
        </div>
      </div>
      <ol class="dp-log ap-log" data-ap="log" aria-label="Event log, newest first">
        <li v-for="l in log" :key="l.id" class="dp-log__item" :class="l.kind && `dp-log__item--${l.kind}`"><time>{{ clockTime(l.at) }}</time><span>{{ l.text }}</span></li>
      </ol>
    </section>
  </aside>
</template>
