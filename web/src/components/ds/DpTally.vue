<script setup lang="ts">
// The outcome numbers of a send: each a labelled split-flap under a toned edge. A screen can draw
// a value its own way through the `value` slot (the circled zero for duplicates).
import DpFlap from './DpFlap.vue'

export interface TallyItem {
  key: string
  label: string
  value: number
  tone?: 'leaf' | 'alarm' | 'sms' | 'email'
  /** A small line under the number: "invalid number", "429 / 5xx". */
  sub?: string
}

withDefaults(defineProps<{ items: readonly TallyItem[]; label?: string; duration?: number }>(), { duration: 0.5 })
</script>

<template>
  <dl class="dp-tally" :aria-label="label">
    <div v-for="item in items" :key="item.key" class="dp-tally__item" :class="item.tone && `dp-tally__item--${item.tone}`">
      <dt class="dp-tally__label">{{ item.label }}</dt>
      <dd class="dp-tally__value">
        <slot name="value" :item="item"><DpFlap :value="item.value" plain :duration="duration" /></slot>
        <span v-if="item.sub" class="dp-tally__sub">{{ item.sub }}</span>
      </dd>
    </div>
  </dl>
</template>
