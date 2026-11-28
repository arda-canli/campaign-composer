<script setup lang="ts">
// The audience as a plane of points (F1, D-014): every customer is a dot, and the ones the rule
// reaches rise and take the colour of their channel. `total`, `sms` and `email` are the numbers of
// the `audience` event (or the campaign's saved audience); a change re-lights the dots with the
// mock's ripple, dimming them when the count drops and lighting them when it rises. The plane
// represents the audience and does not enumerate it (at most 5,000 dots), so the legend carries
// the real numbers. `both` is how many of the audience consented to both channels, as the CRM counted
// it: with it the legend's four groups are exact and the dots split in proportion to them. Without it
// (an audience saved before it was counted) the legend says only SMS, email and who is outside, because
// sms + email - total is a lower bound and not a count. The canvas is decorative: the count and the
// legend are text.
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { audienceDots, constellation, format, type ConstellationController, type ConstellationPoint } from '@/motion'
import DpFlap from './DpFlap.vue'
import { m } from './messages'

const props = withDefaults(
  defineProps<{
    /** The audience: how many people the rule reaches. */
    total: number
    /** Of the audience, those who consented to each channel. */
    sms: number
    email: number
    /** Of the audience, those who consented to both. Null or absent when it was never counted. */
    both?: number | null
    /** How many customers there are in all. Without it the plane is a full one and nobody is "not in the audience". */
    population?: number | null
    /** The same seed draws the same layout. */
    seed?: number
    /** Where the audience gathers on the plane, [x, z] on the unit disc. */
    focus?: readonly [number, number]
    /** The sample list's size: a hovered dot reports `sample` = its index in it. */
    samples?: number
    /** Sway slowly while it is on screen (off under reduced motion). */
    drift?: boolean
    /** What the count says it is. */
    label?: string
  }>(),
  { drift: true, samples: 5 },
)
const emit = defineEmits<{
  hover: [point: ConstellationPoint | null]
  select: [point: ConstellationPoint]
}>()

const canvas = useTemplateRef<HTMLCanvasElement>('canvas')
const point = ref<ConstellationPoint | null>(null)
const dots = computed(() => audienceDots({ total: props.total, sms: props.sms, email: props.email, both: props.both, population: props.population }))
// The count's tiles keep the width of the biggest number it can show, as the mock's do.
const hudPad = computed(() => String(Math.max(props.total, props.population ?? 0)).length)
let ctl: ConstellationController | null = null

function create(): void {
  const el = canvas.value
  if (!el) return
  const d = dots.value
  ctl = constellation(el, {
    total: d.dots,
    lit: d.lit,
    sms: d.sms,
    email: d.email,
    ...(d.both != null && { both: d.both }),
    samples: props.samples,
    drift: props.drift,
    ...(props.seed != null && { seed: props.seed }),
    ...(props.focus && { focus: props.focus }),
    onHover: (p) => {
      point.value = p
      emit('hover', p)
    },
    onClick: (p) => emit('select', p),
  })
}

onMounted(create)

// What is fixed when the plane is made: its size, its layout, its sway. A change starts a new plane.
// (A list of sources, so it runs when one of them changes, not whenever a computed makes a new object.)
watch([() => dots.value.dots, () => props.seed, () => props.focus?.join(','), () => props.drift, () => props.samples], () => {
  ctl?.destroy()
  point.value = null
  create()
})
// Everything else is a change of the audience: re-light.
watch([() => dots.value.lit, () => dots.value.sms, () => dots.value.email, () => dots.value.both], ([lit, sms, email, both]) => {
  const now = ctl?.stats()
  // A plane that was just remade already has these numbers. (A plane drawn from the lower bound has
  // the overlap it derived, so an unknown one is not compared.)
  if (!ctl || (now && now.lit === lit && now.sms === sms && now.email === email && (both == null || now.both === both))) return
  ctl.setLit(lit, { sms, email, ...(both != null && { both }) })
})

onBeforeUnmount(() => ctl?.destroy())

defineExpose({
  /** Clears the plane and lights the audience again, with the ripple. */
  replay() {
    const d = dots.value
    ctl?.setLit(0, undefined, { instant: true })
    ctl?.setLit(d.lit, { sms: d.sms, email: d.email, ...(d.both != null && { both: d.both }) })
  },
  /** Rings one customer by id; null clears. */
  highlight(id: number | null) {
    ctl?.highlight(id)
  },
})
</script>

<template>
  <div class="dp-constellation">
    <canvas ref="canvas" class="dp-constellation__canvas" aria-hidden="true"></canvas>
    <div class="dp-constellation__hud app-constellation__hud">
      <!-- The tiles are zero-padded, so their own screen-reader copy is too: the plain number is spoken instead. -->
      <DpFlap aria-hidden="true" :value="total" size="lg" :pad="hudPad" :duration="1.1" /><span class="dp-sr">{{ format(total) }}</span>
      <p><b>{{ label ?? m().constellation.label }}</b><template v-if="population != null"> · {{ m().constellation.ofCustomers(format(population)) }}</template></p>
    </div>
    <div class="dp-constellation__legend">
      <div class="dp-legend app-constellation__legend">
        <!-- With the overlap the four groups are exact. Without it only what is known is shown: the channels' own counts. -->
        <template v-if="dots.legend.both != null">
          <span class="dp-legend__item"><i class="dp-legend__key dp-legend__key--both"></i>{{ m().constellation.both }} <b><DpFlap :value="dots.legend.both" plain size="xs" :duration="0.6" /></b></span>
          <span class="dp-legend__item"><i class="dp-legend__key dp-legend__key--sms"></i>{{ m().constellation.smsOnly }} <b><DpFlap :value="dots.legend.smsOnly ?? 0" plain size="xs" :duration="0.6" /></b></span>
          <span class="dp-legend__item"><i class="dp-legend__key dp-legend__key--email"></i>{{ m().constellation.emailOnly }} <b><DpFlap :value="dots.legend.emailOnly ?? 0" plain size="xs" :duration="0.6" /></b></span>
          <span v-if="(dots.legend.noConsent ?? 0) > 0" class="dp-legend__item"><i class="dp-legend__key"></i>{{ m().constellation.noConsent }} <b><DpFlap :value="dots.legend.noConsent ?? 0" plain size="xs" :duration="0.6" /></b></span>
        </template>
        <template v-else>
          <span class="dp-legend__item"><i class="dp-legend__key dp-legend__key--sms"></i>{{ m().constellation.sms }} <b><DpFlap :value="dots.legend.sms" plain size="xs" :duration="0.6" /></b></span>
          <span class="dp-legend__item"><i class="dp-legend__key dp-legend__key--email"></i>{{ m().constellation.email }} <b><DpFlap :value="dots.legend.email" plain size="xs" :duration="0.6" /></b></span>
        </template>
        <span v-if="dots.legend.out != null" class="dp-legend__item"><i class="dp-legend__key dp-legend__key--ground"></i>{{ m().constellation.outside }} <b><DpFlap :value="dots.legend.out" plain size="xs" :duration="0.6" /></b></span>
      </div>
    </div>
    <div class="dp-constellation__tip" :hidden="!point" :style="point ? { left: point.x + 'px', top: point.y + 'px' } : undefined">
      <slot v-if="point" name="tip" :point="point" />
    </div>
  </div>
</template>
