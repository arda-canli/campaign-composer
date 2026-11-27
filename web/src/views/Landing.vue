<script setup lang="ts">
// The scroll-story landing page is FE8's (three.js, lazy, with a no-WebGL fallback).
</script>

<template>
  <main class="app-center">
    <div class="app-placeholder">
      <p class="dp-eyebrow">Scaffold</p>
      <h1 class="dp-pagehead__title" style="margin-top: 6px">Composer</h1>
      <p class="dp-pagehead__sub">Write what you want. Claude proposes the audience and the copy. A person decides.</p>
      <p class="app-placeholder__task" data-testid="placeholder-task">Built in FE8</p>
      <p style="margin-top: 18px">
        <RouterLink class="dp-btn dp-btn--primary" :to="{ name: 'campaigns' }">Open the app</RouterLink>
      </p>
    </div>
  </main>
</template>
