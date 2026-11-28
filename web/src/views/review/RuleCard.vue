<script setup lang="ts">
// The audience of the draft and the rule behind it (F1, A1). Each condition is a chip; taking one off is
// not a save: the server counts the rule without it, the page shows the audience it would make, and
// Save commits it (Undo, or the chip's own x, puts it back). The consent chip is the system's (A2).
import { computed } from 'vue'
import type { Audience } from '@/api'
import DpButton from '@/components/ds/DpButton.vue'
import DpDieSet from '@/components/ds/DpDieSet.vue'
import DpFlap from '@/components/ds/DpFlap.vue'
import DpMeter from '@/components/ds/DpMeter.vue'
import { format } from '@/motion'
import { common } from '@/i18n'
import type { ConditionView } from '@/stores/draft'
import { describeCondition } from '@/utils/rule'
import { langOf } from './highlight'
import { parts as t } from './messages'

const props = defineProps<{
  conditions: ConditionView[]
  /** The audience of the rule on screen, as the server counted it. */
  audience: Audience | null
  /** The audience of the saved rule: what a removal is measured against. */
  savedTotal: number | null
  /** The rule in words, from the server. */
  words: string
  /** The server has counted the rule on screen. */
  counted: boolean
  /** The server's problems with the rule. */
  errors: string[]
  removable: boolean
}>()
const emit = defineEmits<{ remove: [index: number]; restore: [index: number]; undo: [] }>()

const chips = computed(() => [
  ...props.conditions.map((c, i) => {
    const label = describeCondition(c.condition)
    return { key: `${i}:${label}`, label, removed: c.removed, lang: langOf(label) }
  }),
  { key: 'consent', label: t().rule.consent, system: true },
])
const removedCount = computed(() => props.conditions.filter((c) => c.removed).length)
const pending = computed(() => {
  const n = removedCount.value
  const head = t().rule.head(n)
  if (!props.counted || !props.audience || props.savedTotal === null) return t().rule.counting(head)
  return t().rule.without(head, n, props.audience.total, props.savedTotal)
})
</script>

<template>
  <section class="dp-card rv-rule dp-cq" aria-labelledby="rule-h" data-rv="rule">
    <div class="rv-card-h">
      <h2 id="rule-h" class="dp-card__title">{{ t().rule.title }}</h2>
      <span class="dp-card__aside">{{ t().rule.aside }}</span>
    </div>

    <div v-if="audience" class="rv-aud">
      <p class="rv-aud__total" data-rv="audience-total">
        <DpFlap aria-hidden="true" :value="audience.total" size="lg" /><span class="dp-sr">{{ format(audience.total) }}</span>
        <span>{{ t().rule.people }}</span>
      </p>
      <div class="rv-aud__meters">
        <DpMeter :label="common().channel.sms" :value="audience.sms" :total="audience.total" channel="sms" />
        <DpMeter :label="common().channel.email" :value="audience.email" :total="audience.total" channel="email" />
      </div>
    </div>
    <p v-else class="rv-card-note" data-rv="audience-none">{{ t().rule.none }}</p>

    <p v-if="words" class="rv-words" data-rv="rule-words">{{ t().rule.inWords }}<span>{{ words }}</span></p>

    <DpDieSet :chips="chips" :label="t().rule.label" :removable="removable" enter="none" @remove="emit('remove', $event)" @restore="emit('restore', $event)" />

    <p v-if="removedCount > 0" class="rv-pending" data-rv="rule-pending" role="status">
      <span>{{ pending }}</span>
      <DpButton size="sm" data-rv="rule-undo" @click="emit('undo')">{{ t().rule.undo }}</DpButton>
    </p>
    <ul v-if="errors.length > 0" class="rv-errs" data-rv="rule-errors">
      <li v-for="(e, i) in errors" :key="i" class="dp-error"><span>{{ e }}</span></li>
    </ul>
  </section>
</template>
