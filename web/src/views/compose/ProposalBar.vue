<script setup lang="ts">
// The checks on the proposal, and the way on (F3): each check is read from what the proposal
// carries, and Review proposal opens the review of this campaign. The bar sticks to the bottom of
// the page while the proposal is long.
import DpButton from '@/components/ds/DpButton.vue'
import { format } from '@/motion'
import { m } from './messages'
import type { CheckItem } from './proposal'

defineProps<{
  items: CheckItem[]
  /** The most messages the campaign can send, from the server's counts per channel; null when there is no channel to count. */
  messages: number | null
  campaignId: string
  /** A run is writing: the draft is about to change, so the way on waits for it. */
  waiting: boolean
}>()
</script>

<template>
  <div class="cp-actionbar" role="region" :aria-label="m().bar.region">
    <div class="dp-checks" :aria-label="m().bar.checks">
      <span v-for="c in items" :key="c.key" class="dp-checks__item" :class="{ 'is-bad': c.ok === false }">
        <span class="dp-check" :class="{ 'dp-check--bad': c.ok === false, 'dp-check--pending': c.ok === null }" aria-hidden="true"></span>{{ c.text }}
      </span>
    </div>
    <div class="cp-actionbar__go">
      <span v-if="messages !== null" class="cp-hint" data-cp="queue-hint">{{ m().bar.upTo(format(messages)) }}</span>
      <DpButton variant="primary" :to="{ name: 'review', params: { id: campaignId } }" :disabled="waiting" :tip="m().bar.wait">
        {{ m().bar.review }}<i class="dp-ico dp-ico--arrow" aria-hidden="true"></i>
      </DpButton>
    </div>
  </div>
</template>
