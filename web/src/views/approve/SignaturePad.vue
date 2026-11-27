<script setup lang="ts">
// The signature line of the sign-off (F3): a person signs smoothly. Draw on it with a pointer, or let
// the button sign (the automatic signature draws itself like a pen, on motion.signature). The line is a
// pointer surface only: the keyboard signs with the button, so nothing here is the only way to do it.
import { computed, nextTick, ref, useTemplateRef } from 'vue'
import DpSignature from '@/components/ds/DpSignature.vue'
import { strokePath, type Point } from './ink'

const props = defineProps<{
  /** The signature has been given, or is being: the line takes no more ink. */
  locked: boolean
  /** Who signs, for the automatic signature's accessible name. */
  name: string
}>()
const emit = defineEmits<{ ink: [has: boolean] }>()

const ink = useTemplateRef<SVGSVGElement>('ink')
const sig = useTemplateRef<InstanceType<typeof DpSignature>>('sig')
// Replaced, never mutated, while drawing: a stroke is a handful of points and a redraw is cheap.
const strokes = ref<Point[][]>([])
const showAuto = ref(false)
const box = ref({ w: 0, h: 0 })
let drawing = false

const hasInk = computed(() => strokes.value.length > 0)
const viewBox = computed(() => `0 0 ${Math.round(box.value.w)} ${Math.round(box.value.h)}`)

function point(event: PointerEvent): Point {
  const r = ink.value!.getBoundingClientRect()
  box.value = { w: r.width, h: r.height }
  return [event.clientX - r.left, event.clientY - r.top]
}

function down(event: PointerEvent): void {
  if (props.locked) return
  event.preventDefault()
  try {
    ;(event.currentTarget as Element).setPointerCapture(event.pointerId)
  } catch {
    // Older browsers and jsdom have no pointer capture: the stroke simply ends when the pointer leaves.
  }
  drawing = true
  showAuto.value = false
  strokes.value = [...strokes.value, [point(event)]]
}

function move(event: PointerEvent): void {
  if (!drawing) return
  const current = strokes.value[strokes.value.length - 1]!
  const p = point(event)
  const last = current[current.length - 1]!
  if (Math.abs(p[0] - last[0]) + Math.abs(p[1] - last[1]) < 1.5) return
  strokes.value = [...strokes.value.slice(0, -1), [...current, p]]
}

function end(): void {
  if (!drawing) return
  drawing = false
  emit('ink', true)
}

/** Gives the signature a person is about to be stamped with: what was drawn, or the automatic one drawn like a pen. */
async function sign(): Promise<boolean> {
  if (hasInk.value) return true
  showAuto.value = true
  await nextTick()
  return (await sig.value?.play({ duration: 1.5 })) ?? false
}

/** Takes it all off the line. */
function reset(): void {
  strokes.value = []
  showAuto.value = false
  drawing = false
  emit('ink', false)
}

defineExpose({ sign, reset, hasInk })
</script>

<template>
  <div
    class="dp-signoff__line ap-pad"
    :class="{ 'is-locked': locked }"
    role="img"
    aria-label="Signature line. Draw on it with a pointer, or use the Sign and approve button."
    data-ap="pad"
    @pointerdown="down"
    @pointermove="move"
    @pointerup="end"
    @pointercancel="end"
  >
    <span v-if="!hasInk && !showAuto" class="ap-pad__hint" aria-hidden="true"><b>✕</b>Sign here</span>
    <DpSignature ref="sig" :name="name" :hidden="showAuto ? undefined : ''" data-ap="sig" />
    <svg ref="ink" class="ap-ink" aria-hidden="true" :viewBox="viewBox"><path v-for="(s, i) in strokes" :key="i" :d="strokePath(s)" /></svg>
  </div>
</template>
