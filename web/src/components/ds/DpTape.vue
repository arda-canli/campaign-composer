<script setup lang="ts">
// A message as a receipt tape (F2, D-014). It runs in one of two modes.
//  - stream (the screens): `text` is the whole value so far of a field Claude is writing (the
//    `draft` events), and the tape prints it at its own pace, never ahead of what the server said
//    and never more than ~1.5 s behind it. A text that is not an extension (a repair restarted
//    the field) tears the paper off and starts a new one. `final` finishes the print.
//  - replay (the landing and the gallery): the mock's timed print of a finished text, on
//    motion.tape, line by line with the paper feeding out of the slot. play() runs it again.
// Variables ({{first_name}}) are tokens with a sample value; one that is still being typed is
// plain text until its braces close.
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { common, locale } from '@/i18n'
import { tape, tapeStream, tearOff } from '@/motion'
import { m } from './messages'
import { cancelMotion, useAlive } from './motion'
import RenderedText from './RenderedText.vue'
import { wrapWords } from './template'

const props = withDefaults(
  defineProps<{
    /** The whole value so far (stream), or the finished text (replay). */
    text: string
    /** The field is complete: finish printing, then cut. */
    final?: boolean
    /** Decided at mount. */
    mode?: 'stream' | 'replay'
    /** The paper's head line, e.g. "SMS · draft 1". */
    head?: string
    /** A section label under the head, e.g. "Subject". */
    label?: string
    /** Names the slot the paper comes out of; without it there is no slot. */
    channel?: 'sms' | 'email'
    /** What the variables render to for the sample customer. */
    vars?: Readonly<Record<string, string>>
    lang?: string
    /** Stream: characters a second (default 160). */
    pace?: number
    /** Stream: the longest a character waits to be printed, in ms (default 1500). */
    maxLag?: number
    /** Replay: seconds a line takes (default 0.12). */
    lineDuration?: number
    /** Replay: the characters a row is wrapped at (the mock's 30). */
    cols?: number
    /** Replay: print once when mounted. */
    autoplay?: boolean
    /** Show a known variable's value, marked, instead of its token (the landing: the copy as a person gets it). */
    names?: boolean
  }>(),
  { mode: 'stream', final: false, cols: 30 },
)

// English keeps the channel's code as the slot has always printed it; Turkish names the channel.
const slotName = computed(() => (props.channel && locale() === 'tr' ? common().channel[props.channel] : props.channel))
const emit = defineEmits<{ printed: [] }>()

const paper = useTemplateRef<HTMLElement>('paper')
const scrapEl = useTemplateRef<HTMLElement>('scrapEl')
const alive = useAlive()
let mounted = false

// ---- stream: the printer decides what is on the paper, this only draws it ----
const shown = ref('')
const printing = ref(false)
const scrap = ref<string | null>(null)
const tears = ref(0)

const printer = tapeStream({
  ...(props.pace && { pace: props.pace }),
  ...(props.maxLag && { maxLag: props.maxLag }),
  onShown: (text, info) => {
    shown.value = text
    printing.value = info.printing
  },
  onTear: (torn) => {
    scrap.value = torn
    tears.value++
  },
  // A paper that was already there when this opened was not printed: nothing to announce.
  onDone: () => mounted && emit('printed'),
})
if (props.mode === 'stream') printer.update(props.text, props.final, { instant: true })

watch([() => props.text, () => props.final], ([text, final]) => {
  if (props.mode === 'stream') printer.update(text, final)
})

// After the strip is in the DOM, let it fall, then remove it. A newer tear takes the animation over.
watch(
  tears,
  () => {
    const el = scrapEl.value
    if (!el) return
    void tearOff(el).then((ok) => {
      if (ok && alive()) scrap.value = null
    })
  },
  { flush: 'post' },
)

const rows = computed(() => (props.mode === 'replay' ? wrapWords(props.text, props.cols) : shown.value === '' ? [] : shown.value.split('\n')))
const scrapRows = computed(() => (scrap.value ?? '').split('\n'))
// The bottom edge and the cut line come last: when the field is complete and everything is printed.
const cut = computed(() => props.mode === 'replay' || (props.final && !printing.value))

// ---- replay ----
async function play(): Promise<boolean> {
  if (props.mode !== 'replay') return false
  const ok = await tape(paper.value, props.lineDuration != null ? { lineDuration: props.lineDuration } : {})
  if (ok && alive()) emit('printed')
  return ok
}

onMounted(() => {
  mounted = true
  if (props.mode === 'replay' && props.autoplay) void play()
})
onBeforeUnmount(() => {
  printer.destroy()
  cancelMotion(paper.value, 'tape')
  cancelMotion(scrapEl.value, 'tear')
})

defineExpose({ play })
</script>

<template>
  <div class="dp-receipt-unit app-tape">
    <div class="dp-receipt">
      <div ref="paper" class="dp-receipt__paper" :lang="lang" :aria-busy="printing ? 'true' : undefined">
        <span v-if="head" class="dp-receipt__row dp-receipt__head" :lang="locale()">{{ head }}</span>
        <span v-if="label" class="dp-receipt__row dp-receipt__lab" :lang="locale()">{{ label }}</span>
        <span v-for="(row, i) in rows" :key="i" class="dp-receipt__row"><RenderedText :template="row" :vars="vars" :tokens="!names" :marked="names" /></span>
        <span v-if="cut" class="dp-receipt__row dp-receipt__cut" aria-hidden="true" :lang="locale()">{{ m().tape.cut }}</span>
      </div>
      <!-- The paper a repair tore off: a copy of what was printed, with its cut line, falling away over the new one. -->
      <div v-if="scrap !== null" ref="scrapEl" class="app-tape__scrap" aria-hidden="true">
        <div class="dp-receipt__paper" :lang="lang">
          <span v-if="head" class="dp-receipt__row dp-receipt__head" :lang="locale()">{{ head }}</span>
          <span v-if="label" class="dp-receipt__row dp-receipt__lab" :lang="locale()">{{ label }}</span>
          <span v-for="(row, i) in scrapRows" :key="i" class="dp-receipt__row"><RenderedText :template="row" :vars="vars" :tokens="!names" :marked="names" /></span>
          <span class="dp-receipt__row dp-receipt__cut" :lang="locale()">{{ m().tape.cut }}</span>
        </div>
      </div>
    </div>
    <div v-if="channel" class="dp-slot" :class="{ 'is-printing': printing }" aria-hidden="true"><span>{{ slotName }}</span><i class="dp-slot__led"></i></div>
  </div>
</template>
