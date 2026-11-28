<script setup lang="ts">
// The stack as a map: the stations on their grid (the approved mock's layout) with the flows
// drawn between them in one SVG. The SVG is laid over the grid from the stations' real boxes, so
// it is only drawn where the grid has the room (wide screens); below that the stations and the
// numbered list of flows under them say the same. The mock's replay of a recorded send is not
// here: its numbers were an example, and this page only shows what the API reports now.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { badgeAt, boxOf, edgeSpecs, NODE_IDS, pointAlong, routePath, zoneOf, type Boxes, type EdgeSpec } from './edges'
import { m } from './messages'
import type { EdgeFlags, Station } from './model'
import StationCard from './StationCard.vue'

const props = defineProps<{
  stations: readonly Station[]
  flags: Record<string, EdgeFlags>
  /** Whether the flows move: a send queue has running jobs and motion is allowed. */
  flowing: boolean
}>()

// Below this the grid folds to two columns and the SVG is hidden by the container query (system.css).
const WIDE = 990

const map = useTemplateRef<HTMLElement>('map')
const svg = useTemplateRef<SVGSVGElement>('svg')
const geometry = ref<{ width: number; height: number; boxes: Boxes } | null>(null)

function measure() {
  const el = map.value
  if (!el) return
  const hidden = svg.value ? getComputedStyle(svg.value).display === 'none' : false
  if (el.clientWidth < WIDE || hidden) {
    geometry.value = null
    return
  }
  const m = el.getBoundingClientRect()
  const boxes = {} as Boxes
  for (const id of NODE_IDS) {
    const node = el.querySelector<HTMLElement>(`[data-node="${id}"]`)
    if (!node) {
      geometry.value = null
      return
    }
    const r = node.getBoundingClientRect()
    boxes[id] = boxOf(r.left - m.left, r.top - m.top, r.width, r.height)
  }
  geometry.value = { width: m.width, height: m.height, boxes }
}

let observer: ResizeObserver | undefined
onMounted(() => {
  measure()
  // A station that grows (a PAUSED tag, a longer fact) moves the others: measure again when the map's size changes.
  if (typeof ResizeObserver !== 'undefined' && map.value) {
    observer = new ResizeObserver(() => measure())
    observer.observe(map.value)
  }
  // Web fonts change the stations' sizes when they arrive.
  void document.fonts?.ready.then(measure)
})
onBeforeUnmount(() => observer?.disconnect())
watch(
  () => props.stations,
  () => void nextTick(measure),
  { deep: true },
)

const edges = computed<EdgeSpec[]>(() => (geometry.value ? edgeSpecs(geometry.value.boxes) : []))
const zone = computed(() => (geometry.value ? zoneOf(geometry.value.boxes) : null))

const flagsOf = (e: EdgeSpec): EdgeFlags => props.flags[e.id] ?? { off: false, down: false, hot: false }
const edgeClass = (e: EdgeSpec) => {
  const f = flagsOf(e)
  return [
    'e',
    e.kind === 'send' && 'e--send',
    e.kind === 'cb' && 'e--cb',
    // A provider's flow is dotted when it is used and faint when it is not; the call to Claude is dotted either way.
    (e.kind === 'ext' || (e.kind === 'prod' && !f.off)) && 'e--ext',
    f.off && 'e--off',
    f.down && 'e--down',
    f.hot && 'e--hot',
  ]
}
const labelOf = (e: EdgeSpec) => (flagsOf(e).hot ? m().map.paused : e.label)
const labelPos = (e: EdgeSpec) => pointAlong(e.pts, e.labelAt)
</script>

<template>
  <div ref="map" class="sy-map" :class="{ 'is-flowing': flowing }" :data-flowing="flowing ? 'true' : 'false'">
    <svg ref="svg" class="sy-svg" aria-hidden="true" focusable="false" :viewBox="geometry ? `0 0 ${geometry.width} ${geometry.height}` : undefined">
      <template v-if="geometry && zone">
        <rect class="zone" :x="zone.x" :y="zone.y" :width="zone.width" :height="zone.height" rx="18" />
        <text class="zone-lab" :x="zone.labelX" :y="zone.labelY">{{ m().map.zone }}</text>
        <path v-for="e in edges" :id="`sy-e-${e.id}`" :key="e.id" :class="edgeClass(e)" :d="routePath(e.pts)" />
        <template v-for="e in edges" :key="`l-${e.id}`">
          <text v-if="labelOf(e)" class="lab" :class="{ 'lab--cb': e.kind === 'cb', 'lab--hot': flagsOf(e).hot }" :x="labelPos(e).x" :y="labelPos(e).y - 6" text-anchor="middle">{{ labelOf(e) }}</text>
        </template>
        <!-- Numbered badges sit in the gaps, on top of everything; the list under the map says what each one carries. -->
        <g v-for="e in edges" :key="`b-${e.id}`" class="bd" :class="{ 'bd--off': flagsOf(e).off }">
          <circle :cx="badgeAt(e).x" :cy="badgeAt(e).y" r="8.5" />
          <text :x="badgeAt(e).x" :y="badgeAt(e).y + 3.4" text-anchor="middle">{{ e.n }}</text>
        </g>
      </template>
    </svg>
    <StationCard v-for="s in stations" :key="s.id" :station="s" />
    <p class="sy-ext1" aria-hidden="true">{{ m().map.outside }}</p>
  </div>
</template>
