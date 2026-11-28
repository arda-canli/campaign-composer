<script setup lang="ts">
// One row of the Campaigns table (the approved mock's <tr>). The whole row is a target, but the
// name is the real link: keyboard and screen-reader users get an <a>, and a click anywhere else
// on the row does the same thing.
import { computed } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import type { LiveState } from '@/api'
import DpButton from '@/components/ds/DpButton.vue'
import DpFlap from '@/components/ds/DpFlap.vue'
import DpStatusPill from '@/components/ds/DpStatusPill.vue'
import { common } from '@/i18n'
import { format } from '@/motion'
import { absoluteTime, clockTime, relativeTime } from '@/utils/time'
import { m } from './messages'
import { destination, isInFlight, progressNote, progressOf, statusPhrase, type Row } from './rows'
import { deliveredPercent, sentOf, totalOf } from '../shared/counts'

const props = defineProps<{ row: Row; now: Date; stream?: LiveState; cancelling?: boolean; note?: string }>()
defineEmits<{ cancelSchedule: [] }>()
const router = useRouter()

const channelName = (channel: 'sms' | 'email' | 'all') => (channel === 'all' ? m().row.all : common().channel[channel])

const inFlight = computed(() => isInFlight(props.row.status))
// A draft and a scheduled campaign have sent nothing yet: the numbers are dashes.
const unsent = computed(() => props.row.status === 'draft' || props.row.status === 'scheduled')
const phrase = computed(() => statusPhrase(props.row, props.now))
const scheduled = computed(() => props.row.status === 'scheduled')
const to = computed(() => destination(props.row))
const sent = computed(() => sentOf(props.row.totals))
const total = computed(() => totalOf(props.row.totals))
const percent = computed(() => deliveredPercent(props.row.totals))
// Bars are for a campaign that is moving; a finished one says what happened in words.
const bars = computed(() => (inFlight.value ? progressOf(props.row) : []))
const progress = computed(() => progressNote(props.row))
const fraction = (done: number, of: number) => (of > 0 ? (Math.round((done / of) * 1000) / 1000).toFixed(3) : '0')

// The stream is lost: the numbers on the row are the last ones it carried.
const reconnecting = computed(() => props.stream === 'lost')

function onRowClick(event: MouseEvent) {
  // A link or button inside the row handles its own click.
  if ((event.target as HTMLElement).closest('a, button')) return
  void router.push(to.value)
}
</script>

<template>
  <tr :class="{ 'is-live': inFlight }" :data-id="row.id" :data-status="row.status" @click="onRowClick">
    <td>
      <RouterLink class="dp-table__link" :to="to">{{ row.name }}</RouterLink>
      <span class="pg-sub" :class="{ 'pg-sub--bad': phrase.bad }">{{ phrase.text }}</span>
      <span v-if="note" class="pg-sub pg-sub--bad" role="status" data-pg="note">{{ note }}</span>
    </td>
    <td :data-label="m().table.status"><DpStatusPill :status="row.status" /></td>
    <td :data-label="m().row.progress" class="pg-c-prog">
      <span v-if="bars.length" class="pg-prog">
        <span v-for="bar in bars" :key="bar.channel" class="pg-prog__row">
          <span class="pg-prog__ch">{{ channelName(bar.channel) }}</span>
          <span class="dp-progress" :class="bar.channel !== 'all' && `dp-progress--${bar.channel}`" :style="{ '--p': fraction(bar.done, bar.total) }"><i></i></span>
          <span class="pg-prog__val">{{ format(bar.done) }} / {{ format(bar.total) }}</span>
        </span>
      </span>
      <span v-else class="pg-note">{{ progress }}</span>
      <DpButton v-if="scheduled" class="pg-cancel" variant="danger" size="sm" :loading="cancelling" data-pg="cancel-schedule" @click="$emit('cancelSchedule')">{{ m().row.cancelSchedule }}</DpButton>
    </td>
    <td :data-label="m().table.sent" class="is-num">
      <template v-if="unsent">–</template>
      <span v-else-if="inFlight" class="pg-num"><DpFlap size="xs" :value="sent" :duration="0.4" /> <span class="pg-of">/ {{ format(total) }}</span></span>
      <template v-else>{{ format(sent) }}</template>
    </td>
    <td :data-label="m().table.delivered" class="is-num">
      <template v-if="unsent">–</template>
      <span v-else-if="inFlight" class="pg-num"><DpFlap size="xs" :value="row.totals.delivered" :duration="0.4" /> <span class="pg-of">{{ m().row.callbacks }}</span></span>
      <span v-else-if="percent" class="pg-num"><span>{{ format(row.totals.delivered) }}</span> <span class="pg-of">{{ percent }}</span></span>
      <template v-else>–</template>
    </td>
    <td :data-label="m().table.updated">
      <span v-if="row.live_at && !reconnecting" class="pg-live"><i aria-hidden="true"></i><span>{{ m().row.live }} · <DpFlap size="xs" plain :value="clockTime(row.live_at)" /></span></span>
      <span v-else-if="row.live_at" class="pg-note">{{ m().row.reconnecting }}</span>
      <time v-else class="pg-note" :datetime="row.updated_at" :title="absoluteTime(row.updated_at)">{{ relativeTime(row.updated_at, now) }}</time>
    </td>
  </tr>
</template>
