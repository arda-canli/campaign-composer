<script setup lang="ts">
import type { LiveState } from '@/api'
import DpButton from '@/components/ds/DpButton.vue'
import CampaignRow from './CampaignRow.vue'
import type { Row } from './rows'

defineProps<{ rows: readonly Row[]; now: Date; streams: Record<string, LiveState>; hasMore: boolean }>()
defineEmits<{ showAll: [] }>()
</script>

<template>
  <div class="dp-table-wrap pg-wrap">
    <table class="dp-table pg-camps">
      <caption class="dp-sr">Campaigns, most recent first.</caption>
      <thead>
        <tr>
          <th scope="col">Campaign</th>
          <th scope="col">Status</th>
          <th scope="col">Progress per channel</th>
          <th scope="col" class="is-num">Sent</th>
          <th scope="col" class="is-num">Delivered</th>
          <th scope="col">Updated</th>
        </tr>
      </thead>
      <tbody>
        <CampaignRow v-for="row in rows" :key="row.id" :row="row" :now="now" :stream="streams[row.id]" />
        <tr v-if="rows.length === 0" class="pg-none">
          <td colspan="6">
            {{ hasMore ? 'None of the campaigns loaded so far match.' : 'No campaigns match.' }}
            <DpButton variant="ghost" size="sm" @click="$emit('showAll')">Show all</DpButton>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
