<script setup lang="ts">
// Not a placeholder: a 404 needs nothing a later task adds.
</script>

<template>
  <main class="app-center">
    <div class="app-placeholder">
      <p class="dp-eyebrow">404</p>
      <h1 class="dp-pagehead__title" style="margin-top: 6px">Nothing at this address</h1>
      <p class="dp-pagehead__sub">The page you asked for does not exist. Your campaigns are one click away.</p>
      <p style="margin-top: 18px">
        <RouterLink class="dp-btn dp-btn--primary" :to="{ name: 'campaigns' }">Go to campaigns</RouterLink>
      </p>
    </div>
  </main>
</template>
