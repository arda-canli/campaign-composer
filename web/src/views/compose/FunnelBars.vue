<script setup lang="ts">
// Where the audience narrows (D-018): every customer, then the audience after each condition in the
// rule's own order, with the step that removes the largest share marked. Every number is the crm's,
// counted for the saved rule; the screen draws bars from them and measures nothing itself.
import { computed } from 'vue'
import type { Funnel, Rule } from '@/api'
import { locale } from '@/i18n'
import { format } from '@/motion'
import { describeCondition } from '@/utils/rule'
import { m } from './messages'

const props = defineProps<{
  funnel: Funnel
  /** The rule the funnel was counted for: in Turkish each step is worded from its condition, the server's labels being English. */
  rule?: Rule
}>()

const customers = computed(() => Math.max(props.funnel.customers, 1))
const pct = (n: number) => Math.min(1, Math.max(0, n / customers.value))
// steps[0] is everyone, steps[i] the audience after the first i conditions: `narrowest` indexes the conditions.
const narrowestStep = computed(() => (props.funnel.narrowest === null ? null : props.funnel.narrowest + 1))
const note = computed(() => {
  const at = narrowestStep.value
  const step = at === null ? undefined : props.funnel.steps[at]
  const before = at === null ? undefined : props.funnel.steps[at - 1]
  return step && before ? { label: stepLabel(step.label, at!), before: before.total, after: step.total } : null
})
const final = computed(() => props.funnel.steps.at(-1))

/** steps[0] is everyone and steps[i] follows the rule's i-th condition (internal/campaign/api/funnel.go); the server's own label stands wherever this cannot say better. */
function stepLabel(label: string, i: number): string {
  if (locale() !== 'tr') return label
  if (i === 0) return m().funnel.everyone
  const condition = props.rule?.conditions[i - 1]
  if (!condition) return label
  const words = describeCondition(condition)
  return words === '' ? label : words[0]!.toLocaleUpperCase('tr') + words.slice(1)
}
</script>

<template>
  <div class="cp-funnel" data-cp="funnel">
    <p class="dp-eyebrow cp-funnel__h">{{ m().funnel.head }}</p>
    <ol class="cp-funnel__rows">
      <li v-for="(s, i) in funnel.steps" :key="i" class="cp-funnel__row" :class="{ 'is-narrowest': i === narrowestStep }">
        <span>{{ stepLabel(s.label, i) }}</span>
        <span class="cp-funnel__bar" aria-hidden="true"><i :style="{ '--p': pct(s.total) }"></i></span>
        <span class="cp-funnel__n">{{ format(s.total) }}</span>
      </li>
    </ol>
    <p v-if="note" class="cp-funnel__note" data-cp="funnel-note">{{ m().funnel.narrowestPre }}<b>{{ note.label }}</b>{{ m().funnel.narrowestTail(format(note.before), format(note.after)) }}</p>
    <p v-if="final && final.sms !== null && final.email !== null" class="cp-funnel__note" data-cp="funnel-consent">
      {{ m().funnel.consentPre }}<b>{{ m().funnel.sms(format(final.sms)) }}</b> · <b>{{ m().funnel.email(format(final.email)) }}</b>{{ m().funnel.consentTail(format(final.total)) }}
    </p>
  </div>
</template>
