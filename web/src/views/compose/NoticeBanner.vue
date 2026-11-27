<script setup lang="ts">
// What happened, what was kept and what to do next (the frames 01 to 05 of app-states.html). A
// refusal is cobalt and calm, a limit is Signal, a failure is alarm red: the tone is the notice's.
// For a draft that stayed over the limit, the three drafts are drawn against it.
import { computed } from 'vue'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import type { Action, Notice } from './failures'
import { MAX_REPAIRS, type Rung } from './issues'

const props = defineProps<{
  notice: Notice
  /** Frame 04: the drafts that went over, with the limit they went over. */
  ladder?: { field: string; rungs: Rung[] } | null
}>()
const emit = defineEmits<{ action: [action: Action] }>()

// The bars share one scale: the longest draft, with a little room past it for the limit's tick.
const scale = computed(() => Math.max(...(props.ladder?.rungs ?? []).flatMap((r) => [r.chars, r.limit]), 1) * 1.12)
const pct = (n: number) => `${((n / scale.value) * 100).toFixed(1)}%`
</script>

<template>
  <DpBanner class="cp-notice" data-cp="notice" :tone="notice.tone" :title="notice.title" :role="notice.tone === 'error' ? 'alert' : 'status'">
    {{ notice.text }}
    <span v-if="notice.kept" class="cp-notice__kept">{{ notice.kept }}</span>
    <span v-if="notice.status" class="cp-notice__status" role="status">{{ notice.status }}</span>
    <span v-if="ladder && ladder.rungs.length > 0" class="cp-ladder" data-cp="ladder">
      <span v-for="r in ladder.rungs" :key="r.label" class="cp-rung">
        <span>{{ r.label }}</span>
        <span class="cp-rung__bar" :style="{ '--lim': pct(r.limit) }">
          <i :style="{ width: pct(Math.min(r.chars, r.limit)) }"></i>
          <s v-if="r.chars > r.limit" :style="{ left: pct(r.limit), width: pct(r.chars - r.limit) }"></s>
        </span>
        <span>{{ r.chars }} / {{ r.limit }}</span>
      </span>
      <span class="cp-ladder__lim">limit {{ ladder.rungs[0]?.limit }} · worst case, the longest first name · repairs stop at {{ MAX_REPAIRS }}</span>
    </span>
    <template v-if="notice.actions.length > 0" #actions>
      <DpButton v-for="a in notice.actions" :key="a.id" size="sm" :variant="a.primary ? 'primary' : 'secondary'" @click="emit('action', a)">{{ a.label }}</DpButton>
    </template>
  </DpBanner>
</template>
