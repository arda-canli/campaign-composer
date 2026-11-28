<script setup lang="ts">
// "Five stations, one direction": the flow in words, then the architecture strip. Static.
import { EXAMPLE } from './example'
import { m } from './messages'

// The model the demo is configured with (rules §7); shown as the mock shows it.
const MODEL = 'claude-opus-5-5'
</script>

<template>
  <section id="how" class="lp-sec" aria-labelledby="h-how">
    <header class="lp-sec__head">
      <p class="dp-eyebrow">{{ m().how.eyebrow }}</p>
      <h2 id="h-how" class="lp-h2">{{ m().how.title }}</h2>
      <p>{{ m().how.lede }}</p>
    </header>
    <ol class="lp-flow">
      <li class="lp-flow__step"><span class="lp-flow__no">01</span><h3 class="lp-flow__name">{{ m().how.brief }}</h3><p>{{ m().how.briefBody }}</p><p class="lp-flow__voice dp-voice-text" lang="tr">“…%30 indirim hatırlatması gönder.”</p></li>
      <li class="lp-flow__step"><span class="lp-flow__no">02</span><h3 class="lp-flow__name">{{ m().how.claude }}</h3><p>{{ m().how.claudeBody }}</p><span class="dp-llm"><i class="dp-ico dp-ico--spark" aria-hidden="true"></i>{{ MODEL }}</span></li>
      <li class="lp-flow__step lp-flow__step--human"><span class="lp-flow__no">03</span><h3 class="lp-flow__name">{{ m().how.you }}</h3><p>{{ m().how.youBody }}</p><span class="dp-tag dp-tag--signal">{{ m().how.human }}</span></li>
      <li class="lp-flow__step"><span class="lp-flow__no">04</span><h3 class="lp-flow__name">{{ m().how.queue }}</h3><p>{{ m().how.queueBody(EXAMPLE.rate) }}</p><span class="dp-tag">{{ m().how.queueTag }}</span></li>
      <li class="lp-flow__step"><span class="lp-flow__no">05</span><h3 class="lp-flow__name">{{ m().how.providers }}</h3><p>{{ m().how.providersBody }}</p><span class="dp-tag dp-tag--cobalt">{{ m().how.providersTag }}</span></li>
    </ol>

    <div class="lp-arch dp-stage" role="group" :aria-label="m().how.archLabel">
      <div class="lp-arch__row">
        <div class="lp-arch__grp dp-glass">
          <p class="lp-arch__lab">{{ m().how.draft }}</p>
          <ul class="lp-arch__nodes">
            <li class="lp-node"><b>web</b><span>{{ m().how.web }}</span></li>
            <li class="lp-node"><b>api</b><span>{{ m().how.api }}</span></li>
            <li class="lp-node lp-node--ai"><b>Claude</b><span>{{ m().how.claudeNode }}</span></li>
            <li class="lp-node"><b>crm</b><span>{{ m().how.crm }}</span></li>
          </ul>
        </div>
        <i class="dp-ico dp-ico--arrow dp-ico--lg lp-arch__arrow" aria-hidden="true"></i>
        <div class="lp-arch__grp dp-glass">
          <p class="lp-arch__lab">{{ m().how.queue }}</p>
          <ul class="lp-arch__nodes">
            <li class="lp-node"><b>postgres</b><span>{{ m().how.pg }}</span></li>
            <li class="lp-node"><b>worker</b><span>{{ m().how.worker(EXAMPLE.rate) }}</span></li>
          </ul>
        </div>
        <i class="dp-ico dp-ico--arrow dp-ico--lg lp-arch__arrow" aria-hidden="true"></i>
        <div class="lp-arch__grp dp-glass">
          <p class="lp-arch__lab">{{ m().how.send }}</p>
          <ul class="lp-arch__nodes">
            <li class="lp-node"><b>sms-service</b><span>{{ m().how.twilio }}</span><span class="dp-health dp-health--mock">{{ m().how.mode }}<b>mock</b></span></li>
            <li class="lp-node"><b>email-service</b><span>{{ m().how.resend }}</span><span class="dp-health dp-health--mock">{{ m().how.mode }}<b>mock</b></span></li>
          </ul>
        </div>
      </div>
      <p class="lp-arch__back"><i class="dp-ico dp-ico--arrow" aria-hidden="true"></i><span><b>{{ m().how.backA }}</b>{{ m().how.backB }}</span></p>
      <p class="lp-arch__foot"><span class="dp-env"><b>DEMO</b>{{ m().how.demo }}</span><span>{{ m().how.noShare }}</span></p>
    </div>
  </section>
</template>
