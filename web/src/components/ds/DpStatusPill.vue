<script setup lang="ts">
// One map from a status word to its pill: campaign status is a round pill in body type,
// message state is a square one in mono ("data, not status"), so the two never get mixed up
// even where they share a word (sending, failed). A word the map does not know is shown
// neutral, with what it says, rather than guessed at.
import { computed } from 'vue'
import { stateLabel } from '@/i18n'

const props = withDefaults(defineProps<{ status: string; kind?: 'campaign' | 'message' }>(), { kind: 'campaign' })

const CAMPAIGN = new Set(['draft', 'approving', 'sending', 'completed', 'failed', 'scheduled'])
const MESSAGE = new Set(['queued', 'sending', 'accepted', 'delivered', 'undelivered', 'failed', 'skipped'])

const classes = computed(() => {
  if (props.kind === 'message') {
    return MESSAGE.has(props.status) ? ['dp-state', `dp-state--${props.status}`] : ['dp-state', 'app-state--unknown']
  }
  // The bare .dp-status is already the neutral look, so an unknown status needs no variant.
  return CAMPAIGN.has(props.status) ? ['dp-status', `dp-status--${props.status}`] : ['dp-status']
})
</script>

<template>
  <span :class="classes">{{ stateLabel(kind, status) }}</span>
</template>
