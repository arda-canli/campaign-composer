<script setup lang="ts">
// Stands in for a screen a later task builds. It names that task so nobody
// mistakes the scaffold for the product.
defineProps<{
  title: string
  /** The task that builds the real screen, e.g. "FE4". */
  task: string
  /** What the screen will do, in a sentence. */
  blurb: string
}>()
</script>

<template>
  <div class="dp-pagehead">
    <div class="app-placeholder">
      <p class="dp-eyebrow">Scaffold</p>
      <h1 class="dp-pagehead__title" style="margin-top: 6px">{{ title }}</h1>
      <p class="dp-pagehead__sub">{{ blurb }}</p>
      <p class="app-placeholder__task" data-testid="placeholder-task">Built in {{ task }}</p>
    </div>
  </div>
</template>
