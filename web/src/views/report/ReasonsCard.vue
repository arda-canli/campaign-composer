<script setup lang="ts">
// Not delivered, by reason (F5, A2): every way a message ended without arriving, the biggest first on one scale. A
// row is a button: it opens the messages that ended that way in a drawer, and from there each one's own receipt.
// The words under the list are the mock's, said only for the kinds of loss this run had.
import { computed } from 'vue'
import type { Channel, RunChannelStats } from '@/api'
import { format } from '@/motion'
import { stateLabel } from '@/i18n'
import { m } from './messages'
import { explanations, notDelivered, reasonRows, type ReasonRow } from './reasons'

const props = defineProps<{ runs: ReadonlyArray<{ channel: Channel; run: RunChannelStats }>; approvedBy: string | null }>()
const emit = defineEmits<{ open: [row: ReasonRow] }>()

const rows = computed(() => reasonRows([...props.runs]))
const total = computed(() => notDelivered([...props.runs]))
const notes = computed(() => explanations(rows.value, props.approvedBy))
</script>

<template>
  <section class="dp-card" aria-labelledby="rp-fail-h" data-rp="reasons">
    <div class="dp-card__head">
      <h2 id="rp-fail-h" class="dp-card__title">{{ m().reasonsTitle }}</h2>
      <span class="dp-card__aside" data-rp="reasons-count">{{ m().ofTotal(format(total.count), format(total.of)) }}</span>
    </div>
    <p v-if="rows.length === 0" class="rp-none" data-rp="reasons-none">{{ m().allDelivered }}</p>
    <div v-else class="rp-bars">
      <button
        v-for="r in rows"
        :key="r.key"
        type="button"
        class="rp-bar"
        :class="`rp-bar--${r.state}`"
        :data-key="r.key"
        :aria-label="m().showReason(r.count, m().ch[r.channel], stateLabel('message', r.state), r.label)"
        data-rp="reason-row"
        @click="emit('open', r)"
      >
        <span class="rp-bar__l"><span class="rp-bar__ch">{{ m().ch[r.channel] }}</span> {{ r.label }}</span>
        <span class="rp-bar__t" aria-hidden="true"><i :style="{ width: `${+r.width.toFixed(2)}%` }"></i></span>
        <span class="rp-bar__v">{{ format(r.count) }}</span>
      </button>
    </div>
    <div v-if="notes.length > 0" data-rp="reasons-note">
      <p v-for="n in notes" :key="n" class="rp-card-note">{{ n }}</p>
    </div>
  </section>
</template>
