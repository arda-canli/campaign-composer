<script setup lang="ts">
// Scene 3: the copy prints inside its limits. Claude's one structured proposal arrives as two
// receipt tapes (DpTape, replay), each beside the counter its limit is checked by, and four checks
// pass one by one. The counters read run.ts at the same elapsed time the tapes print on, so a
// counter is right at every frame instead of chasing an animation; what the tapes say, and what
// they count, are the example's.
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch, type Ref } from 'vue'
import { DpFlap, DpRoutingSlip, DpTape } from '@/components/ds'
import { cancelMotion } from '@/components/ds/motion'
import { renderTemplate } from '@/components/ds/template'
import { counterGSM, type SlipRow } from '@/motion'
import { EXAMPLE } from './example'
import { m } from './messages'
import { EMAIL_PAPER, emailHead, emailLabel, emailTape, smsHead, smsTape, tapeAt, type TapePlan } from './run'
import { stopwatch } from './stopwatch'
import './names.css'
import type { StoryState } from './story'

const props = defineProps<{ state: StoryState; settled: boolean }>()

const c = EXAMPLE.copy
const vars = { first_name: c.name }
// Seconds a line takes, as the mock's two tapes print them.
const SMS_PER = 0.17
const EMAIL_PER = 0.12

// Which letters make the SMS UCS-2, and how many parts it takes: from the text itself, not typed in.
const sms = counterGSM(renderTemplate(c.sms, vars))
const encoding = () => m().copy.encoding(sms.encoding, sms.nonGsm.join(' '), sms.parts)

type Phase = 'blank' | 'printing' | 'done'

interface Print {
  plan: TapePlan
  perLine: number
  phase: Ref<Phase>
  seconds: Ref<number>
  watch: ReturnType<typeof stopwatch>
}

function printer(plan: TapePlan, perLine: number): Print {
  const phase = ref<Phase>(props.settled ? 'done' : 'blank')
  const seconds = ref(0)
  // The last line is out at (lines - 1) * perLine; the print is done a moment after.
  const end = (plan.lines.length - 1) * perLine + 0.05
  return {
    plan,
    perLine,
    phase,
    seconds,
    watch: stopwatch(end, (t) => {
      seconds.value = t
      if (t >= end) phase.value = 'done'
    }),
  }
}

const sPrint = printer(smsTape(), SMS_PER)
const ePrint = printer(emailTape(), EMAIL_PER)

const smsTapeEl = useTemplateRef<InstanceType<typeof DpTape>>('smsPaper')
const emailTapeEl = useTemplateRef<InstanceType<typeof DpTape>>('emailPaper')
const smsPanel = useTemplateRef<HTMLElement>('smsPanel')
const emailPanel = useTemplateRef<HTMLElement>('emailPanel')

// The count a tape has reached: nothing before it prints, what it has counted while it does, its whole length once done.
const counted = (p: Print, whole: number) => computed(() => (p.phase.value === 'done' ? whole : p.phase.value === 'blank' ? 0 : tapeAt(p.plan, p.perLine, p.seconds.value).chars))
const smsN = counted(sPrint, c.smsChars)
const subjectN = counted(ePrint, c.subjectChars)

function start(p: Print, tape: typeof smsTapeEl): void {
  p.phase.value = 'printing'
  p.watch.start()
  void tape.value?.play()
}

function reset(p: Print, panel: typeof smsPanel): void {
  p.watch.stop()
  p.phase.value = 'blank'
  p.seconds.value = 0
  // A print still running is stopped, so it cannot go on into a paper that is blank again.
  cancelMotion(panel.value?.querySelector('.dp-receipt__paper'), 'tape')
}

watch(
  () => props.state.printSms,
  (on) => (on ? start(sPrint, smsTapeEl) : reset(sPrint, smsPanel)),
)
watch(
  () => props.state.printEmail,
  (on) => (on ? start(ePrint, emailTapeEl) : reset(ePrint, emailPanel)),
)

// A page opened past this scene's cue prints from the start, at once.
onMounted(() => {
  if (props.settled) return
  if (props.state.printSms) start(sPrint, smsTapeEl)
  if (props.state.printEmail) start(ePrint, emailTapeEl)
})
onBeforeUnmount(() => {
  sPrint.watch.stop()
  ePrint.watch.stop()
})

