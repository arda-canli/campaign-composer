<script setup lang="ts">
// The language switch: two toggle buttons in a group, styled like the top bar's chips. The choice
// is kept by setLocale (storage and <html lang>), so it survives a reload and every screen follows.
import { LOCALES, defineMessages, locale, setLocale, type Locale } from '@/i18n'

const m = defineMessages({ group: 'Language' }, { group: 'Dil' })

// Each language names itself in its own words, so the title is right whichever language is showing.
const OPTIONS: Record<Locale, { label: string; title: string }> = {
  tr: { label: 'TR', title: 'Türkçe' },
  en: { label: 'EN', title: 'English' },
}
</script>

<template>
  <div class="app-locale" role="group" :aria-label="m().group">
    <button
      v-for="code in LOCALES"
      :key="code"
      type="button"
      class="app-locale__btn"
      :aria-pressed="locale() === code ? 'true' : 'false'"
      :title="OPTIONS[code].title"
      @click="setLocale(code)"
    >
      <span :lang="code">{{ OPTIONS[code].label }}</span>
    </button>
  </div>
</template>
