<script setup lang="ts">
// Throughput (S1, T1): messages accepted per second, per channel, from the server's own series, with the
// limit and the target of /v1/app drawn as lines and the busiest second the provider itself counted beside
// it. The chart is SVG; "Show as table" gives the same series as numbers. Nothing is smoothed or invented.
// The live screen and the campaign report share it; the report gives it its own title.
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import type { Channel, ProviderStats, RunChannelStats, RunStats } from '@/api'
import DpButton from '@/components/ds/DpButton.vue'
import DpTable from '@/components/ds/DpTable.vue'
import { common } from '@/i18n'
import { format } from '@/motion'
import { clockTime } from '@/utils/time'
import { plotOf, tableOf } from './chart'
import { decimalText, m } from './messages'
import { bucketNote, busiestOf, plotLabel, verdictOf, type Caps } from './throughput'

const props = defineProps<{
  channels: readonly Channel[]
  /** null until the statistics have been read. */
  stats: RunStats | null
  provider: ProviderStats | null
  /** The per-channel limit and target of /v1/app; null until the app has answered. */
  gates: Record<Channel, number> | null
  targets: Record<Channel, number> | null
  title?: string
  /** Instead of the line about the limit and target, which is shown when there are gates. */
  aside?: string
  /** Requirement tags beside the title: "S1". */
  tags?: readonly string[]
}>()

const NAME = (c: Channel): string => common().channel[c]
// The default title is read at use time: a default in the props would be fixed in the language of the first render.
const heading = computed(() => props.title ?? m().throughputTitle)

// The plot is as wide as its box, so its text stays the size it is drawn at; without a box (a test, a
// browser without ResizeObserver) it is a sensible width.
const box = useTemplateRef<HTMLElement>('box')
const width = ref(640)
let observer: ResizeObserver | undefined
onMounted(() => {
  const el = box.value
  if (!el) return
  if (el.clientWidth > 0) width.value = el.clientWidth
  if (typeof ResizeObserver === 'undefined') return
  observer = new ResizeObserver(() => {
    if (el.clientWidth > 0) width.value = el.clientWidth
  })
  observer.observe(el)
})
onBeforeUnmount(() => observer?.disconnect())

const caps = computed<Caps>(() => props.gates ?? {})
const targets = computed<Caps>(() => props.targets ?? {})
const runs = computed<Partial<Record<Channel, RunChannelStats | null>>>(() => props.stats?.channels ?? {})
const plot = computed(() => plotOf({ runs: runs.value, channels: props.channels, cap: caps.value, target: targets.value, width: width.value }))
const busiest = computed(() => busiestOf(props.channels, props.stats, props.provider))
const verdict = computed(() => verdictOf(busiest.value, caps.value))
const label = computed(() => plotLabel(busiest.value, caps.value))
const note = computed(() =>
  bucketNote(
    plot.value.rows.flatMap((r) => {
      const run = runs.value[r.channel]
      return run ? [{ channel: r.channel, run }] : []
    }),
  ),
)

const showTable = ref(false)
const table = computed(() => tableOf(runs.value))
// Only the channels that drew a row have a column: a channel with nothing sent has no series.
const columns = computed(() =>
  props.channels
    .filter((c) => (runs.value[c]?.rate.series.length ?? 0) > 0)
    .map((c) => {
      const seconds = runs.value[c]?.rate.bucket_seconds ?? 1
      return { channel: c, head: seconds > 1 ? m().perSecondAverage(NAME(c), format(seconds)) : m().perSecond(NAME(c)) }
    }),
)
const cell = (value: number | null): string => (value === null ? '—' : format(value))

const empty = computed(() => (props.stats === null ? m().readingStats : m().plotEmpty))
const provided = (n: number | null): string => (n === null ? m().notReported : `${format(n)}/s`)
</script>

