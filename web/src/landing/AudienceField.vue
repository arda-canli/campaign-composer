<script setup lang="ts">
// The audience's canvas (D-019): a three.js point cloud, fetched when the audience section is
// near and drawn only while it can be seen. Every step that can fail says so (`status`), and the
// page then shows the 2D constellation in its place, with the same numbers:
//   no-webgl  the browser cannot make a context (asked before three is fetched, so it is not downloaded for nothing)
//   import    the three.js chunk did not load
//   context   the probe said yes and the renderer still could not be made
// The canvas is decorative (aria-hidden); the page puts the numbers next to it as text.
import { inject, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import type { AudienceScene, SceneInput } from './scene'
import { defaultSeams, LANDING_SEAMS } from './seams'

export type FieldStatus = 'idle' | 'loading' | 'ready' | 'fallback'
export type FallbackReason = 'no-webgl' | 'import' | 'context'

const props = defineProps<{
  /** The audience section is near: start. Turning it off again does not undo anything. */
  load: boolean
}>()
const emit = defineEmits<{ status: [status: FieldStatus, reason?: FallbackReason] }>()

const seams = inject(LANDING_SEAMS, defaultSeams)
const canvas = useTemplateRef<HTMLCanvasElement>('canvas')
const status = ref<FieldStatus>('idle')
let scene: AudienceScene | null = null
// What the story last said. It changes every frame while the page scrolls, so it is handed over by
// setInput() and not as a prop (a prop would re-render the page's whole story on every frame); the
// scene that is built later starts from it.
let input: Partial<SceneInput> = {}

function set(next: FieldStatus, reason?: FallbackReason): void {
  status.value = next
  emit('status', next, reason)
}

async function start(): Promise<void> {
  if (!seams.hasWebGL()) return set('fallback', 'no-webgl')
  set('loading')
  let kit
  try {
    kit = await seams.loadScene()
  } catch {
    return set('fallback', 'import')
  }
  // The page may have gone while the chunk was on its way: its canvas is then gone too.
  const el = canvas.value
  if (!el) return
  try {
    scene = kit.createAudienceScene({ three: kit.three, canvas: el, cloud: kit.buildCloud() })
  } catch {
    return set('fallback', 'context')
  }
  scene.setInput(input)
  set('ready')
}

watch(
  () => props.load,
  (load) => {
    if (load && status.value === 'idle' && !scene) void start()
  },
  { immediate: true },
)
defineExpose({
  /** Merges into what the scene shows: where the story is, which customers are lit, the ring, the flash, how many are sent. */
  setInput(next: Partial<SceneInput>) {
    input = { ...input, ...next }
    scene?.setInput(next)
  },
})

onBeforeUnmount(() => {
  scene?.dispose()
  scene = null
})
</script>

<template>
  <canvas v-if="status !== 'fallback'" ref="canvas" class="lp-field" :class="{ 'is-ready': status === 'ready' }" aria-hidden="true"></canvas>
</template>
