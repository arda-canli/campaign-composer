<script setup lang="ts">
// Retries by cause (S2): one bar per channel, split by what went wrong with the attempts another one followed. The
// bars share a scale, so a channel with fewer retries has a shorter bar. A replay is a success and is told in
// words, never drawn as a retry.
import { computed } from 'vue'
import type { Channel, RunChannelStats } from '@/api'
import { format } from '@/motion'
import { CHANNEL_NAME } from './figures'
import { retryBars, retryLegend, retryNotes } from './retries'

const props = defineProps<{ runs: ReadonlyArray<{ channel: Channel; run: RunChannelStats }>; duplicates: number | null }>()

const bars = computed(() => retryBars([...props.runs]))
const legend = computed(() => retryLegend([...props.runs]))
const notes = computed(() => retryNotes([...props.runs]))
const retries = computed(() => props.runs.reduce((n, { run }) => n + run.retries, 0))
// The longest bar is the whole width; the rest of a shorter one is left empty.
const scale = computed(() => Math.max(1, ...bars.value.map((b) => b.total)))
const aside = computed(() => `${format(retries.value)} ${retries.value === 1 ? 'retry' : 'retries'} · ${props.duplicates === null ? 'duplicates not measured' : `${format(props.duplicates)} ${props.duplicates === 1 ? 'duplicate' : 'duplicates'} at the provider`}`)
</script>

<template>
  <section class="dp-card" aria-labelledby="rp-retry-h" data-rp="retries">
    <div class="dp-card__head">
      <h2 id="rp-retry-h" class="dp-card__title">Retries by cause</h2>
      <span class="rp-ids"><span class="dp-tag">S2</span></span>
      <span class="dp-card__aside">{{ aside }}</span>
    </div>
    <div class="rp-retry">
      <div v-for="b in bars" :key="b.channel" class="rp-retry__row" :data-rp="`retries-${b.channel}`">
        <span>{{ CHANNEL_NAME[b.channel] }}</span>
        <span class="rp-stack" role="img" :aria-label="b.label">
          <i v-for="s in b.segments" :key="s.cause" :class="`rp-c-${s.cause}`" :data-cause="s.cause" :style="{ flex: s.n }"></i>
          <i v-if="b.total < scale" class="rp-c-none" :style="{ flex: scale - b.total }"></i>
        </span>
        <span>{{ format(b.total) }}</span>
      </div>
      <div v-if="legend.length > 0" class="dp-legend" data-rp="retries-legend">
        <span v-for="l in legend" :key="l.cause" class="dp-legend__item"><i class="dp-legend__key" :class="`rp-c-${l.cause}`"></i>{{ l.label }} <b>{{ format(l.n) }}</b></span>
      </div>
    </div>
    <p v-for="n in notes" :key="n" class="rp-card-note" data-rp="retries-note">{{ n }}</p>
  </section>
</template>
