<script setup lang="ts">
// Every message, by state (F5, A2): the seven states of each channel as the server counts them, in the
// order a message passes through them: queued, sending, accepted, then one final state. A zero stays
// on the screen as a zero, because "nobody was skipped" is as much an answer as "3 were". A cell opens
// the messages in that state.
import type { Channel, Counts, MessageState, StateCounts } from '@/api'
import DpFlap from '@/components/ds/DpFlap.vue'
import { common, stateLabel } from '@/i18n'
import { format } from '@/motion'
import { totalOf } from '../shared/counts'
import { m } from './messages'

const props = defineProps<{ channels: readonly Channel[]; counts: Counts | null }>()
const emit = defineEmits<{ open: [channel: Channel, state: MessageState] }>()

const FLOW: readonly MessageState[] = ['queued', 'sending', 'accepted']
const ENDS: readonly MessageState[] = ['delivered', 'undelivered', 'failed', 'skipped']
const NAME = (c: Channel): string => common().channel[c]
const STATE = (s: MessageState): string => stateLabel('message', s)
const NONE: StateCounts = { queued: 0, sending: 0, accepted: 0, delivered: 0, undelivered: 0, failed: 0, skipped: 0 }

const of = (channel: Channel): StateCounts => props.counts?.[channel] ?? NONE

/** The bar's segments: what is in the air is accepted plus sending, and a state with nothing in it is not drawn. */
function segments(channel: Channel): Array<{ cls: string; n: number }> {
  const c = of(channel)
  return [
    { cls: 'is-del', n: c.delivered },
    { cls: 'is-acc', n: c.accepted + c.sending },
    { cls: 'is-und', n: c.undelivered },
    { cls: 'is-fail', n: c.failed },
    { cls: 'is-skip', n: c.skipped },
    { cls: 'is-queue', n: c.queued },
  ].filter((s) => s.n > 0)
}

function words(channel: Channel): string {
  const c = of(channel)
  return m().barWords(NAME(channel), format(c.delivered), format(c.accepted + c.sending), format(c.undelivered), format(c.failed), format(c.skipped), format(c.queued))
}
</script>

<template>
  <section class="dp-card" aria-labelledby="lv-states-h" data-lv="states">
    <div class="dp-card__head">
      <h2 id="lv-states-h" class="dp-card__title" data-lv="states-head">{{ m().statesTitle }}</h2>
      <span class="dp-card__aside" data-lv="states-flow">{{ m().statesFlow(STATE('queued'), STATE('sending'), STATE('accepted')) }}</span>
    </div>
    <div v-for="channel in channels" :key="channel" class="lv-rib" :data-lane="channel" :data-lv="`states-${channel}`">
      <p class="lv-rib__ch"><b>{{ NAME(channel) }}</b><span>{{ m().messages(format(totalOf(of(channel)))) }}</span></p>
      <ol class="lv-rib__flow" :aria-label="m().inFlight(NAME(channel))">
        <li v-for="state in FLOW" :key="state" class="lv-cell">
          <button type="button" class="lv-cellbtn" :class="{ 'is-zero': of(channel)[state] === 0 }" :data-lv="`cell-${channel}-${state}`" :aria-label="m().showState(NAME(channel), STATE(state))" @click="emit('open', channel, state)">
            <span class="dp-state" :class="`dp-state--${state}`">{{ STATE(state) }}</span>
            <DpFlap :value="of(channel)[state]" plain :duration="0.5" />
          </button>
        </li>
      </ol>
      <ul class="lv-rib__ends" :aria-label="m().finalStates(NAME(channel))">
        <li v-for="state in ENDS" :key="state" class="lv-cell">
          <button type="button" class="lv-cellbtn" :class="{ 'is-zero': of(channel)[state] === 0 }" :data-lv="`cell-${channel}-${state}`" :aria-label="m().showState(NAME(channel), STATE(state))" @click="emit('open', channel, state)">
            <span class="dp-state" :class="`dp-state--${state}`">{{ STATE(state) }}</span>
            <DpFlap :value="of(channel)[state]" plain :tone="state === 'delivered' ? 'leaf' : state === 'failed' ? 'alarm' : undefined" :duration="0.5" />
          </button>
        </li>
      </ul>
      <div class="dp-outcome lv-rib__bar" role="img" :aria-label="words(channel)" :data-lv="`bar-${channel}`">
        <i v-for="s in segments(channel)" :key="s.cls" :class="s.cls" :style="{ flex: s.n }"></i>
      </div>
    </div>
  </section>
</template>