<template>
  <section class="dp-card" aria-labelledby="lv-chart-h" data-lv="throughput">
    <div class="dp-card__head">
      <h2 id="lv-chart-h" class="dp-card__title">{{ heading }}</h2>
      <span v-if="tags?.length" class="lv-tags"><span v-for="tag in tags" :key="tag" class="dp-tag">{{ tag }}</span></span>
      <span v-if="aside || gates" class="dp-card__aside">{{ aside ?? m().throughputAside }}</span>
    </div>

    <div ref="box" class="lv-plot">
      <p v-if="plot.rows.length === 0" class="lv-plot__empty" data-lv="plot-empty">{{ empty }}</p>
      <div v-else :aria-label="label" role="img" data-lv="plot">
        <svg :viewBox="`0 0 ${plot.width} ${plot.height}`" :width="plot.width" :height="plot.height" aria-hidden="true" focusable="false">
          <g v-for="row in plot.rows" :key="row.channel">
            <text class="rt" :x="plot.left" :y="row.top - 6">{{ NAME(row.channel) }}</text>
            <line class="g" :x1="plot.left" :x2="plot.width - plot.right" :y1="row.baseline" :y2="row.baseline" />
            <line v-if="row.cap" class="lim" :x1="plot.left" :x2="plot.width - plot.right" :y1="row.cap.y" :y2="row.cap.y" />
            <line v-if="row.target" class="tgt" :x1="plot.left" :x2="plot.width - plot.right" :y1="row.target.y" :y2="row.target.y" />
            <rect
              v-for="bar in row.bars"
              :key="bar.t"
              class="bar"
              :class="[`bar--${row.channel}`, { 'is-over': bar.over }]"
              :x="bar.x"
              :y="bar.y"
              :width="bar.w"
              :height="bar.h"
              :data-lv="`tp-bar-${row.channel}`"
              :data-rate="+bar.rate.toFixed(1)"
              :data-t="bar.t"
            >
              <title>{{ clockTime(bar.t) }} · {{ NAME(row.channel) }} {{ decimalText(+bar.rate.toFixed(1)) }}/s</title>
            </rect>
            <!-- The labels come after the bars so a tall bar does not cover them; a pale outline keeps them readable over one. -->
            <text v-if="row.cap" class="ann" :x="plot.width - plot.right" :y="row.cap.y - 5" text-anchor="end" :data-lv="`cap-${row.channel}`">{{ m().limitLabel(format(row.cap.value)) }}</text>
            <text v-if="row.target" class="ann" :x="plot.width - plot.right" :y="row.target.y + 12" text-anchor="end" :data-lv="`target-${row.channel}`">{{ m().targetLabel(format(row.target.value)) }}</text>
          </g>
          <text v-for="(tick, i) in plot.ticks" :key="i" class="ax" :x="tick.x" :y="plot.height - 8" :text-anchor="i === 0 ? 'start' : i === plot.ticks.length - 1 ? 'end' : 'middle'">{{ clockTime(tick.t) }}</text>
        </svg>
      </div>
    </div>

    <p v-if="note" class="lv-plot__note" data-lv="bucket-note">{{ note }}</p>

    <div v-if="busiest.length > 0" class="lv-busiest">
      <p v-for="b in busiest" :key="b.channel" :data-lv="`busiest-${b.channel}`"><b>{{ NAME(b.channel) }}</b> {{ m().busiest(provided(b.provider), format(b.ours)) }}</p>
      <p v-if="verdict" class="lv-verdict" :class="{ 'is-over': !verdict.ok }" data-lv="s1">{{ verdict.text }}</p>
    </div>

    <div v-if="plot.rows.length > 0" class="lv-table">
      <DpButton size="sm" variant="ghost" :aria-expanded="showTable ? 'true' : 'false'" data-lv="table-toggle" @click="showTable = !showTable">{{ showTable ? m().hideTable : m().showTable }}</DpButton>
      <DpTable v-if="showTable" compact :caption="m().tableCaption" data-lv="table" class="lv-tbl">
        <template #head>
          <tr><th scope="col">{{ m().second }}</th><th v-for="c in columns" :key="c.channel" scope="col" class="is-num">{{ c.head }}</th></tr>
        </template>
        <tr v-for="row in table" :key="row.t">
          <th scope="row" class="is-mono">{{ clockTime(row.t) }}</th>
          <td v-for="c in columns" :key="c.channel" class="is-num">{{ cell(row[c.channel]) }}</td>
        </tr>
      </DpTable>
    </div>
  </section>
</template>
