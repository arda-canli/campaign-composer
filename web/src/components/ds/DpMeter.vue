<script setup lang="ts">
import { computed } from 'vue'
import { format } from '@/motion'

// A labelled bar for one channel's reach: SMS orange, email cobalt, like everywhere else.
const props = defineProps<{
  label: string
  value: number
  /** What the bar is full at. */
  total: number
  channel?: 'sms' | 'email'
  /** Shown instead of the formatted value ("50%"). */
  valueText?: string
}>()

const fraction = computed(() => (props.total > 0 ? Math.round(Math.min(1, Math.max(0, props.value / props.total)) * 1000) / 1000 : 0))
</script>

<template>
  <div class="dp-meter" :class="channel && `dp-meter--${channel}`">
    <span>{{ label }}</span>
    <span class="dp-meter__bar"><i :style="{ '--p': fraction }"></i></span>
    <span class="dp-meter__val">{{ valueText ?? format(value) }}</span>
  </div>
</template>
