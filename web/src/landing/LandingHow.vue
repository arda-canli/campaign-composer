<script setup lang="ts">
// "Five stations, one direction": the flow in words, then the architecture strip. Static.
import { EXAMPLE } from './example'

// The model the demo is configured with (rules §7); shown as the mock shows it.
const MODEL = 'claude-opus-5-5'
</script>

<template>
  <section id="how" class="lp-sec" aria-labelledby="h-how">
    <header class="lp-sec__head">
      <p class="dp-eyebrow">How it works</p>
      <h2 id="h-how" class="lp-h2">Five stations, one direction.</h2>
      <p>Claude and the marketer work on a draft. Nothing reaches the queue until a person signs it, and nothing leaves the queue faster than the channel allows.</p>
    </header>
    <ol class="lp-flow">
      <li class="lp-flow__step"><span class="lp-flow__no">01</span><h3 class="lp-flow__name">Brief</h3><p>You write what you want, in your own words.</p><p class="lp-flow__voice dp-voice-text" lang="tr">“…%30 indirim hatırlatması gönder.”</p></li>
      <li class="lp-flow__step"><span class="lp-flow__no">02</span><h3 class="lp-flow__name">Claude</h3><p>Reads the schema, counts, samples, proposes. Output is JSON, checked in Go and repaired at most twice.</p><span class="dp-llm"><i class="dp-ico dp-ico--spark" aria-hidden="true"></i>{{ MODEL }}</span></li>
      <li class="lp-flow__step lp-flow__step--human"><span class="lp-flow__no">03</span><h3 class="lp-flow__name">You</h3><p>Preview for any recipient, edit, sign. Edits pass the same checks as the draft.</p><span class="dp-tag dp-tag--signal">human decision</span></li>
      <li class="lp-flow__step"><span class="lp-flow__no">04</span><h3 class="lp-flow__name">Queue</h3><p>River on Postgres. Messages and jobs land in one transaction; workers pace each channel at {{ EXAMPLE.rate }}/s.</p><span class="dp-tag">retries · backoff · jitter</span></li>
      <li class="lp-flow__step"><span class="lp-flow__no">05</span><h3 class="lp-flow__name">Providers</h3><p>Our sms-service and email-service. Mock in the demo; Twilio and Resend in prod.</p><span class="dp-tag dp-tag--cobalt">signed status callbacks</span></li>
    </ol>

    <div class="lp-arch dp-stage" role="group" aria-label="Architecture strip">
      <div class="lp-arch__row">
        <div class="lp-arch__grp dp-glass">
          <p class="lp-arch__lab">Draft</p>
          <ul class="lp-arch__nodes">
            <li class="lp-node"><b>web</b><span>Vue 3 · the marketer's screens</span></li>
            <li class="lp-node"><b>api</b><span>Go · owns Claude's tool loop</span></li>
            <li class="lp-node lp-node--ai"><b>Claude</b><span>Messages API · tool use, JSON out</span></li>
            <li class="lp-node"><b>crm</b><span>own database · read-only tools</span></li>
          </ul>
        </div>
        <i class="dp-ico dp-ico--arrow dp-ico--lg lp-arch__arrow" aria-hidden="true"></i>
        <div class="lp-arch__grp dp-glass">
          <p class="lp-arch__lab">Queue</p>
          <ul class="lp-arch__nodes">
            <li class="lp-node"><b>postgres</b><span>River jobs, committed with the messages</span></li>
            <li class="lp-node"><b>worker</b><span>{{ EXAMPLE.rate }}/s per channel · consent re-check</span></li>
          </ul>
        </div>
        <i class="dp-ico dp-ico--arrow dp-ico--lg lp-arch__arrow" aria-hidden="true"></i>
        <div class="lp-arch__grp dp-glass">
          <p class="lp-arch__lab">Send</p>
          <ul class="lp-arch__nodes">
            <li class="lp-node"><b>sms-service</b><span>Twilio in prod</span><span class="dp-health dp-health--mock">mode <b>mock</b></span></li>
            <li class="lp-node"><b>email-service</b><span>Resend in prod</span><span class="dp-health dp-health--mock">mode <b>mock</b></span></li>
          </ul>
        </div>
      </div>
      <p class="lp-arch__back"><i class="dp-ico dp-ico--arrow" aria-hidden="true"></i><span><b>Status comes back</b> as signed callbacks: HMAC-checked, each event applied once, states only move forward. The live dashboard reads them.</span></p>
      <p class="lp-arch__foot"><span class="dp-env"><b>DEMO</b>providers mocked · nothing reaches a real person</span><span>No service reads another service's database.</span></p>
    </div>
  </section>
</template>
