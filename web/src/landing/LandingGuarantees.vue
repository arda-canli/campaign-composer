<script setup lang="ts">
// "Reliability lives in the backend, not in the prompt": the five rules that hold for every
// campaign, one ruled row each, with a small picture of the rule at work. Static; the circled zero
// is drawn when it comes into view.
import { onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { DpCircledZero } from '@/components/ds'
import { format } from '@/motion'
import { EXAMPLE } from './example'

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
      <p class="dp-eyebrow">Guarantees</p>
      <h2 id="h-g" class="lp-h2">Reliability lives in the backend, not in the prompt.</h2>
      <p>Five rules hold for every campaign, at any size. Each one is enforced in Go, where a test can hold it to account.</p>
    </header>
    <ol class="lp-g">
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--signal">S1 · pacing</span><h3 class="lp-g__title">At most {{ EXAMPLE.rate }} messages a second, per channel.</h3></div>
        <p class="lp-g__body">A rate limiter in the send path meters SMS and email separately. {{ n(a.sms) }} SMS take about {{ smsSeconds }} seconds however fast the queue fills, and the limit is configuration, not a hope.</p>
        <figure class="lp-art">
          <svg class="lp-spark" viewBox="0 0 260 92" role="img" :aria-label="`SMS send rate over 13 seconds: flat at the ${EXAMPLE.rate} per second limit, zero for one second after the 429, then flat again until done.`">
            <line class="lp-spark__limit" x1="0" y1="20" x2="260" y2="20" />
            <text x="0" y="13">limit {{ EXAMPLE.rate }}/s</text>
            <line class="lp-spark__base" x1="0" y1="74" x2="260" y2="74" />
            <path class="lp-spark__line" d="M2 74 L8 20 L100 20 L102 72 L120 72 L122 20 L238 20 L242 74" />
            <text class="lp-spark__alarm" x="104" y="64">429</text>
            <text x="0" y="88">{{ EXAMPLE.run.startedAt }}</text>
            <text x="260" y="88" text-anchor="end">{{ EXAMPLE.run.endedAt }}</text>
          </svg>
          <figcaption class="lp-art__note">SMS rate during the example run. The dip is the 429.</figcaption>
        </figure>
      </li>
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--signal">S2 · once per person</span><h3 class="lp-g__title">One message per person, per channel. Even across retries.</h3></div>
        <p class="lp-g__body">Every send carries an idempotency key built from the campaign, the recipient and the channel. A retry reuses it, and a repeated key gets the original <span class="dp-mono">202</span> back with nothing sent again.</p>
        <div class="lp-art">
          <div class="dp-row"><span class="dp-ticket dp-ticket--sms dp-ticket--retry"><b>#0417</b><i>503 ↻ 1/5</i></span><i class="dp-ico dp-ico--arrow" aria-hidden="true"></i><span class="dp-ticket dp-ticket--sms dp-ticket--delivered"><b>#0417</b><i>202 · 2/5</i></span></div>
          <code class="lp-key">Idempotency-Key: uuid5(campaign · recipient · channel)</code>
          <p ref="dup" class="lp-dupline">Duplicates <span class="lp-dup"><DpCircledZero :value="EXAMPLE.tally.duplicates" :play="circled" size="md" /></span></p>
        </div>
      </li>
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--alarm">429 · channel pause</span><h3 class="lp-g__title">A 429 pauses the whole channel.</h3></div>
        <p class="lp-g__body">When a provider answers 429, every worker on that channel waits out Retry-After, then the channel resumes where it stopped. 5xx and timeouts retry with backoff and jitter; a 422 fails at once.</p>
        <div class="lp-art">
          <div class="dp-conveyor__track lp-jam"><span class="dp-conveyor__gate" aria-hidden="true"></span><span class="dp-ticket dp-ticket--sms dp-ticket--held"><b>#0501</b><i>429 · hold</i></span><p class="dp-conveyor__jam">PAUSED · Retry-After {{ EXAMPLE.run.pauseFor }}s</p></div>
          <ol class="dp-log" aria-label="Example events">
            <li class="dp-log__item dp-log__item--ok"><time>{{ EXAMPLE.run.log[0]!.at }}</time><span>{{ EXAMPLE.run.log[0]!.text }}</span></li>
            <li class="dp-log__item dp-log__item--err"><time>{{ EXAMPLE.run.log[1]!.at }}</time><span>sms · 429 · channel paused {{ EXAMPLE.run.pauseFor }} s</span></li>
          </ol>
        </div>
      </li>
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--cobalt">A2 · consent at send</span><h3 class="lp-g__title">Consent is checked again at send time.</h3></div>
        <p class="lp-g__body">Consent filters the audience when it is built, and the worker checks it again, in batches, right before the provider call. Withdrawn after approval means skipped, not sent.</p>
        <div class="lp-art">
          <ul class="lp-states">
            <li><span class="dp-state dp-state--delivered">delivered</span><span>consent present at send</span></li>
            <li><span class="dp-state dp-state--skipped">skipped</span><span>consent withdrawn after approval</span></li>
          </ul>
          <p class="lp-art__note">Say 3 people withdrew SMS consent after approval: those 3 SMS are skipped. Not sent, not retried.</p>
        </div>
      </li>
      <li class="lp-g__row">
        <div class="lp-g__id"><span class="dp-tag dp-tag--leaf">A1 · no SQL from Claude</span><h3 class="lp-g__title">Claude's rule never runs as SQL.</h3></div>
        <p class="lp-g__body">Claude proposes the audience in a small, allow-listed rule format. Go checks every field and value, normalises what it safely can, rejects the rest, and compiles the rule to parameterised SQL itself.</p>
        <div class="lp-art">
          <div class="dp-row lp-fix"><span class="dp-chip dp-chip--invalid dp-chip--flat"><span class="dp-chip__text">city = Istanbull</span></span><i class="dp-ico dp-ico--arrow" aria-hidden="true"></i><span class="dp-chip dp-chip--flat"><span class="dp-chip__text" lang="tr">city = İstanbul</span></span></div>
          <!-- A <pre>, so the two lines of SQL keep their line break and their spaces (a template would fold them). -->
          <pre class="lp-codewrap"><code class="dp-code"><span class="k">WHERE</span> city = $1   <span class="n">-- $1 = 'İstanbul'</span>
  <span class="k">AND</span> consent_sms <span class="k">OR</span> consent_email</code></pre>
        </div>
      </li>
    </ol>
  </section>
</template>
