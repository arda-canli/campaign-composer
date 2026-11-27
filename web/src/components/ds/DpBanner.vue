<script setup lang="ts">
// A banner that sits in the page (toasts are the floating ones). The tone picks the classes and
// the icon of the gallery. It has no role of its own, as in the gallery: a screen that wants it
// announced passes role="alert" or role="status".
import { computed } from 'vue'

const props = withDefaults(defineProps<{ tone?: 'info' | 'warning' | 'error' | 'mock' | 'ok'; title?: string }>(), { tone: 'info' })

const ICON = { info: 'info', warning: 'alert', error: 'alert', mock: 'spark', ok: 'check' } as const
const classes = computed(() => ['dp-banner', props.tone !== 'info' && `dp-banner--${props.tone}`])
</script>

<template>
  <div :class="classes">
    <i class="dp-ico" :class="`dp-ico--${ICON[tone]}`" aria-hidden="true"></i>
    <div class="dp-banner__body">
      <span v-if="title" class="dp-banner__title">{{ title }}</span>
      <span v-if="$slots.default" class="dp-banner__text"><slot /></span>
    </div>
    <div v-if="$slots.actions" class="dp-banner__actions"><slot name="actions" /></div>
  </div>
</template>
