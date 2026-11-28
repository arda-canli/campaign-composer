<script setup lang="ts">
// One station of the stack (the approved mock's .sy-st). It draws what the model gives it and
// decides nothing: a fact the API did not carry is simply not in the list.
import { computed } from 'vue'
import DpFlap from '@/components/ds/DpFlap.vue'
import { clockTimeMs } from '@/utils/time'
import { m } from './messages'
import type { Station } from './model'

const props = defineProps<{ station: Station }>()
const hot = computed(() => props.station.pausedUntil !== null)
</script>

<template>
  <article
    class="sy-st dp-panel"
    :class="[`sy-pos-${station.id}`, { 'sy-st--ext sy-st--small': station.external }]"
    :data-node="station.id"
    :data-hot="hot ? 'true' : undefined"
    :data-active="station.active === null ? undefined : String(station.active)"
    :data-llm="station.llm ?? undefined"
    :aria-labelledby="`sy-h-${station.id}`"
  >
    <header class="sy-st__head">
      <h3 :id="`sy-h-${station.id}`">{{ station.title }}</h3>
      <span v-for="pill in station.pills" :key="pill.prefix + pill.value" class="dp-health" :class="pill.cls">{{ pill.prefix }} <b>{{ pill.value }}</b></span>
    </header>
    <p class="sy-st__role">{{ station.role }}</p>
    <dl v-if="station.facts.length" class="sy-kv">
      <div v-for="fact in station.facts" :key="fact.label">
        <dt>{{ fact.label }}</dt>
        <dd><DpFlap v-if="fact.flap !== undefined" :value="fact.flap" plain :duration="0.4" />{{ fact.suffix }}{{ fact.text }}</dd>
      </div>
    </dl>
    <p v-if="station.pausedUntil" class="sy-jam">{{ m().map.pausedUntil(clockTimeMs(station.pausedUntil)) }}</p>
    <p v-if="station.links" class="sy-links">{{ station.links }}</p>
  </article>
</template>
