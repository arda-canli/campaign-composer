<script setup lang="ts">
// What the recipient's phone shows: the SMS rendered for one sample customer. The encoding and
// parts line counts the text as shown, as the server will.
import { computed } from 'vue'
import { counterGSM } from '@/motion'
import { m } from './messages'
import RenderedText from './RenderedText.vue'
import { renderTemplate } from './template'

const props = withDefaults(
  defineProps<{
    /** The SMS template, with {{variables}}. */
    text: string
    /** Values for the sample customer. */
    vars?: Readonly<Record<string, string>>
    sender?: string
    time?: string
    lang?: string
    /** Leans back like a screen on a desk, as in the gallery; flat when false. */
    tilt?: boolean
  }>(),
  { sender: 'DEMOSHOP', time: '14:02', tilt: true },
)

const info = computed(() => counterGSM(renderTemplate(props.text, props.vars)))
const meta = computed(() => m().phone.parts(info.value.encoding, info.value.parts))
</script>

<template>
  <div class="dp-phone" :class="{ 'dp-phone--tilt': tilt }">
    <div class="dp-phone__screen">
      <div class="dp-phone__status"><span>{{ time }}</span><span class="dp-phone__notch" aria-hidden="true"></span><span>5G</span></div>
      <div class="dp-phone__head">
        <span class="dp-avatar" aria-hidden="true">{{ sender.slice(0, 1) }}</span><b>{{ sender }}</b><small>{{ m().phone.head }}</small>
      </div>
      <div class="dp-phone__thread">
        <p class="dp-phone__day">{{ m().phone.day(time) }}</p>
        <p class="dp-bubble" :lang="lang"><RenderedText :template="text" :vars="vars" /></p>
        <p class="dp-phone__meta">{{ meta }}</p>
      </div>
      <div class="dp-phone__bar" aria-hidden="true">{{ m().phone.bar }}</div>
    </div>
  </div>
</template>
