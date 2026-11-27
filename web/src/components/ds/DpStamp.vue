<script setup lang="ts">
// The rubber stamp of the approval, on motion.stamp: it lands big and tilted, settles, and the
// sheet under it (the closest .dp-signoff) takes the hit. It stays hidden (is-pending) until it
// is played. A campaign that is already approved mounts it as `stamped`, at rest, with no motion.
import { computed, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { stamp, type StampOptions } from '@/motion'
import { cancelMotion, useAlive } from './motion'

const props = defineProps<{
  /** The big word: "Approved". */
  text: string
  /** The small line: who and when. */
  detail?: string
  /** The accessible name; default the word and the small line. */
  label?: string
  /** Already stamped: shown at rest. Turning true plays it. */
  stamped?: boolean
}>()
const emit = defineEmits<{ played: [] }>()

const el = useTemplateRef<HTMLElement>('el')
const alive = useAlive()
const pending = ref(!props.stamped)
const name = computed(() => props.label ?? [props.text, props.detail].filter(Boolean).join(' '))

async function play(options: StampOptions = {}): Promise<boolean> {
  pending.value = false
  const ok = await stamp(el.value, options)
  if (ok && alive()) emit('played')
  return ok
}

watch(
  () => props.stamped,
  (stamped) => {
    if (stamped && pending.value) void play()
  },
)
onBeforeUnmount(() => cancelMotion(el.value, 'stamp'))

defineExpose({ play })
</script>

<template>
  <div ref="el" class="dp-stamp" :class="{ 'is-pending': pending }" role="img" :aria-label="name">
    <span class="dp-stamp__big">{{ text }}</span>
    <span v-if="detail" class="dp-stamp__small">{{ detail }}</span>
  </div>
</template>
