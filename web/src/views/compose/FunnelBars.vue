<script setup lang="ts">
// Where the audience narrows (D-018): every customer, then the audience after each condition in the
// rule's own order, with the step that removes the largest share marked. Every number is the crm's,
// counted for the saved rule; the screen draws bars from them and measures nothing itself.
import { computed } from 'vue'
import type { Funnel } from '@/api'
import { format } from '@/motion'

const props = defineProps<{ funnel: Funnel }>()

const customers = computed(() => Math.max(props.funnel.customers, 1))
const pct = (n: number) => Math.min(1, Math.max(0, n / customers.value))
// steps[0] is everyone, steps[i] the audience after the first i conditions: `narrowest` indexes the conditions.
const narrowestStep = computed(() => (props.funnel.narrowest === null ? null : props.funnel.narrowest + 1))
const note = computed(() => {
  const at = narrowestStep.value
  const step = at === null ? undefined : props.funnel.steps[at]
  const before = at === null ? undefined : props.funnel.steps[at - 1]
  return step && before ? { label: step.label, before: before.total, after: step.total } : null
})
const final = computed(() => props.funnel.steps.at(-1))
</script>

<template>
  <div class="cp-funnel" data-cp="funnel">
    <p class="dp-eyebrow cp-funnel__h">Where the audience narrows</p>
    <ol class="cp-funnel__rows">
      <li v-for="(s, i) in funnel.steps" :key="i" class="cp-funnel__row" :class="{ 'is-narrowest': i === narrowestStep }">
        <span>{{ s.label }}</span>
        <span class="cp-funnel__bar" aria-hidden="true"><i :style="{ '--p': pct(s.total) }"></i></span>
        <span class="cp-funnel__n">{{ format(s.total) }}</span>
      </li>
    </ol>
    <p v-if="note" class="cp-funnel__note" data-cp="funnel-note">Narrowest step: <b>{{ note.label }}</b> ({{ format(note.before) }} → {{ format(note.after) }})</p>
    <p v-if="final && final.sms !== null && final.email !== null" class="cp-funnel__note" data-cp="funnel-consent">
      Reach narrows again by consent: <b>SMS {{ format(final.sms) }}</b> · <b>Email {{ format(final.email) }}</b> of the {{ format(final.total) }} people who match.
    </p>
  </div>
</template>
