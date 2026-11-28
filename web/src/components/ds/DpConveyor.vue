<script setup lang="ts">
// One channel's send as a ticket conveyor (F4, F5, S1, D-014). It runs in one of two modes.
//  - follow (the live screen): `sent` is the count of messages the server has handled for this
//    channel, from the live snapshots (one every 250 ms to 2 s). Between snapshots the belt moves
//    toward the latest count at the speed the last two implied, and it never shows more than that
//    count. `paused` is the channel waiting out a 429; `done` is the end of the run.
//  - replay (the landing and the gallery): the mock's timed run on motion.conveyor, with its
//    scripted 429 jam. play() runs it again.
// The belt is drawn by the motion module inside the empty track, so Vue never patches it.
import { computed, getCurrentInstance, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { conveyor, conveyorFollow, format, type ConveyorController, type ConveyorFollower, type ConveyorLabels, type FollowTicketInfo, type RetryTicket } from '@/motion'
import { common, locale } from '@/i18n'
import DpFlap from './DpFlap.vue'
import { m } from './messages'

const props = withDefaults(
  defineProps<{
    channel: 'sms' | 'email'
    /** Messages on this channel; 0 until the campaign is materialised. */
    total: number
    /** Handled so far: accepted + delivered + undelivered + failed + skipped. */
    sent: number
    /** The channel waits out a 429. */
    paused?: boolean
    /** The jam tag's text, e.g. "PAUSED · Retry-After 1s". */
    pauseText?: string
    /** The run is over. */
    done?: boolean
    /** Decided at mount. */
    mode?: 'follow' | 'replay'
    /** The slot's name (default SMS or Email). */
    title?: string
    /** The slot's small line, e.g. "worker → sms-service". */
    caption?: string
    /** The paced rate: labels the gate and sizes a ticket (default 100). */
    ratePerSec?: number
    /** Replay only: seconds after the start when a 429 jams the channel. */
    pauseAt?: number | null
    /** Replay only: seconds the jam lasts. */
    pauseFor?: number
    /** Replay only: ticket numbers drawn as retries. */
    retryTickets?: ReadonlyArray<number | RetryTicket>
    /** Replay only: run once when mounted. */
    autoplay?: boolean
  }>(),
  { mode: 'follow' },
)
const emit = defineEmits<{
  /** The belt's own events: the jam, its end, the end of the run (and the start of a replay). */
  event: [name: 'start' | 'pause' | 'resume' | 'done', info: { sent: number }]
  /** A ticket was clicked: for the link to the message inspector. Tickets are buttons only if someone listens. */
  ticket: [info: FollowTicketInfo]
}>()

const track = useTemplateRef<HTMLElement>('track')
const shown = ref(props.mode === 'replay' ? props.total : Math.min(props.sent, props.total))
const pad = computed(() => String(Math.max(0, Math.floor(props.total))).length)
const name = computed(() => props.title ?? common().channel[props.channel])
// A ticket that can be clicked is a tab stop, so tickets are made clickable only for a screen that handles the click.
// What the belt writes itself, in the language of the moment.
const words = (): Partial<ConveyorLabels> => {
  const { sms, email, ...rest } = m().conveyor
  return { ...rest, channel: (c) => (c === 'sms' ? sms : email) }
}
const clickable = !!getCurrentInstance()?.vnode.props?.onTicket

let follower: ConveyorFollower | null = null
let replay: ConveyorController | null = null

onMounted(() => {
  const el = track.value
  if (!el) return
  if (props.mode === 'replay') {
    replay = conveyor(el, {
      total: props.total,
      channel: props.channel,
      labels: words(),
      initial: 'final',
      onTick: (n) => (shown.value = n),
      onEvent: (event, info) => emit('event', event, info),
      ...(props.ratePerSec != null && { ratePerSec: props.ratePerSec }),
      ...(props.pauseAt != null && { pauseAt: props.pauseAt }),
      ...(props.pauseFor != null && { pauseFor: props.pauseFor }),
      ...(props.retryTickets && { retryTickets: props.retryTickets }),
    })
    if (clickable) replay.onTicketClick((t) => emit('ticket', { seq: t.seq, from: t.index, to: t.index, id: t.id, channel: t.channel, state: t.held ? 'held' : 'sent', el: t.el }))
    if (props.autoplay) void replay.run()
    return
  }
  follower = conveyorFollow(el, {
    channel: props.channel,
    labels: words(),
    onTick: (n) => (shown.value = n),
    onEvent: (event, info) => emit('event', event, info),
    ...(props.ratePerSec != null && { ratePerSec: props.ratePerSec }),
  })
  if (clickable) follower.onTicketClick((info) => emit('ticket', info))
  // What the screen opens with is shown as it is: a page opened mid-run does not count up from zero.
  follower.update({ total: props.total, sent: props.sent, paused: props.paused, pauseText: props.pauseText, done: props.done }, { instant: true })
})

watch(
  () => [props.total, props.sent, props.paused, props.pauseText, props.done] as const,
  ([total, sent, paused, pauseText, done]) => follower?.update({ total, sent, paused, pauseText, done }),
)

watch(
  () => locale(),
  () => {
    follower?.setLabels(words())
    replay?.setLabels(words())
  },
)

onBeforeUnmount(() => {
  follower?.destroy()
  replay?.destroy()
})

defineExpose({
  /** Replay only: runs the timed belt from the start. */
  play: (): Promise<boolean> => replay?.run() ?? Promise.resolve(false),
})
</script>

<template>
  <div class="dp-conveyor" :data-channel="channel">
    <div class="dp-conveyor__slot"><b>{{ name }}</b><span v-if="caption">{{ caption }}</span></div>
    <div ref="track" class="dp-conveyor__track"></div>
    <div class="dp-conveyor__meter">
      <!-- The tiles are zero-padded to keep their width, and their own screen-reader copy is padded too, so the plain number is spoken instead. -->
      <p class="dp-conveyor__count"><DpFlap aria-hidden="true" :value="shown" size="sm" :pad="pad" :duration="0" /><span class="dp-sr">{{ format(shown) }}</span><span>/ {{ format(total) }} {{ m().conveyorHandled }}</span></p>
      <slot :shown="shown" :sent="sent" :total="total" :paused="!!paused" />
    </div>
  </div>
</template>
