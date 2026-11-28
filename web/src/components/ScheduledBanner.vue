<script setup lang="ts">
// The banner of every screen that shows a campaign waiting for its time (D-023): it cannot be edited
// while it is scheduled, and the way back is to cancel the schedule. The same words on Compose, Review
// and Approve, so a marketer who meets it twice meets the same thing.
import { computed } from 'vue'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import { scheduled as m } from '@/components/messages'
import { useNow } from '@/utils/now'
import { scheduledAtText, untilText } from '@/utils/schedule'

const props = defineProps<{
  sendAt: string | null
  /** The cancel is out: the button is off, so a second press sends no second request. */
  busy?: boolean
  /** Why the last cancel did not go through. */
  error?: string | null
}>()
defineEmits<{ cancel: [] }>()

const now = useNow()
const title = computed(() => (props.sendAt ? m().title(scheduledAtText(props.sendAt, now.value), untilText(props.sendAt, now.value)) : m().titleBare))
</script>

<template>
  <DpBanner tone="info" :title="title" role="status" data-sched="banner">
    <!-- The explicit space keeps the title and the sentence apart where the two are read as one line. -->
    {{ ' ' }}{{ m().text }}
    <span v-if="error" class="sched-error" role="alert" data-sched="error">{{ error }}</span>
    <template #actions>
      <DpButton size="sm" variant="danger" :loading="busy" data-sched="cancel" @click="$emit('cancel')">{{ m().cancel }}</DpButton>
    </template>
  </DpBanner>
</template>

<style scoped>
.sched-error { display: block; margin-top: 4px; color: var(--dp-alarm-ink); }
</style>
