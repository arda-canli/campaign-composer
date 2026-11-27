<script setup lang="ts">
// "Duplicates 0": the one number reviewers look for, with a hand-drawn ring drawn around it in
// one stroke (motion.circle). The ring is only ever drawn around a zero, and only once the run
// is over (`play`): a duplicate count that is not zero must never look circled and fine, and is
// shown in the alarm colour instead.
import { onBeforeUnmount, onMounted, useTemplateRef, watch } from 'vue'
import { circle } from '@/motion'
import DpFlap from './DpFlap.vue'
import { cancelMotion } from './motion'

const props = defineProps<{
  value: number
  /** Draw the ring now (the run is complete). */
  play?: boolean
  size?: 'xl' | 'lg' | 'md' | 'sm' | 'xs'
}>()

// The wrapper always has dp-circle: it is the ring's padding, so the number does not shift when the ring appears.
// (Not a comment in the template: a comment before the root would make it a fragment.)
const wrap = useTemplateRef<HTMLElement>('wrap')

function sync() {
  const el = wrap.value
  if (!el) return
  if (props.value === 0 && props.play) {
    void circle(el)
    return
  }
  cancelMotion(el, 'circle')
  el.querySelector(':scope > .dp-circle__ring')?.remove()
}

onMounted(sync)
watch([() => props.value, () => props.play], sync)
onBeforeUnmount(() => cancelMotion(wrap.value, 'circle'))
</script>

<template>
  <span ref="wrap" class="dp-circle"><DpFlap :value="value" :size="size" plain :tone="value === 0 ? 'leaf' : 'alarm'" /></span>
</template>
