<script setup lang="ts">
// The gallery's table: the wrap scrolls sideways when the table is wider than the page, so the
// page itself never does. The caption names it; cells are the screen's (masked PII, numbers).
defineProps<{ caption?: string; compact?: boolean }>()
</script>

<template>
  <div class="dp-table-wrap">
    <table class="dp-table" :class="{ 'dp-table--compact': compact }">
      <caption v-if="caption">{{ caption }}</caption>
      <thead v-if="$slots.head"><slot name="head" /></thead>
      <tbody><slot /></tbody>
    </table>
  </div>
</template>
