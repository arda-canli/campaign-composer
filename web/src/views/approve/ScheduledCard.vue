<script setup lang="ts">
// What signing a schedule ends in (D-023): not the press, because nothing is queued yet. It says when the
// send will start, what happens then, and where to go meanwhile. The cancel is the same one the banner has.
import { computed } from 'vue'
import DpButton from '@/components/ds/DpButton.vue'
import { useNow } from '@/utils/now'
import { scheduledAtText, untilText } from '@/utils/schedule'

const props = defineProps<{ id: string; sendAt: string | null; busy: boolean; error: string | null }>()
defineEmits<{ cancel: [] }>()

const now = useNow()
const headline = computed(() => (props.sendAt ? `Scheduled for ${scheduledAtText(props.sendAt, now.value)}` : 'Scheduled'))
const until = computed(() => (props.sendAt ? untilText(props.sendAt, now.value) : null))
</script>

<template>
  <aside class="ap-press" aria-labelledby="scheduled-h" data-ap="scheduled-card">
    <section class="dp-card ap-scheduled">
      <div class="ap-card-h">
        <h2 id="scheduled-h" class="dp-card__title">{{ headline }}<span v-if="until" class="ap-scheduled__until"> ({{ until }})</span></h2>
      </div>
      <p class="ap-lede">
        Nothing has been queued. When the time comes the audience is counted again and each person's consent is checked at that moment, then the send starts. It begins a few seconds after the minute, not on the dot.
      </p>
      <p v-if="error" class="dp-error" role="alert" data-ap="cancel-error"><span>{{ error }}</span></p>
      <div class="dp-row ap-scheduled__actions">
        <DpButton variant="primary" size="sm" :to="{ name: 'campaigns' }" data-ap="to-campaigns">Campaigns</DpButton>
        <DpButton size="sm" :to="{ name: 'live', params: { id } }" data-ap="to-campaign">Open the campaign</DpButton>
        <DpButton size="sm" variant="danger" :loading="busy" data-ap="cancel-schedule" @click="$emit('cancel')">Cancel schedule</DpButton>
      </div>
    </section>
  </aside>
</template>
