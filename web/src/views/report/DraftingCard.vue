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
import { m } from './messages'

const props = defineProps<{ runs: readonly ComposeRun[] | null; failed: boolean }>()
const emit = defineEmits<{ retry: [] }>()

const drafting = computed(() => (props.runs === null ? null : draftingOf(props.runs)))
</script>

<template>
  <section class="dp-card" aria-labelledby="rp-draft-h" data-rp="drafting">
    <div class="dp-card__head">
      <h2 id="rp-draft-h" class="dp-card__title">{{ m().draftTitle }}</h2>
      <span class="rp-ids"><span class="dp-tag">AI1</span></span>
      <span class="dp-card__aside">{{ m().draftAside }}</span>
    </div>

    <p v-if="runs === null && failed" class="rp-none" role="alert" data-rp="draft-error">
      {{ m().draftError }}
      <DpButton size="sm" data-rp="draft-retry" @click="emit('retry')">{{ m().tryAgain }}</DpButton>
    </p>
    <p v-else-if="runs === null" class="rp-none" role="status">{{ m().draftReading }}</p>
    <p v-else-if="drafting === null" class="rp-none" data-rp="draft-empty">{{ m().draftEmpty }}</p>
    <div v-else class="rp-draft">
      <p class="rp-draft__sentence" data-rp="draft-sentence">{{ drafting.sentence }}</p>
      <DpTable compact :caption="m().draftCaption">
        <template #head>
          <tr><th scope="col">{{ m().draftHead.run }}</th><th scope="col">{{ m().draftHead.ended }}</th><th scope="col" class="is-num">{{ m().draftHead.turns }}</th><th scope="col" class="is-num">{{ m().draftHead.repairs }}</th><th scope="col">{{ m().draftHead.tokens }}</th><th scope="col" class="is-num">{{ m().draftHead.cache }}</th><th scope="col" class="is-num">{{ m().draftHead.time }}</th></tr>
        </template>
        <tr v-for="r in drafting.rows" :key="r.key" data-rp="draft-row">
          <td>{{ r.kind }} · {{ r.by }} · {{ clockTime(r.startedAt) }}</td>
          <td>{{ r.end }}</td>
          <td class="is-num">{{ r.turns }}</td>
          <td class="is-num">{{ r.repairs }}</td>
          <td>{{ m().tokens(format(r.input), format(r.output)) }}</td>
          <td class="is-num">{{ format(r.cacheRead) }}<small v-if="r.cacheWrite > 0">{{ m().written(format(r.cacheWrite)) }}</small></td>
          <td class="is-num">{{ r.duration }}</td>
        </tr>
      </DpTable>
      <p class="rp-draft__totals" data-rp="draft-totals">{{ drafting.totals }}</p>
    </div>
  </section>
</template>
