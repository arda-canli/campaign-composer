<script setup lang="ts">
// Scene 5: then it leaves at a steady pulse. Two ticket conveyors (DpConveyor, replay), one per
// channel, at 100 a second each; at the fifth second the SMS provider answers 429 and the whole
// channel waits out Retry-After, then carries on where it stopped. The tallies, the send clock,
// the belts' tags and the event log all read run.ts at the same elapsed time the belts run on, so
// they agree with the belts at every frame. "Duplicates" is circled when the run ends.
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { DpCircledZero, DpConveyor, DpFlap, DpTally, type TallyItem } from '@/components/ds'
import { EXAMPLE } from './example'
import { idleSend, SEND_SECONDS, sendAt } from './run'
import { stopwatch } from './stopwatch'

const props = defineProps<{ armed: boolean; settled: boolean }>()
const emit = defineEmits<{
  /** Messages sent on each channel, at every frame of the run (the stage's cloud lets those customers go). */
  progress: [sms: number, email: number]
}>()

const a = EXAMPLE.audience

type Phase = 'idle' | 'running' | 'done'
const phase = ref<Phase>(props.settled ? 'done' : 'idle')
const seconds = ref(0)
// Another key is a fresh pair of belts: the only way to stop a replay (a belt has no cancel), used when the scroll goes back above the scene.
const belts = ref(0)
const smsBelt = useTemplateRef<InstanceType<typeof DpConveyor>>('smsBelt')
const emailBelt = useTemplateRef<InstanceType<typeof DpConveyor>>('emailBelt')

const clock = stopwatch(SEND_SECONDS + 0.05, (t) => {
  seconds.value = t
  const s = sendAt(t)
  emit('progress', s.sms.sent, s.email.sent)
  if (t >= SEND_SECONDS + 0.05) phase.value = 'done'
})

const run = computed(() => (phase.value === 'idle' ? idleSend() : phase.value === 'done' ? sendAt(SEND_SECONDS) : sendAt(seconds.value)))

function go(): void {
  phase.value = 'running'
  clock.start()
  void smsBelt.value?.play()
  void emailBelt.value?.play()
}

function stop(): void {
  clock.stop()
  belts.value++
  phase.value = 'idle'
  seconds.value = 0
  emit('progress', 0, 0)
}

watch(
  () => props.armed,
  (on) => {
    if (props.settled) return
    if (on) go()
    else stop()
  },
)
onMounted(() => {
  if (props.armed && !props.settled) go()
})
onBeforeUnmount(() => clock.stop())

const tally = computed<TallyItem[]>(() => {
  const t = run.value.tally
  return [
    { key: 'del', label: 'Delivered', value: t.delivered, tone: 'leaf' },
    { key: 'und', label: 'Undelivered', value: t.undelivered },
    { key: 'fail', label: 'Failed', value: t.failed, tone: 'alarm', sub: 'invalid number' },
    { key: 'retry', label: 'Retried', value: t.retried, tone: 'sms', sub: '429 / 5xx' },
    { key: 'dup', label: 'Duplicates', value: t.duplicates, tone: 'leaf' },
  ]
})
const runSeconds = Math.round(SEND_SECONDS)
</script>

<template>
  <article id="s5" class="lp-scene lp-s5" data-scene="5" aria-labelledby="h-s5" :data-run="phase">
    <div class="lp-cap lp-s5__cap">
      <p class="dp-eyebrow"><span class="lp-no">05</span>Send</p>
      <h2 id="h-s5" class="lp-h2">Then it leaves at a steady pulse.</h2>
      <p class="lp-lede lp-lede--opt">At most {{ EXAMPLE.rate }} messages a second per channel: the pacer aims a little below the cap, so a send that wakes late never pushes a second over it. When the SMS provider answers 429, the whole channel waits out Retry-After, then carries on where it stopped.</p>
    </div>
    <div class="lp-s5__meter">
      <p class="lp-clock">
        <i class="dp-ico dp-ico--clock dp-ico--sm" aria-hidden="true"></i><DpFlap :value="run.clock" size="sm" ink /><span>send clock · started {{ EXAMPLE.run.startedAt }}</span>
        <span class="lp-queue">in queue <DpFlap :value="run.queue" size="xs" :duration="0" /></span>
      </p>
      <!-- The numbers change at every frame of the run: a flap that counts toward each new value would never get anywhere, so they cut. -->
      <DpTally :items="tally" label="SMS outcome" :duration="0">
        <template #value="{ item }">
          <span v-if="item.key === 'dup'" class="lp-dup"><DpCircledZero :value="item.value" :play="phase === 'done'" size="md" /></span>
          <DpFlap v-else :value="item.value" plain :duration="0" />
        </template>
      </DpTally>
    </div>
    <div class="lp-s5__machine dp-cq">
      <div class="lp-belts">
        <DpConveyor :key="`sms-${belts}`" ref="smsBelt" mode="replay" channel="sms" :total="a.sms" :sent="0" :pause-at="EXAMPLE.run.pauseAt" :pause-for="EXAMPLE.run.pauseFor" :retry-tickets="[{ seq: 21, label: '503 ↻ 2/5' }, { seq: 70, label: '429 ↻ 2/5' }]" caption="queue → sms-service">
          <p class="dp-conveyor__rate">
            <span class="dp-state" :class="`dp-state--${run.rate.sms.kind}`">{{ run.rate.sms.text }}</span>
            <span v-show="run.tags.tooMany" class="dp-tag dp-tag--alarm lp-tag">429 · paused {{ EXAMPLE.run.pauseFor }} s</span>
          </p>
        </DpConveyor>
        <DpConveyor :key="`email-${belts}`" ref="emailBelt" mode="replay" channel="email" :total="a.email" :sent="0" :retry-tickets="[{ seq: 24, label: '503 ↻ 2/5' }]" caption="queue → email-service">
          <p class="dp-conveyor__rate">
            <span class="dp-state" :class="`dp-state--${run.rate.email.kind}`">{{ run.rate.email.text }}</span>
            <span v-show="run.tags.unavailable" class="dp-tag lp-tag">1 retry · 503</span>
          </p>
        </DpConveyor>
      </div>
    </div>
    <div class="lp-s5__foot">
      <div class="lp-s5__note">
        <p>Each ticket is one send. Its idempotency key is <span class="dp-mono">uuid5(campaign · recipient · channel)</span>, so a retry reuses the key and nobody gets the same message twice.</p>
        <button class="dp-btn dp-btn--secondary dp-btn--sm" type="button" :disabled="phase === 'running'" @click="go"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay the send · about {{ runSeconds }} s</button>
      </div>
      <ol class="dp-log" aria-label="Event log, newest first" aria-live="polite">
        <li v-for="(l, i) in run.log" :key="l.at" class="dp-log__item" :class="[`dp-log__item--${l.kind}`, { 'dp-log__item--new': phase === 'running' && i === 0 && run.log.length > 1 }]"><time>{{ l.at }}</time><span>{{ l.text }}</span></li>
      </ol>
    </div>
  </article>
</template>
