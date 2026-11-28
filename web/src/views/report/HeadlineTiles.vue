<script setup lang="ts">
// The run in five numbers (the approved mock's hero): delivered of sent, time to drain, rate, retries and the
// circled zero of duplicates. A number the server has not given is a dash, never a zero; the ring is drawn only
// round a zero, and only once the run is over.
import { computed } from 'vue'
import DpCircledZero from '@/components/ds/DpCircledZero.vue'
import DpFlap from '@/components/ds/DpFlap.vue'
import type { Tile } from './headline'
import { m } from './messages'

const props = defineProps<{ tiles: readonly Tile[]; finished: boolean }>()

const plain = computed(() => props.tiles.filter((t) => t.key !== 'duplicates'))
const dup = computed(() => props.tiles.find((t) => t.key === 'duplicates'))
// The duplicates are a count or unknown; the tile's value is wider because the other tiles carry written figures.
const dupCount = computed(() => (typeof dup.value?.value === 'number' ? dup.value.value : null))
</script>

<template>
  <dl class="rp-hero" :aria-label="m().tilesLabel" data-rp="tiles">
    <div v-for="t in plain" :key="t.key" class="rp-n" :data-rp="`tile-${t.key}`">
      <dt>{{ t.label }}<span v-if="t.tag" class="rp-ids"> <span class="dp-tag">{{ t.tag }}</span></span></dt>
      <dd>
        <span v-if="t.value === null" class="rp-unknown" data-rp="unknown">—</span>
        <DpFlap v-else :value="t.value" size="md" :tone="t.key === 'delivered' ? 'leaf' : undefined" />
        <span v-if="t.unit" class="rp-unit" data-rp="tile-unit">{{ t.unit }}</span>
      </dd>
      <small data-rp="tile-sub">{{ t.sub }}</small>
    </div>

    <div v-if="dup" class="rp-n rp-dup" :class="{ 'is-bad': dupCount !== null && dupCount > 0, 'is-unknown': dupCount === null }" data-rp="tile-duplicates">
      <dt class="dp-sr">{{ dup.label }}</dt>
      <dd>
        <span v-if="dupCount === null" class="rp-unknown" data-rp="unknown">—</span>
        <DpCircledZero v-else :value="dupCount" :play="finished" size="lg" />
      </dd>
      <p><b>{{ dup.label }}</b><span data-rp="tile-note">{{ dup.note }}</span> <span class="rp-ids"><span class="dp-tag" :class="{ 'dp-tag--leaf': dupCount === 0 }">S2</span></span></p>
      <small data-rp="tile-sub">{{ dup.sub }}</small>
    </div>
  </dl>
</template>