const propose = computed<SlipRow[]>(() => [{ key: 'propose', tool: 'propose_campaign', label: m().copy.propose, state: props.state.propose, ms: 6100, stamp: m().copy.valid }])
const checkClass = (i: number) => ({ 'dp-check--pending': i >= props.state.checks })
const checkLabel = (i: number) => (i < props.state.checks ? m().copy.passed : m().copy.pending)
</script>

<template>
  <article id="s3" class="lp-scene lp-s3" data-scene="3" aria-labelledby="h-s3">
    <div class="lp-cap">
      <p class="dp-eyebrow"><span class="lp-no">03</span>{{ m().copy.eyebrow }}</p>
      <h2 id="h-s3" class="lp-h2">{{ m().copy.title }}</h2>
      <p class="lp-lede lp-lede--opt">{{ m().copy.lede }}</p>
      <DpRoutingSlip class="lp-slip dp-cq" :steps="propose" :title="m().copy.slipTitle" :label="m().copy.slipLabel" />
      <ul class="lp-checks" :aria-label="m().copy.checksLabel">
        <li><span class="dp-check" :class="checkClass(0)" role="img" :aria-label="checkLabel(0)"></span><span>{{ m().copy.checkJson }}</span></li>
        <li><span class="dp-check" :class="checkClass(1)" role="img" :aria-label="checkLabel(1)"></span><span>{{ m().copy.checkSmsA }}<b>{{ c.smsChars }}</b>{{ m().copy.checkSmsB }}<b>{{ c.smsWorst }}</b>{{ m().copy.checkSmsC }}{{ c.longestName }}</span></li>
        <li><span class="dp-check" :class="checkClass(2)" role="img" :aria-label="checkLabel(2)"></span><span>{{ m().copy.checkSubject }}<b>{{ c.subjectChars }}</b></span></li>
        <li><span class="dp-check" :class="checkClass(3)" role="img" :aria-label="checkLabel(3)"></span><span>{{ m().copy.checkVars }}</span></li>
      </ul>
      <p class="lp-names-note">{{ m().copy.nameNote }}</p>
    </div>
    <div class="lp-panels dp-stage">
      <section ref="smsPanel" class="dp-panel dp-panel--tilt lp-pnl lp-pnl--sms" :class="{ 'is-printed': sPrint.phase.value === 'done' }" :data-printed="sPrint.phase.value === 'blank' ? 'no' : 'yes'" :aria-label="m().copy.smsPanel(c.name)">
        <header class="dp-panel__head">
          <span class="dp-panel__title">{{ m().copy.sms }}</span>
          <span class="dp-panel__aside lp-ctr"><DpFlap :value="smsN" size="md" :pad="3" :duration="SMS_PER" /><span>/ 160</span></span>
        </header>
        <DpTape ref="smsPaper" mode="replay" names :text="c.sms" :vars="vars" :head="smsHead()" channel="sms" lang="tr" :line-duration="SMS_PER" />
        <p class="lp-pnl__meta"><span>{{ m().copy.renderedFor(c.name) }}</span><span class="lp-enc" :class="{ 'is-pending': sPrint.phase.value !== 'done' }">{{ encoding() }}</span></p>
      </section>
      <section ref="emailPanel" class="dp-panel dp-panel--tilt-r lp-pnl lp-pnl--email" :class="{ 'is-printed': ePrint.phase.value === 'done' }" :data-printed="ePrint.phase.value === 'blank' ? 'no' : 'yes'" :aria-label="m().copy.emailPanel(c.name)">
        <header class="dp-panel__head">
          <span class="dp-panel__title">{{ m().copy.email }}</span>
          <span class="dp-panel__aside lp-ctr"><span>{{ m().copy.subject }}</span><DpFlap :value="subjectN" size="md" :pad="2" :duration="EMAIL_PER" /><span>/ 80</span></span>
        </header>
        <DpTape ref="emailPaper" mode="replay" names :text="EMAIL_PAPER" :vars="vars" :head="emailHead()" :label="emailLabel()" channel="email" lang="tr" :line-duration="EMAIL_PER" />
        <p class="lp-pnl__meta"><span>{{ m().copy.renderedFor(c.name) }}</span><span>{{ m().copy.noLimit }}</span></p>
      </section>
    </div>
  </article>
</template>
