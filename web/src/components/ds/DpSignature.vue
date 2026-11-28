<script setup lang="ts">
// The signature of the approval, on motion.signature: the person's side of the sign-off, so it
// draws smoothly like a pen while the system's motion is mechanical. It is fully drawn at rest;
// play() hides it and draws it again, and `played` says it finished (which is when the stamp lands).
import { onBeforeUnmount, onMounted, useTemplateRef } from 'vue'
import { signature, type SignatureOptions } from '@/motion'
import { m } from './messages'
import { cancelMotion, useAlive } from './motion'

const props = defineProps<{
  /** Who signed. Without it the drawing is decorative (the name is printed next to it, as in the gallery). */
  name?: string
  /** Draw it as soon as it is on screen. */
  autoplay?: boolean
  /** Seconds the whole signature takes (default 1.2). */
  duration?: number
}>()
const emit = defineEmits<{ played: [] }>()

const svg = useTemplateRef<SVGSVGElement>('svg')
const alive = useAlive()

async function play(options: SignatureOptions = {}): Promise<boolean> {
  const ok = await signature(svg.value, { duration: props.duration, ...options })
  // A cancelled drawing resolves false; one that finished a moment before the unmount must not speak after it.
  if (ok && alive()) emit('played')
  return ok
}

onMounted(() => {
  if (props.autoplay) void play()
})
onBeforeUnmount(() => cancelMotion(svg.value, 'sig'))

defineExpose({ play })
</script>

<template>
  <svg
    ref="svg"
    class="dp-sig"
    viewBox="0 0 240 92"
    :role="name ? 'img' : undefined"
    :aria-label="name ? m().signature(name) : undefined"
    :aria-hidden="name ? undefined : 'true'"
  >
    <path
      d="M30 34 C16 24 4 40 18 46 C4 50 4 68 22 66 C34 65 40 58 46 52 C54 42 62 18 55 15 C47 13 46 42 50 60 C52 68 58 66 63 58 C65 54 67 50 69 47 C69 56 68 63 73 63 C78 63 80 57 82 52 C86 40 94 12 87 11 C78 10 80 52 82 79 C83 87 77 85 80 76 C84 62 92 58 100 56 C110 54 118 50 124 44 C122 54 120 64 117 73 C120 62 130 52 143 41 C134 53 132 61 147 70 C162 78 192 66 228 58"
    />
  </svg>
</template>
