<script setup lang="ts">
// One rule chip in its die, on motion.punch / motion.unpunch. The machine's chips move
// mechanically: a new rule is punched out of its die, a removed one drops back flat (dashed and
// struck through) and can be punched back in. The consent chip is the system's and refuses.
//
// Removal is reported after the motion has finished (remove, restore), so the screen re-counts
// on the beat the chip lands. The chip's own state (is-out) is kept by the motion module, not by a
// Vue class, so a re-render can never wipe a frame of the animation.
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { punch, unpunch } from '@/motion'
import { m } from './messages'
import { cancelMotion, useAlive } from './motion'

const props = withDefaults(
  defineProps<{
    /** Position in the set, from 0: what the events report. */
    index: number
    /** The rule in plain language ("city = İstanbul"); also the remove button's accessible name. */
    label: string
    /** What the chip shows as its number; default index + 1 (SYS for a system chip). */
    no?: string | number
    /** Added by the system (consent): locked, cobalt, and it shakes instead of leaving. */
    system?: boolean
    removable?: boolean
    /** Shows the chip as a flat cut-out that can be added back. */
    removed?: boolean
    lang?: string
    /** Seconds before the entry punch, so a row of chips can punch one by one. */
    delay?: number
    enter?: 'punch' | 'none'
  }>(),
  { removable: true, enter: 'punch', delay: 0 },
)
const emit = defineEmits<{ remove: [index: number]; restore: [index: number]; locked: [index: number] }>()

const chip = useTemplateRef<HTMLElement>('chip')
const alive = useAlive()
const out = ref(!!props.removed)

// Each chip sits in its die a little crooked, as in the gallery; fixed per position so it does not jitter.
const TILTS = [-1.5, 1.2, -0.8, 1.6]
const tilt = computed(() => `${TILTS[props.index % TILTS.length]}deg`)
const number = computed(() => props.no ?? (props.system ? 'SYS' : props.index + 1))
const removeLabel = computed(() => (out.value ? m().die.restore(props.label) : m().die.remove(props.label)))
const chipLabels = () => ({ remove: m().die.remove, restore: m().die.restore })
const lockedLabel = computed(() => m().die.locked(props.label))

onMounted(() => {
  if (!chip.value) return
  if (props.removed) void unpunch(chip.value, { instant: true, labels: chipLabels() })
  else if (props.enter === 'punch') void punch(chip.value, { delay: props.delay, labels: chipLabels() })
})

watch(
  () => props.removed,
  (removed) => {
    const el = chip.value
    if (!el || !!removed === el.classList.contains('is-out')) return
    out.value = !!removed
    void (removed ? unpunch(el, { labels: chipLabels() }) : punch(el, { labels: chipLabels() }))
  },
)

// Click on the x: take the rule out; on a removed chip the x puts it back.
async function toggle() {
  const el = chip.value
  if (!el) return
  if (props.system) {
    emit('locked', props.index)
    await unpunch(el) // the shake
    return
  }
  if (el.classList.contains('is-out')) {
    if ((await punch(el, { labels: chipLabels() })) && alive()) {
      out.value = false
      emit('restore', props.index)
    }
  } else if ((await unpunch(el, { labels: chipLabels() })) && alive()) {
    out.value = true
    emit('remove', props.index)
  }
}

// Take the rule out. A removed chip has nothing left to remove (its x puts it back instead), and a
// system chip answers with a shake. Also what a screen calls from its own "remove" control.
function remove() {
  if (!props.system && (!props.removable || chip.value?.classList.contains('is-out'))) return
  void toggle()
}

function onKeydown(event: KeyboardEvent) {
  if (event.key !== 'Delete' && event.key !== 'Backspace') return
  if (!props.system && !props.removable) return
  event.preventDefault()
  // A held key is one removal, not a queue of them.
  if (!event.repeat) remove()
}

onBeforeUnmount(() => cancelMotion(chip.value, 'chip'))

defineExpose({ remove })
</script>

<template>
  <li class="dp-die">
    <span
      ref="chip"
      class="dp-chip"
      :class="{ 'dp-chip--sys': system }"
      :style="{ '--dp-chip-r': tilt }"
      :tabindex="system ? 0 : undefined"
      :role="system ? 'group' : undefined"
      :aria-label="system ? lockedLabel : undefined"
      @keydown="onKeydown"
    >
      <span class="dp-chip__no" aria-hidden="true">{{ number }}</span>
      <span class="dp-chip__text" :lang="lang">{{ label }}</span>
      <button v-if="removable && !system" class="dp-chip__x" type="button" :aria-label="removeLabel" @click="toggle"></button>
      <span v-if="system" class="dp-chip__lock" aria-hidden="true"></span>
    </span>
  </li>
</template>
