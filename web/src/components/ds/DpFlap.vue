<script setup lang="ts">
// The split-flap number of the design system, on motion.flap: every number that changes
// (audience, counts, clocks). The tiles and the screen-reader copy are built inside the span by
// the motion module, so Vue renders the span empty and never touches what is in it.
import { computed, onBeforeUnmount, onMounted, useTemplateRef, watch } from 'vue'
import { flap } from '@/motion'
import { cancelMotion } from './motion'

const props = withDefaults(
  defineProps<{
    value: number | string
    /** Minimum digits, zero-padded: pad 4 shows 968 as 0,968. */
    pad?: number
    /** Group thousands with commas. */
    group?: boolean
    size?: 'xl' | 'lg' | 'md' | 'sm' | 'xs'
    /** Dark tiles. */
    ink?: boolean
    /** No tiles: the number alone, in the flap's type. */
    plain?: boolean
    tone?: 'alarm' | 'leaf' | 'signal'
    /** Seconds a number takes to count to a new value; 0 cuts at once (for counters fed every frame). Strings always cut. */
    duration?: number
  }>(),
  { group: true, duration: 0.6 },
)

const el = useTemplateRef<HTMLElement>('el')
const classes = computed(() => [
  'dp-flap',
  props.size && `dp-flap--${props.size}`,
  props.ink && 'dp-flap--ink',
  props.plain && 'dp-flap--plain',
  props.tone && `dp-flap--${props.tone}`,
])

const base = () => ({ pad: props.pad ?? 0, comma: props.group })

onMounted(() => void flap(el.value, props.value, { ...base(), cut: false }))

watch(
  () => props.value,
  (value) => void flap(el.value, value, { ...base(), duration: props.duration }),
)
// Another pad or grouping is the same number written differently: repaint it, no counting.
watch([() => props.pad, () => props.group], () => void flap(el.value, props.value, { ...base(), cut: false }))

onBeforeUnmount(() => cancelMotion(el.value, 'flap'))

defineExpose({
  /** Cuts to `from` (default 0), then counts up to the current value: "play it again". */
  replay(from = 0) {
    if (typeof props.value !== 'number') return
    void flap(el.value, from, { ...base(), cut: false })
    void flap(el.value, props.value, { ...base(), duration: props.duration, from })
  },
})
</script>

<template>
  <span ref="el" :class="classes" :data-pad="pad"></span>
</template>
