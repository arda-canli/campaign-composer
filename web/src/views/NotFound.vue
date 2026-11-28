<script setup lang="ts">
// Not a placeholder: a 404 needs nothing a later task adds.
import { defineMessages } from '@/i18n'

const m = defineMessages(
  {
    title: 'Nothing at this address',
    text: 'The page you asked for does not exist. Your campaigns are one click away.',
    go: 'Go to campaigns',
  },
  {
    title: 'Bu adreste bir şey yok',
    text: 'Aradığınız sayfa mevcut değil. Kampanyalarınız tek tık uzaklıkta.',
    go: 'Kampanyalara git',
  },
)
</script>

<template>
  <main class="app-center">
    <div class="app-placeholder">
      <p class="dp-eyebrow">404</p>
      <h1 class="dp-pagehead__title" style="margin-top: 6px">{{ m().title }}</h1>
      <p class="dp-pagehead__sub">{{ m().text }}</p>
      <p style="margin-top: 18px">
        <RouterLink class="dp-btn dp-btn--primary" :to="{ name: 'campaigns' }">{{ m().go }}</RouterLink>
      </p>
    </div>
  </main>
</template>
