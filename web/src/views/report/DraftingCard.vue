<script setup lang="ts">
// How this campaign was drafted (D-018, AI1): the record of each compose run, which holds numbers and codes and
// nothing that was said. Every proposal was validated by the backend before it was saved, so the repairs are how
// often Claude's output was sent back. The cache reads are their own column: what the cache served was not billed
// as input. A campaign nobody asked Claude about says it was written by hand.
import { computed } from 'vue'
import type { ComposeRun } from '@/api'
import DpButton from '@/components/ds/DpButton.vue'
import DpTable from '@/components/ds/DpTable.vue'
import { format } from '@/motion'
import { clockTime } from '@/utils/time'
import { draftingOf } from './drafting'

const props = defineProps<{ runs: readonly ComposeRun[] | null; failed: boolean }>()
const emit = defineEmits<{ retry: [] }>()

const drafting = computed(() => (props.runs === null ? null : draftingOf(props.runs)))
</script>

<template>
  <section class="dp-card" aria-labelledby="rp-draft-h" data-rp="drafting">
    <div class="dp-card__head">
      <h2 id="rp-draft-h" class="dp-card__title">How this campaign was drafted</h2>
      <span class="rp-ids"><span class="dp-tag">AI1</span></span>
      <span class="dp-card__aside">the record of each compose run</span>
    </div>

    <p v-if="runs === null && failed" class="rp-none" role="alert" data-rp="draft-error">
      The record of the compose runs could not be read.
      <DpButton size="sm" data-rp="draft-retry" @click="emit('retry')">Try again</DpButton>
    </p>
    <p v-else-if="runs === null" class="rp-none" role="status">Reading the compose runs…</p>
    <p v-else-if="drafting === null" class="rp-none" data-rp="draft-empty">Drafted by hand: no compose run is on record for this campaign.</p>
    <div v-else class="rp-draft">
      <p class="rp-draft__sentence" data-rp="draft-sentence">{{ drafting.sentence }}</p>
      <DpTable compact caption="Compose runs, oldest first">
        <template #head>
          <tr><th scope="col">Run</th><th scope="col">Ended</th><th scope="col" class="is-num">Turns</th><th scope="col" class="is-num">Repairs</th><th scope="col">Tokens</th><th scope="col" class="is-num">Cache reads</th><th scope="col" class="is-num">Time</th></tr>
        </template>
        <tr v-for="r in drafting.rows" :key="r.key" data-rp="draft-row">
          <td>{{ r.kind }} · {{ r.by }} · {{ clockTime(r.startedAt) }}</td>
          <td>{{ r.end }}</td>
          <td class="is-num">{{ r.turns }}</td>
          <td class="is-num">{{ r.repairs }}</td>
          <td>{{ format(r.input) }} in · {{ format(r.output) }} out</td>
          <td class="is-num">{{ format(r.cacheRead) }}<small v-if="r.cacheWrite > 0">{{ format(r.cacheWrite) }} written</small></td>
          <td class="is-num">{{ r.duration }}</td>
        </tr>
      </DpTable>
      <p class="rp-draft__totals" data-rp="draft-totals">{{ drafting.totals }}</p>
    </div>
  </section>
</template>
