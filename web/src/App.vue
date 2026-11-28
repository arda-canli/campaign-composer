<script setup lang="ts">
import { watch } from 'vue'
import { RouterView, useRoute } from 'vue-router'
import { locale } from '@/i18n'
import { documentTitle } from '@/router'

// The router titles the page on navigation; a language switch changes the title without one.
const route = useRoute()
watch(locale, () => {
  document.title = documentTitle(route.meta.title)
})
</script>

<template>
  <RouterView />
</template>
