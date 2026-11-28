<script setup lang="ts">
import type { LiveState } from '@/api'
import DpButton from '@/components/ds/DpButton.vue'
import CampaignRow from './CampaignRow.vue'
import { m } from './messages'
import type { Row } from './rows'

defineProps<{
  rows: readonly Row[]
  now: Date
  streams: Record<string, LiveState>
  hasMore: boolean
  /** Rows whose schedule is being cancelled, and what a cancel that did not go through has to say, by campaign id. */
  cancelling?: Record<string, true>
  notes?: Record<string, string>
}>()
defineEmits<{ showAll: []; cancelSchedule: [id: string] }>()
</script>

<template>
  <div class="dp-table-wrap pg-wrap">
    <table class="dp-table pg-camps">
      <caption class="dp-sr">{{ m().table.caption }}</caption>
      <thead>
        <tr>
          <th scope="col">{{ m().table.campaign }}</th>
          <th scope="col">{{ m().table.status }}</th>
          <th scope="col">{{ m().table.progress }}</th>
          <th scope="col" class="is-num">{{ m().table.sent }}</th>
          <th scope="col" class="is-num">{{ m().table.delivered }}</th>
          <th scope="col">{{ m().table.updated }}</th>
        </tr>
      </thead>
      <tbody>
        <CampaignRow
          v-for="row in rows"
          :key="row.id"
          :row="row"
          :now="now"
          :stream="streams[row.id]"
          :cancelling="cancelling?.[row.id] === true"
          :note="notes?.[row.id]"
          @cancel-schedule="$emit('cancelSchedule', row.id)"
        />
        <tr v-if="rows.length === 0" class="pg-none">
          <td colspan="6">
            {{ hasMore ? m().table.noneLoaded : m().table.none }}
            <DpButton variant="ghost" size="sm" @click="$emit('showAll')">{{ m().table.showAll }}</DpButton>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
