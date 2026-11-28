<script setup lang="ts">
// The die sheet of the gallery: the segment rule as a row of chips. Numbers the rules one, two,
// three (the system's chip is SYS), staggers the first punch-in, and passes up which chip was
// removed, put back or refused, by position.
import DpDie from './DpDie.vue'
import { m } from './messages'

interface ChipSpec {
  key: string
  label: string
  system?: boolean
  removed?: boolean
  removable?: boolean
  lang?: string
}

const props = withDefaults(
  defineProps<{
    chips: readonly ChipSpec[]
    label?: string
    removable?: boolean
    enter?: 'punch' | 'none'
    /** Seconds between one chip's punch and the next, on the first showing. */
    stagger?: number
  }>(),
  { removable: true, enter: 'punch', stagger: 0.28 },
)
const emit = defineEmits<{ remove: [index: number]; restore: [index: number]; locked: [index: number] }>()

// Only the chips that were there at the start take turns; one added later punches in at once.
const first = new Set(props.chips.map((c) => c.key))
const delayOf = (c: ChipSpec, i: number) => (first.has(c.key) ? 0.15 + i * props.stagger : 0)
const numberOf = (i: number) => props.chips.slice(0, i).filter((c) => !c.system).length + 1

// Function refs, so each chip is found by its position however the list was reordered. A plain
// map: nothing renders from it.
const dies = new Map<number, InstanceType<typeof DpDie>>()
const setDie = (i: number, die: unknown) => {
  if (die) dies.set(i, die as InstanceType<typeof DpDie>)
  else dies.delete(i)
}

defineExpose({
  /** Remove the chip at this position, as its Delete key would (a system chip shakes and says locked). */
  remove: (index: number) => dies.get(index)?.remove(),
})
</script>

<template>
  <ul class="dp-dies" :aria-label="label ?? m().die.segmentRule">
    <DpDie
      v-for="(c, i) in chips"
      :key="c.key"
      :ref="(die) => setDie(i, die)"
      :index="i"
      :no="c.system ? undefined : numberOf(i)"
      :label="c.label"
      :system="c.system"
      :removed="c.removed"
      :removable="removable && c.removable !== false"
      :lang="c.lang"
      :enter="enter"
      :delay="delayOf(c, i)"
      @remove="emit('remove', $event)"
      @restore="emit('restore', $event)"
      @locked="emit('locked', $event)"
    />
  </ul>
</template>
