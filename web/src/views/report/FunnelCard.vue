<script setup lang="ts">
// The funnel of each channel (F5, A2): queued, sent (accepted by a provider), delivered, the bars to scale against what
// was queued, every loss said in words with the reason the server recorded for it: why SMS reached fewer people is not
// a mystery on this page.
import type { Channel, RunChannelStats } from '@/api'
import { format } from '@/motion'
import { CHANNEL_NAME } from './figures'
import { funnelOf } from './funnel'
import { m } from './messages'

defineProps<{ runs: ReadonlyArray<{ channel: Channel; run: RunChannelStats }> }>()

const width = (n: number): string => `${+n.toFixed(2)}%`
</script>

<template>
  <section class="dp-card" aria-labelledby="rp-funnel-h" data-rp="funnel">
    <div class="dp-card__head">
      <h2 id="rp-funnel-h" class="dp-card__title">{{ m().funnelTitle }}</h2>
      <span class="rp-ids"><span class="dp-tag">F5</span><span class="dp-tag">A2</span></span>
      <span class="dp-card__aside">{{ m().funnelAside }}</span>
    </div>
    <div class="rp-funnel">
      <div v-for="r in runs" :key="r.channel" class="rp-fch" :data-ch="r.channel" :data-rp="`funnel-${r.channel}`">
        <b>{{ CHANNEL_NAME[r.channel] }}</b>
        <template v-for="(s, i) in funnelOf(r.run)" :key="s.key">
          <div class="rp-step" :class="{ 'rp-step--final': i === 2 }" :data-key="s.key" data-rp="funnel-step">
            <span>{{ s.label }}</span>
            <span class="rp-step__bar"><i :style="{ width: width(s.width) }" data-rp="funnel-bar"></i></span>
            <span class="rp-step__v" data-rp="funnel-n">{{ format(s.n) }}</span>
            <span v-for="d in s.drops" :key="d.text" class="rp-step__drop" :class="{ 'rp-step__drop--soft': d.soft }" data-rp="funnel-drop">↳ {{ d.text }}</span>
          </div>
        </template>
      </div>
    </div>
  </section>
</template>
