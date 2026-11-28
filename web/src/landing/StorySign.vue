<script setup lang="ts">
// Scene 4: Claude drafts, a person decides. The proof sheet lists what goes out, to whom, and how
// long each message is once the names are filled in. When the cue fires the person signs, in one
// smooth stroke (DpSignature), and then the stamp lands and the sheet takes the hit (DpStamp): the
// person's side of the sign-off moves smoothly, the system's moves mechanically. While it happens
// the audience is ringed on the stage, and flashes when the stamp lands; this reports both.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { DpSignature, DpStamp, DpVar } from '@/components/ds'
import { ease } from '@/motion/ease'
import { format } from '@/motion'
import { EXAMPLE } from './example'
import { m } from './messages'
import { stopwatch } from './stopwatch'

const props = defineProps<{ armed: boolean; settled: boolean }>()
const emit = defineEmits<{
  /** The ring around the audience (0 to 1) and the stamp's flash (0 to 1), at every frame of the signing. */
  progress: [ring: number, flash: number]
}>()

const a = EXAMPLE.audience
const c = EXAMPLE.copy
const who = EXAMPLE.marketer
const minute = EXAMPLE.run.approvedAt.slice(0, 5)
const n = (v: number) => format(v)
const seconds = (count: number) => Math.round(count / EXAMPLE.rate)

// The signature takes this long, the stamp lands a beat after it, and the flash then fades over FLASH seconds.
const SIGN_SECONDS = 1.3
const STAMP_DELAY = 0.12
const FLASH = 0.7

type Phase = 'idle' | 'signing' | 'signed'
const phase = ref<Phase>(props.settled ? 'signed' : 'idle')
// Another key is a fresh, unsigned signature and stamp: how the scene is re-armed when the scroll goes back above it.
const key = ref(0)
const sig = useTemplateRef<InstanceType<typeof DpSignature>>('sig')
const stampEl = useTemplateRef<InstanceType<typeof DpStamp>>('stamp')
// Each signing has a number: a signature that finishes in the same moment the scroll goes back above the scene
// (before the fresh, unsigned one is mounted) must not stamp, or approve, a proof that is waiting again.
let generation = 0
let landedAt: number | null = null
let at = 0

const clock = stopwatch(SIGN_SECONDS + STAMP_DELAY + 0.3 + FLASH, (t) => {
  at = t
  const flash = landedAt === null ? 0 : Math.max(0, 1 - (t - landedAt) / FLASH)
  emit('progress', ease.human(Math.min(1, t / SIGN_SECONDS)), flash)
})

async function sign(): Promise<void> {
  const mine = ++generation
  phase.value = 'signing'
  landedAt = null
  clock.start()
  // The signature must be in the DOM, fresh, before it is drawn.
  await nextTick()
  if (!(await sig.value?.play({ duration: SIGN_SECONDS })) || mine !== generation) return
  if (!(await stampEl.value?.play({ delay: STAMP_DELAY })) || mine !== generation) return
  landedAt = at
  phase.value = 'signed'
}

function unsign(): void {
  generation++
  clock.stop()
  phase.value = 'idle'
  landedAt = null
  key.value++
  emit('progress', 0, 0)
}

watch(
  () => props.armed,
  (on) => {
    if (!props.settled) void (on ? sign() : unsign())
  },
)
onMounted(() => {
  if (props.armed && !props.settled) void sign()
})
onBeforeUnmount(() => {
  generation++
  clock.stop()
})

const log = computed(() =>
  phase.value === 'signed'
    ? { time: EXAMPLE.run.approvedAt, text: m().sign.approved(who.name, EXAMPLE.messages), human: true }
    : { time: EXAMPLE.run.proofReadyAt, text: m().sign.proofReady, human: false },
)
</script>

<template>
  <article id="s4" class="lp-scene lp-s4" data-scene="4" aria-labelledby="h-s4" :data-signed="phase === 'idle' ? 'no' : 'yes'">
    <div class="lp-cap lp-s4__cap">
      <p class="dp-eyebrow"><span class="lp-no">04</span>{{ m().sign.eyebrow }}</p>
      <h2 id="h-s4" class="lp-h2">{{ m().sign.title }}</h2>
      <p class="lp-lede">{{ m().sign.lede }}</p>
      <ol class="dp-log lp-s4__log" :aria-label="m().sign.logLabel" aria-live="polite">
        <li class="dp-log__item" :class="{ 'dp-log__item--human': log.human, 'dp-log__item--new': log.human && !settled }"><time>{{ log.time }}</time><span>{{ log.text }}</span></li>
      </ol>
    </div>
    <div class="lp-s4__sheet dp-cq">
      <article class="dp-signoff" :aria-label="m().sign.sheetLabel">
        <header class="dp-signoff__head"><span>{{ m().sign.sheetHead }}<span lang="tr">Sepet hatırlatma · %30</span></span><span>{{ m().exampleLabel }}</span></header>
        <dl class="dp-signoff__rows">
          <div class="dp-signoff__row"><dt>{{ m().sign.audience }}</dt><dd>{{ m().sign.people(n(a.people)) }}<small>{{ m().sign.ruleChecked }}</small></dd><span class="dp-check" role="img" :aria-label="m().sign.checked"></span></div>
          <div class="dp-signoff__row"><dt>{{ m().sign.sms }}</dt><dd>{{ m().sign.recipients(n(a.sms)) }} · {{ c.smsChars }} / 160<small>{{ m().sign.worst(c.smsWorst, c.longestName, c.smsParts) }}</small></dd><span class="dp-check" role="img" :aria-label="m().sign.checked"></span></div>
          <div class="dp-signoff__row"><dt>{{ m().sign.email }}</dt><dd>{{ m().sign.recipients(n(a.email)) }} · {{ m().sign.subjectLine(c.subjectChars) }}</dd><span class="dp-check" role="img" :aria-label="m().sign.checked"></span></div>
          <div class="dp-signoff__row"><dt>{{ m().sign.variables }}</dt><dd><DpVar name="first_name" />{{ m().sign.only }}</dd><span class="dp-check" role="img" :aria-label="m().sign.checked"></span></div>
          <div class="dp-signoff__row"><dt>{{ m().sign.consent }}</dt><dd>{{ m().sign.consentBody }}</dd><span class="dp-check" role="img" :aria-label="m().sign.checked"></span></div>
          <div class="dp-signoff__row"><dt>{{ m().sign.pacing }}</dt><dd>{{ m().sign.pacingSms(n(a.sms), EXAMPLE.rate, seconds(a.sms)) }}<small>{{ m().sign.pacingEmail(n(a.email), EXAMPLE.rate, seconds(a.email)) }}</small></dd><span class="dp-check" role="img" :aria-label="m().sign.checked"></span></div>
        </dl>
        <div class="dp-signoff__foot">
          <div class="dp-signoff__sign">
            <div class="dp-signoff__line"><DpSignature :key="key" ref="sig" /></div>
            <p class="dp-signoff__name">{{ who.name }} · {{ m().marketerRole }} · {{ minute }}</p>
          </div>
          <div class="dp-signoff__slot" :data-label="m().sign.slot">
            <DpStamp :key="key" ref="stamp" :text="m().sign.stamp" :detail="`${who.name} · ${minute}`" :label="m().sign.stampLabel(who.name, minute)" :stamped="settled" />
          </div>
        </div>
      </article>
    </div>
  </article>
</template>
