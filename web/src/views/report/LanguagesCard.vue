<script setup lang="ts">
// The messages of each channel by the language of the person they went to (D-024): the server's split, which adds
// up to the channel's total. A language the copy covered got its own copy; the rest got the main copy.
import type { Channel, RunChannelStats } from '@/api'
import { CHANNEL_NAME } from './figures'
import { m } from './messages'
import { languageRowsOf } from './people'

defineProps<{ runs: ReadonlyArray<{ channel: Channel; run: RunChannelStats }> }>()
</script>

<template>
  <section class="dp-card" aria-labelledby="rp-lang-h" data-rp="languages">
    <div class="dp-card__head">
      <h2 id="rp-lang-h" class="dp-card__title">{{ m().languagesTitle }}</h2>
      <span class="dp-card__aside">{{ m().languagesAside }}</span>
    </div>
    <div class="rp-langs">
      <div v-for="r in runs.filter((x) => x.run.languages.length > 0)" :key="r.channel" class="rp-langs__ch" :data-rp="`languages-${r.channel}`">
        <b>{{ CHANNEL_NAME[r.channel] }}</b>
        <ul>
          <li v-for="l in languageRowsOf(r.run)" :key="l.key" data-rp="language-row">
            <span class="rp-langs__name">{{ l.name }}</span> {{ l.messages }} · {{ l.sent }} · {{ l.delivered }}<template v-for="x in l.lost" :key="x"> · {{ x }}</template>
          </li>
        </ul>
      </div>
    </div>
  </section>
</template>
