<script setup lang="ts">
// The event log (T1): what changed while this page was watching, newest first. An entry exists only for a
// change the page saw (a status, a throttle, consent skips, a rise in retries) and carries the time the
// server gave it. There are no entries for single messages: nothing tells this page when one changed.
import { computed, ref } from 'vue'
import { common } from '@/i18n'
import { clockTime } from '@/utils/time'
import type { LogEntry } from './log'
import { m } from './messages'

const props = defineProps<{ entries: readonly LogEntry[] }>()

type Filter = 'all' | 'sms' | 'email' | 'problems'
const filters = computed<ReadonlyArray<{ key: Filter; label: string }>>(() => [
  { key: 'all', label: m().log.all },
  { key: 'sms', label: common().channel.sms },
  { key: 'email', label: common().channel.email },
  { key: 'problems', label: m().log.problems },
])

const filter = ref<Filter>('all')
const shown = computed(() =>
  props.entries.filter((e) => filter.value === 'all' || e.channel === filter.value || (filter.value === 'problems' && (e.kind === 'err' || e.kind === 'warn'))),
)
const empty = computed(() => (props.entries.length === 0 ? m().log.emptyFresh : m().log.emptyView))
const kindClass = (e: LogEntry): string => (e.kind === 'warn' ? 'lv-log__warn' : e.kind ? `dp-log__item--${e.kind}` : '')
</script>

<template>
  <section class="dp-card lv-logcard" aria-labelledby="lv-log-h" data-lv="log-card">
    <div class="dp-row lv-logcard__head">
      <h2 id="lv-log-h" class="dp-card__title">{{ m().log.title }}</h2>
      <span class="dp-muted lv-logcard__note">{{ m().log.newestFirst }}</span>
      <div class="dp-filter lv-logcard__filter" role="group" :aria-label="m().log.filter" data-lv="log-filter">
        <button v-for="f in filters" :key="f.key" type="button" :aria-pressed="filter === f.key ? 'true' : 'false'" @click="filter = f.key">{{ f.label }}</button>
      </div>
    </div>
    <ol class="dp-log lv-log" :aria-label="m().log.listLabel" data-lv="log">
      <li v-for="e in shown" :key="e.id" class="dp-log__item" :class="kindClass(e)" data-lv="log-item"><time :datetime="e.at">{{ clockTime(e.at) }}</time><span>{{ e.text }}</span></li>
      <li v-if="shown.length === 0" class="dp-log__item" data-lv="log-empty"><span>{{ empty }}</span></li>
    </ol>
  </section>
</template>
