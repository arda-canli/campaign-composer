<script setup lang="ts">
// An empty state invites the first action (D-018: it says what happens next, never just "no data").
defineProps<{ title: string; body?: string }>()
</script>

<template>
  <div class="dp-empty">
    <div class="dp-empty__art" aria-hidden="true"><i></i><i></i><i></i></div>
    <p class="dp-empty__title">{{ title }}</p>
    <p v-if="body || $slots.default" class="dp-empty__text"><slot>{{ body }}</slot></p>
    <slot name="action" />
  </div>
</template>
