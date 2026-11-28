<script setup lang="ts">
// What the recipient's inbox shows: the email rendered for one sample customer. Addresses are
// shown masked, as everywhere in the app; the body's paragraphs are its lines.
import { computed } from 'vue'
import { m } from './messages'
import RenderedText from './RenderedText.vue'

const props = withDefaults(
  defineProps<{
    subject: string
    body: string
    vars?: Readonly<Record<string, string>>
    from?: string
    /** Masked sender address. */
    fromAddress?: string
    /** Masked recipient address. */
    to?: string
    foot?: string
    lang?: string
    tilt?: boolean
  }>(),
  { from: 'DEMOSHOP', tilt: true },
)

const paragraphs = computed(() => props.body.split(/\n+/).filter((p) => p.trim() !== ''))
</script>

<template>
  <div class="dp-mail" :class="{ 'dp-panel--tilt-r': tilt }">
    <div class="dp-mail__bar"><span class="dp-mail__dots" aria-hidden="true"><i></i><i></i><i></i></span><span>{{ m().mail.inbox }}</span></div>
    <div class="dp-mail__meta">
      <p class="dp-mail__subject" :lang="lang"><RenderedText :template="subject" :vars="vars" /></p>
      <p class="dp-mail__from">
        <span class="dp-avatar dp-avatar--sm" aria-hidden="true">{{ from.slice(0, 1) }}</span><b>{{ from }}</b>
        <span v-if="fromAddress" class="dp-mask">{{ fromAddress }}</span>
        <template v-if="to"><span>{{ m().mail.to }}</span><span class="dp-mask">{{ to }}</span></template>
      </p>
    </div>
    <div class="dp-mail__body" :lang="lang">
      <p v-for="(p, i) in paragraphs" :key="i"><RenderedText :template="p" :vars="vars" /></p>
    </div>
    <p class="dp-mail__foot">{{ foot ?? m().mail.foot }}</p>
  </div>
</template>
