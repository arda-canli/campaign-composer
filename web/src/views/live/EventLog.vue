<script setup lang="ts">
// The event log (T1): what changed while this page was watching, newest first. An entry exists only for a
// change the page saw (a status, a throttle, consent skips, a rise in retries) and carries the time the
// server gave it. There are no entries for single messages: nothing tells this page when one changed.
import { computed, ref } from 'vue'
import { clockTime } from '@/utils/time'
import type { LogEntry } from './log'

const props = defineProps<{ entries: readonly LogEntry[] }>()

type Filter = 'all' | 'sms' | 'email' | 'problems'
const FILTERS: ReadonlyArray<{ key: Filter; label: string }> = [
  { key: 'all', label: 'All' },
  { key: 'sms', label: 'SMS' },
  { key: 'email', label: 'Email' },
  { key: 'problems', label: 'Problems' },
]

const filter = ref<Filter>('all')
const shown = computed(() =>
  props.entries.filter((e) => filter.value === 'all' || e.channel === filter.value || (filter.value === 'problems' && (e.kind === 'err' || e.kind === 'warn'))),
)
const empty = computed(() =>
  props.entries.length === 0 ? 'Nothing has changed since this page opened. The log lists what changes while you watch.' : 'Nothing in this view yet.',
)
const kindClass = (e: LogEntry): string => (e.kind === 'warn' ? 'lv-log__warn' : e.kind ? `dp-log__item--${e.kind}` : '')
</script>

<template>
  <section class="dp-card lv-logcard" aria-labelledby="lv-log-h" data-lv="log-card">
    <div class="dp-row lv-logcard__head">
      <h2 id="lv-log-h" class="dp-card__title">Event log</h2>
      <span class="dp-muted lv-logcard__note">newest first</span>
      <div class="dp-filter lv-logcard__filter" role="group" aria-label="Filter events" data-lv="log-filter">
        <button v-for="f in FILTERS" :key="f.key" type="button" :aria-pressed="filter === f.key ? 'true' : 'false'" @click="filter = f.key">{{ f.label }}</button>
      </div>
    </div>
    <ol class="dp-log lv-log" aria-label="Event log, newest first" data-lv="log">
      <li v-for="e in shown" :key="e.id" class="dp-log__item" :class="kindClass(e)" data-lv="log-item"><time :datetime="e.at">{{ clockTime(e.at) }}</time><span>{{ e.text }}</span></li>
      <li v-if="shown.length === 0" class="dp-log__item" data-lv="log-empty"><span>{{ empty }}</span></li>
    </ol>
  </section>
</template>
