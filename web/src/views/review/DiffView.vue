<script setup lang="ts">
// What changed since the model's draft, for one field (D-018): a word-level diff. Words are marked by
// their shape (underline for added, strike for removed) as well as their colour, and each run carries
// a hidden "added" or "removed" so a screen reader hears what a sighted reader sees.
import { computed } from 'vue'
import { changedWords, type DiffPart } from '@/utils/diff'
import { parts as t } from './messages'

const props = defineProps<{ field: string; parts: readonly DiffPart[]; who: string; lang?: string }>()
const words = computed(() => changedWords(props.parts))
</script>

<template>
  <details v-if="words > 0" class="dp-details rv-diff" :data-rv="`diff-${field}`">
    <summary>{{ t().diff.summary(who, words) }}</summary>
    <p class="rv-diff__text" :lang="lang">
      <template v-for="(p, i) in parts" :key="i">
        <ins v-if="p.kind === 'ins'"><span class="dp-sr">{{ t().diff.added }}</span>{{ p.text }}</ins>
        <del v-else-if="p.kind === 'del'"><span class="dp-sr">{{ t().diff.removed }}</span>{{ p.text }}</del>
        <template v-else>{{ p.text }}</template>
      </template>
    </p>
  </details>
  <p v-else class="rv-diff" :data-rv="`diff-${field}`">{{ t().diff.same(who) }}</p>
</template>
