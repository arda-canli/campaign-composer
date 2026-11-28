<script setup lang="ts">
// The counter of one field of the alternate copy (C1). The server's check gives a verdict per field (an
// issue on it, or none) and the length of the field for the longest name inside that issue's sentence;
// it gives no worst-case number for the alternate, so none is shown. What the page can say itself, at
// once while typing, is the length for one person who speaks that language, counted as the browser
// counts the main copy.
import { computed } from 'vue'
import type { Issue } from '@/api'
import { renderTemplate } from '@/components/ds/template'
import { counterGSM } from '@/motion'

const props = defineProps<{
  /** `sms` or `subject`: the two fields C1 limits. */
  kind: 'sms' | 'subject'
  text: string
  /** A person of the sample who speaks the alternate's language, or null when the sample has none. */
  person: { first_name: string } | null
  /** The server has answered at all. */
  checked: boolean
  /** The answer is for older text than the one on screen. */
  stale: boolean
  /** What the server said about this field. */
  issues: readonly Issue[]
}>()

const prefix = computed(() => `alt-${props.kind}`)
const empty = computed(() => props.text.trim() === '')
const chars = computed(() => (props.person ? counterGSM(renderTemplate(props.text, { first_name: props.person.first_name })).chars : null))
const over = computed(() => props.issues.some((i) => i.code === 'too_long' || i.code === 'too_long_worst_case'))
const verdict = computed(() => {
  if (empty.value) return null
  if (!props.checked || props.stale) return 'Checking…'
  if (props.issues.length === 0) return 'Within the limit for the longest first name · checked by the server'
  return over.value ? 'Over the limit: see the message above' : 'Has a problem: see the message above'
})
</script>

<template>
  <p class="rv-altcount" :class="{ 'is-over': over }">
    <span v-if="chars !== null && !empty" :data-rv="`${prefix}-chars`">{{ chars }} {{ chars === 1 ? 'character' : 'characters' }} for {{ person?.first_name }}</span>
    <span v-if="verdict" :data-rv="`${prefix}-verdict`">{{ verdict }}</span>
  </p>
</template>
