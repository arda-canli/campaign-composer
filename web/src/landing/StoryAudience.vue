<script setup lang="ts">
// Scene 2: every phrase of the brief becomes a rule you can check. The marked phrases light up as
// the chips of the rule are punched in, one by one (DpDieSet), Claude's tool calls fill the routing
// slip (DpRoutingSlip), and the count beside the cloud narrows (DpFlap): 5,000 customers, then
// city, cart, no purchase, then the system's consent, which splits the audience by channel.
// It draws no cloud itself: the stage's three.js canvas does (AudienceField), or, when that cannot
// run or the layout is stacked, the 2D constellation in this scene's own box.
import { computed } from 'vue'
import { DpConstellation, DpDieSet, DpFlap, DpRoutingSlip } from '@/components/ds'
import { format, type SlipRow } from '@/motion'
import { EXAMPLE } from './example'
import { FOCUS } from './focus'
import { m } from './messages'
import type { StoryState } from './story'

const props = defineProps<{
  state: StoryState
  /** Draw the 2D constellation (stacked layout, reduced motion, or three.js unavailable). */
  show2d: boolean
  /** Reduced motion: the plane does not sway. */
  settled: boolean
}>()

const a = EXAMPLE.audience
const n = (v: number) => format(v)

// The system's consent chip is locked: it cannot be taken out, so it cannot be shown out either. It is added when the
// scroll reaches it, and punches in as it is mounted; the user's chips are in the set from the start and punch in by turns.
const chips = computed(() => {
  const words = Object.values(m().audience.chips)
  return EXAMPLE.rule
    .map((r, i) => ({ key: r.label, label: words[i] ?? r.label, ...(r.lang && { lang: r.lang }), ...(r.system && { system: true }), removed: i >= props.state.chipsLit }))
    .filter((c) => !c.system || props.state.chipsLit >= EXAMPLE.rule.length)
})

const steps = computed<SlipRow[]>(() => [
  { key: 'schema', tool: 'get_schema', label: m().audience.readSchema, state: props.state.slip.schema, ms: 300 },
  { key: 'count', tool: 'count_audience', label: m().audience.countAudience(n(a.people)), state: props.state.slip.count, ms: 200 },
  { key: 'sample', tool: 'sample_customers', label: m().audience.sample, state: props.state.slip.sample, ms: 200 },
])

// What the count says for the chips in so far.
const of = computed(() => m().audience.of(props.state.chipsLit, n(EXAMPLE.population)))

interface Key {
  cls: string
  label: string
  n: number
}
const legend = computed<Key[]>(() => {
  const k = props.state.chipsLit
  if (k === 4) {
    return [
      { cls: 'both', label: m().audience.both, n: a.both },
      { cls: 'sms', label: m().audience.smsOnly, n: a.smsOnly },
      { cls: 'email', label: m().audience.emailOnly, n: a.emailOnly },
      { cls: 'ground', label: m().audience.outside, n: a.outside },
    ]
  }
  if (k === 0) return [{ cls: 'ground', label: m().audience.all, n: EXAMPLE.population }]
  return [
    { cls: '', label: m().audience.soFar, n: props.state.audience },
    { cls: 'ground', label: m().audience.outside, n: EXAMPLE.population - props.state.audience },
  ]
})

// The 2D plane's numbers: before the consent chip the audience is one colour (no channel counts yet).
const plane = computed(() => {
  const lit = props.state.chipsLit
  return { total: lit ? props.state.audience : 0, sms: props.state.split ? a.sms : 0, email: props.state.split ? a.email : 0, both: props.state.split ? a.both : 0 }
})

const mark = (k: number) => props.state.chipsLit >= k
</script>

<template>
  <article id="s2" class="lp-scene lp-s2" data-scene="2" aria-labelledby="h-s2">
    <div class="lp-cap">
      <p class="dp-eyebrow"><span class="lp-no">02</span>{{ m().audience.eyebrow }}</p>
      <h2 id="h-s2" class="lp-h2">{{ m().audience.title }}</h2>
      <p class="lp-lede lp-lede--opt">{{ m().audience.lede }}</p>
      <!-- The numbers are the order the rule's chips are punched in (city is 1, cart_add 2, no purchase 3), as in the brief's own wording. -->
      <p class="lp-strip dp-voice-text" lang="tr">
        <mark :class="{ 'is-lit': mark(2) }" data-n="2">Son 30 günde sepetine ürün ekleyip<span class="lp-mk" aria-hidden="true">2</span></mark>
        <mark :class="{ 'is-lit': mark(3) }" data-n="3">alışveriş yapmayan<span class="lp-mk" aria-hidden="true">3</span></mark>
        <mark :class="{ 'is-lit': mark(1) }" data-n="1">İstanbul'daki<span class="lp-mk" aria-hidden="true">1</span></mark>
        kullanıcılara %30 indirim hatırlatması gönder.
      </p>
      <DpDieSet class="lp-dies" :chips="chips" :removable="false" :enter="settled ? 'none' : 'punch'" :label="m().audience.ruleLabel" />
      <DpRoutingSlip class="lp-slip dp-cq" :steps="steps" :title="m().audience.slipTitle" :aside="m().audience.slipAside" />
    </div>
    <div class="lp-s2__viz dp-cq">
      <div class="lp-viz">
        <DpConstellation v-if="show2d" :total="plane.total" :sms="plane.sms" :email="plane.email" :both="plane.both" :population="EXAMPLE.population" :seed="20261125" :focus="FOCUS" :drift="!settled" />
        <div class="dp-constellation__hud lp-hud" :class="{ 'is-split': state.split }">
          <!-- The tiles are zero-padded, so their own screen-reader copy is too: the plain number is spoken instead. -->
          <DpFlap aria-hidden="true" :value="state.audience" size="xl" :pad="4" :duration="0.5" /><span class="dp-sr">{{ n(state.audience) }}</span>
          <p class="lp-hud__of">{{ of }}</p>
          <p class="lp-hud__split">
            <span class="dp-legend__item"><i class="dp-legend__key dp-legend__key--sms"></i>{{ m().audience.smsConsent }} <b>{{ n(a.sms) }}</b></span>
            <span class="dp-legend__item"><i class="dp-legend__key dp-legend__key--email"></i>{{ m().audience.emailConsent }} <b>{{ n(a.email) }}</b></span>
          </p>
        </div>
        <div class="dp-constellation__legend lp-legendwrap">
          <div class="dp-legend lp-legend">
            <span v-for="k in legend" :key="k.label" class="dp-legend__item"><i class="dp-legend__key" :class="k.cls && `dp-legend__key--${k.cls}`"></i>{{ k.label }} <b>{{ n(k.n) }}</b></span>
          </div>
        </div>
        <!-- The canvas and the count are pictures; this is the audience as text. -->
        <p class="dp-sr" data-testid="audience-summary">
          {{ m().audience.summary(n(a.people), n(EXAMPLE.population), n(a.both), n(a.smsOnly), n(a.emailOnly), n(a.outside)) }}
        </p>
      </div>
    </div>
  </article>
</template>
