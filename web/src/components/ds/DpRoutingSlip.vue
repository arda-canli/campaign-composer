<script setup lang="ts">
// Claude's tool calls as a routing slip (F2, D-014). It runs in one of two modes.
//  - follow (the screens): `steps` is the list the compose store builds from `step` events, and
//    a row changes only when its state is given a new value. Nothing here keeps a clock, so a
//    row cannot show "done" before the server said so.
//  - replay (the landing and the gallery): the mock's timed animation, on motion.slip. The rows
//    are drawn finished, and play() runs them again.
// The rows are drawn by the motion module inside the empty <ol>, so Vue never patches them.
import { onBeforeUnmount, onMounted, useTemplateRef, watch } from 'vue'
import { locale } from '@/i18n'
import { slip, slipFollow, type SlipFollower, type SlipLabels, type SlipOptions, type SlipPhase, type SlipRow, type SlipStep } from '@/motion'
import { m } from './messages'
import { cancelMotion, useAlive } from './motion'

const props = withDefaults(
  defineProps<{
    steps: readonly SlipRow[]
    /** Decided at mount. */
    mode?: 'follow' | 'replay'
    title?: string
    /** The head's right side, e.g. "4 of max 8 calls". */
    aside?: string
    /** The list's accessible name. */
    label?: string
    /** Replay only: the timing options of motion.slip. */
    options?: SlipOptions
    /** Replay only: play once when mounted. */
    autoplay?: boolean
  }>(),
  { mode: 'follow' },
)
const emit = defineEmits<{
  /** Replay only, as motion.slip reports it. */
  step: [index: number, phase: SlipPhase, row: SlipRow]
  played: []
}>()

const list = useTemplateRef<HTMLElement>('list')
const alive = useAlive()

const words = (): SlipLabels => {
  const { done, failed, waiting, running } = m().slip
  return { done, failed, waiting, running }
}
let follower: SlipFollower | null = null

// A replay shows each row's final state: a row that is still pending or running has none yet.
const toStep = (r: SlipRow): SlipStep => ({ tool: r.tool, label: r.label, state: r.state === 'error' ? 'error' : 'done', ...(r.ms != null && { ms: r.ms }), ...(r.stamp && { stamp: r.stamp }) })
const atRest = () => void slip(list.value, props.steps.map(toStep), { instant: true, labels: words() })

async function play(): Promise<boolean> {
  const ok = await slip(list.value, props.steps.map(toStep), {
    labels: words(),
    ...props.options,
    // A cancelled replay reports nothing more, and neither does one whose screen has gone.
    onStep: (i, phase) => {
      const row = props.steps[i]
      if (alive() && row) emit('step', i, phase, row)
    },
  })
  if (ok && alive()) emit('played')
  return ok
}

onMounted(() => {
  if (props.mode === 'replay') {
    atRest()
    if (props.autoplay) void play()
  } else {
    follower = slipFollow(list.value, { labels: words() })
    follower.sync(props.steps, { instant: true })
  }
})

// Deep, because the store changes its rows in place as well as appending them.
watch(
  () => props.steps,
  (steps) => {
    if (props.mode === 'replay') atRest()
    else follower?.sync(steps)
  },
  { deep: true },
)

// A switch of language rewrites the words on the rows that are there.
watch(
  () => locale(),
  () => {
    if (props.mode === 'replay') atRest()
    else follower?.setLabels(words())
  },
)

onBeforeUnmount(() => {
  follower?.destroy()
  cancelMotion(list.value, 'slip')
})

defineExpose({ play })
</script>

<template>
  <div class="dp-slip">
    <p class="dp-slip__head"><span>{{ title ?? m().slip.title }}</span><span v-if="aside">{{ aside }}</span></p>
    <ol ref="list" class="dp-slip__rows" :aria-label="label ?? m().slip.label"></ol>
  </div>
</template>
