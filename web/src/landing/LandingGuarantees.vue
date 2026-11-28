<script setup lang="ts">
// "Reliability lives in the backend, not in the prompt": the five rules that hold for every
// campaign, one ruled row each, with a small picture of the rule at work. Static; the circled zero
// is drawn when it comes into view.
import { onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { DpCircledZero } from '@/components/ds'
import { stateLabel } from '@/i18n'
import { format } from '@/motion'
import { EXAMPLE } from './example'
import { m } from './messages'

const a = EXAMPLE.audience
const n = (v: number) => format(v)
const smsSeconds = Math.round(a.sms / EXAMPLE.rate)

// The ring is drawn when the zero is on screen, not at page load where nobody sees it.
const dup = useTemplateRef<HTMLElement>('dup')
const circled = ref(false)
let io: IntersectionObserver | null = null
onMounted(() => {
  if (typeof IntersectionObserver !== 'function' || !dup.value) {
    circled.value = true
    return
  }
  io = new IntersectionObserver((entries) => {
    if (entries.some((e) => e.isIntersecting)) {
      circled.value = true
      io?.disconnect()
    }
  }, { rootMargin: '0px 0px -15% 0px' })
  io.observe(dup.value)
})
onBeforeUnmount(() => io?.disconnect())
</script>

<template>
  <section id="guarantees" class="lp-sec" aria-labelledby="h-g">
    <header class="lp-sec__head">
      <p class="dp-eyebrow">{{ m().guarantees.eyebrow }}</p>
      <h2 id="h-g" class="lp-h2">{{ m().guarantees.title }}</h2>
      <p>{{ m().guarantees.lede }}</p>
    </header>
    <ol class="lp-g">
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--signal">{{ m().guarantees.s1Tag }}</span><h3 class="lp-g__title">{{ m().guarantees.s1Title(EXAMPLE.rate) }}</h3></div>
        <p class="lp-g__body">{{ m().guarantees.s1Body(n(a.sms), smsSeconds) }}</p>
        <figure class="lp-art">
          <svg class="lp-spark" viewBox="0 0 260 92" role="img" :aria-label="m().guarantees.sparkLabel(EXAMPLE.rate)">
            <line class="lp-spark__limit" x1="0" y1="20" x2="260" y2="20" />
            <text x="0" y="13">{{ m().guarantees.limit(EXAMPLE.rate) }}</text>
            <line class="lp-spark__base" x1="0" y1="74" x2="260" y2="74" />
            <path class="lp-spark__line" d="M2 74 L8 20 L100 20 L102 72 L120 72 L122 20 L238 20 L242 74" />
            <text class="lp-spark__alarm" x="104" y="64">429</text>
            <text x="0" y="88">{{ EXAMPLE.run.startedAt }}</text>
            <text x="260" y="88" text-anchor="end">{{ EXAMPLE.run.endedAt }}</text>
          </svg>
          <figcaption class="lp-art__note">{{ m().guarantees.sparkNote }}</figcaption>
        </figure>
      </li>
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--signal">{{ m().guarantees.s2Tag }}</span><h3 class="lp-g__title">{{ m().guarantees.s2Title }}</h3></div>
        <p class="lp-g__body">{{ m().guarantees.s2BodyA }}<span class="dp-mono">202</span>{{ m().guarantees.s2BodyB }}</p>
        <div class="lp-art">
          <div class="dp-row"><span class="dp-ticket dp-ticket--sms dp-ticket--retry"><b>#0417</b><i>503 ↻ 1/5</i></span><i class="dp-ico dp-ico--arrow" aria-hidden="true"></i><span class="dp-ticket dp-ticket--sms dp-ticket--delivered"><b>#0417</b><i>202 · 2/5</i></span></div>
          <code class="lp-key">Idempotency-Key: uuid5(campaign · recipient · channel)</code>
          <p ref="dup" class="lp-dupline">{{ m().guarantees.duplicates }} <span class="lp-dup"><DpCircledZero :value="EXAMPLE.tally.duplicates" :play="circled" size="md" /></span></p>
        </div>
      </li>
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--alarm">{{ m().guarantees.pauseTag }}</span><h3 class="lp-g__title">{{ m().guarantees.pauseTitle }}</h3></div>
        <p class="lp-g__body">{{ m().guarantees.pauseBody }}</p>
        <div class="lp-art">
          <div class="dp-conveyor__track lp-jam"><span class="dp-conveyor__gate" aria-hidden="true"></span><span class="dp-ticket dp-ticket--sms dp-ticket--held"><b>#0501</b><i>{{ m().guarantees.hold }}</i></span><p class="dp-conveyor__jam">{{ m().guarantees.paused(EXAMPLE.run.pauseFor) }}</p></div>
          <ol class="dp-log" :aria-label="m().guarantees.eventsLabel">
            <li class="dp-log__item dp-log__item--ok"><time>{{ EXAMPLE.run.log[0]!.at }}</time><span>{{ m().log(0) }}</span></li>
            <li class="dp-log__item dp-log__item--err"><time>{{ EXAMPLE.run.log[1]!.at }}</time><span>{{ m().guarantees.pausedLog(EXAMPLE.run.pauseFor) }}</span></li>
          </ol>
        </div>
      </li>
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--cobalt">{{ m().guarantees.a2Tag }}</span><h3 class="lp-g__title">{{ m().guarantees.a2Title }}</h3></div>
        <p class="lp-g__body">{{ m().guarantees.a2Body }}</p>
        <div class="lp-art">
          <ul class="lp-states">
            <li><span class="dp-state dp-state--delivered">{{ stateLabel('message', 'delivered') }}</span><span>{{ m().guarantees.consentPresent }}</span></li>
            <li><span class="dp-state dp-state--skipped">{{ stateLabel('message', 'skipped') }}</span><span>{{ m().guarantees.consentWithdrawn }}</span></li>
          </ul>
          <p class="lp-art__note">{{ m().guarantees.a2Note }}</p>
        </div>
      </li>
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--leaf">{{ m().guarantees.a1Tag }}</span><h3 class="lp-g__title">{{ m().guarantees.a1Title }}</h3></div>
        <p class="lp-g__body">{{ m().guarantees.a1Body }}</p>
        <div class="lp-art">
          <div class="dp-row lp-fix"><span class="dp-chip dp-chip--invalid dp-chip--flat"><span class="dp-chip__text">{{ m().guarantees.wrongChip }}</span></span><i class="dp-ico dp-ico--arrow" aria-hidden="true"></i><span class="dp-chip dp-chip--flat"><span class="dp-chip__text" lang="tr">{{ m().guarantees.rightChip }}</span></span></div>
          <!-- A <pre>, so the two lines of SQL keep their line break and their spaces (a template would fold them). -->
          <pre class="lp-codewrap"><code class="dp-code"><span class="k">WHERE</span> city = $1   <span class="n">-- $1 = 'İstanbul'</span>
  <span class="k">AND</span> consent_sms <span class="k">OR</span> consent_email</code></pre>
        </div>
      </li>
    </ol>
  </section>
</template>
