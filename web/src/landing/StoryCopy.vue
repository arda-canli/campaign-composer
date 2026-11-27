<script setup lang="ts">
// Scene 3: the copy prints inside its limits. Claude's one structured proposal arrives as two
// receipt tapes (DpTape, replay), each beside the counter its limit is checked by, and four checks
// pass one by one. The counters read run.ts at the same elapsed time the tapes print on, so a
// counter is right at every frame instead of chasing an animation; what the tapes say, and what
// they count, are the example's.
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch, type Ref } from 'vue'
import { DpFlap, DpRoutingSlip, DpTape, DpVar } from '@/components/ds'
import { cancelMotion } from '@/components/ds/motion'
import { renderTemplate } from '@/components/ds/template'
import { counterGSM, type SlipRow } from '@/motion'
import { EXAMPLE } from './example'
import { EMAIL_HEAD, EMAIL_LABEL, EMAIL_PAPER, emailTape, SMS_HEAD, smsTape, tapeAt, type TapePlan } from './run'
import { stopwatch } from './stopwatch'
import type { StoryState } from './story'

const props = defineProps<{ state: StoryState; settled: boolean }>()

const c = EXAMPLE.copy
const vars = { first_name: c.name }
// Seconds a line takes, as the mock's two tapes print them.
const SMS_PER = 0.17
const EMAIL_PER = 0.12

// Which letters make the SMS UCS-2, and how many parts it takes: from the text itself, not typed in.
const sms = counterGSM(renderTemplate(c.sms, vars))
const encoding = `${sms.encoding}${sms.nonGsm.length ? ` (contains ${sms.nonGsm.join(' ')})` : ''} · ${sms.parts} SMS parts`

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

const propose = computed<SlipRow[]>(() => [{ key: 'propose', tool: 'propose_campaign', label: 'Propose campaign', state: props.state.propose, ms: 6100, stamp: 'valid' }])
const checkClass = (i: number) => ({ 'dp-check--pending': i >= props.state.checks })
const checkLabel = (i: number) => (i < props.state.checks ? 'passed' : 'pending')
</script>

<template>
  <article id="s3" class="lp-scene lp-s3" data-scene="3" aria-labelledby="h-s3">
    <div class="lp-cap">
      <p class="dp-eyebrow"><span class="lp-no">03</span>Copy</p>
      <h2 id="h-s3" class="lp-h2">The copy prints inside its limits.</h2>
      <p class="lp-lede lp-lede--opt">Claude returns the SMS and the email as one structured proposal, streamed as it writes. Limits are counted after <DpVar name="first_name" /> becomes a real name, and only known variables pass.</p>
      <DpRoutingSlip class="lp-slip dp-cq" :steps="propose" title="Claude · last tool call" label="Claude's last tool call" />
      <ul class="lp-checks" aria-label="Checks on Claude's output, in Go">
        <li><span class="dp-check" :class="checkClass(0)" role="img" :aria-label="checkLabel(0)"></span><span>JSON matches the campaign schema</span></li>
        <li><span class="dp-check" :class="checkClass(1)" role="img" :aria-label="checkLabel(1)"></span><span>SMS ≤ 160 after personalisation: <b>{{ c.smsChars }}</b>, worst case <b>{{ c.smsWorst }}</b> for {{ c.longestName }}</span></li>
        <li><span class="dp-check" :class="checkClass(2)" role="img" :aria-label="checkLabel(2)"></span><span>Subject ≤ 80 after personalisation: <b>{{ c.subjectChars }}</b></span></li>
        <li><span class="dp-check" :class="checkClass(3)" role="img" :aria-label="checkLabel(3)"></span><span>Only known variables: <DpVar name="first_name" /></span></li>
      </ul>
    </div>
    <div class="lp-panels dp-stage">
      <section ref="smsPanel" class="dp-panel dp-panel--tilt lp-pnl lp-pnl--sms" :class="{ 'is-printed': sPrint.phase.value === 'done' }" :data-printed="sPrint.phase.value === 'blank' ? 'no' : 'yes'" :aria-label="`SMS draft, rendered for ${c.name}`">
        <header class="dp-panel__head">
          <span class="dp-panel__title">SMS</span>
          <span class="dp-panel__aside lp-ctr"><DpFlap :value="smsN" size="md" :pad="3" :duration="SMS_PER" /><span>/ 160</span></span>
        </header>
        <DpTape ref="smsPaper" mode="replay" :text="c.sms" :vars="vars" :head="SMS_HEAD" channel="sms" lang="tr" :line-duration="SMS_PER" />
        <p class="lp-pnl__meta"><span>Rendered for {{ c.name }}</span><span class="lp-enc" :class="{ 'is-pending': sPrint.phase.value !== 'done' }">{{ encoding }}</span></p>
      </section>
      <section ref="emailPanel" class="dp-panel dp-panel--tilt-r lp-pnl lp-pnl--email" :class="{ 'is-printed': ePrint.phase.value === 'done' }" :data-printed="ePrint.phase.value === 'blank' ? 'no' : 'yes'" :aria-label="`Email draft, rendered for ${c.name}`">
        <header class="dp-panel__head">
          <span class="dp-panel__title">Email</span>
          <span class="dp-panel__aside lp-ctr"><span>subject</span><DpFlap :value="subjectN" size="md" :pad="2" :duration="EMAIL_PER" /><span>/ 80</span></span>
        </header>
        <DpTape ref="emailPaper" mode="replay" :text="EMAIL_PAPER" :vars="vars" :head="EMAIL_HEAD" :label="EMAIL_LABEL" channel="email" lang="tr" :line-duration="EMAIL_PER" />
        <p class="lp-pnl__meta"><span>Rendered for {{ c.name }}</span><span>body has no limit</span></p>
      </section>
    </div>
  </article>
</template>
