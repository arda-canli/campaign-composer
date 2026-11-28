<script setup lang="ts">
// The audience (F1, D-018): counted before any copy is written, so its number is real while the
// model is still typing. The plane and the reach are the server's counts; the rule is the
// normalised one the backend validated (A1); the funnel and the sample are read once a rule is
// saved. Taking a rule off is not a save here: it opens the review with that rule dropped.
import { computed, ref } from 'vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpConstellation from '@/components/ds/DpConstellation.vue'
import DpDieSet from '@/components/ds/DpDieSet.vue'
import DpMeter from '@/components/ds/DpMeter.vue'
import { common, locale } from '@/i18n'
import { format } from '@/motion'
import type { Insight } from '@/stores/compose'
import type { AudienceView } from '@/stores/composeRun'
import type { Funnel, Sample } from '@/api'
import FunnelBars from './FunnelBars.vue'
import { splitLine, languageName } from '@/utils/language'
import { describeCondition } from '@/utils/rule'
import { m } from './messages'
import { chipsOf, type ProposalView } from './proposal'
import SampleTable from './SampleTable.vue'
import { whoName, type Who } from './voice'

const props = defineProps<{
  /** The latest count of the run on screen, or of the saved draft. */
  audience: AudienceView | null
  view: ProposalView | null
  /** How many customers the crm has (`/v1/app`), or null before it has been read. */
  population: number | null
  funnel: Insight<Funnel>
  sample: Insight<Sample>
  /** The crm could not be reached: there is no count to show, and no guess in its place. */
  crmDown: boolean
  /** A run is writing: the rule on screen is the previous draft's and cannot be taken apart. */
  streaming: boolean
  /** A run has ended without a count to show. */
  ended: boolean
  who: Who
}>()
const emit = defineEmits<{ drop: [index: number]; 'reload-insights': [] }>()

const chips = computed(() => (props.view ? chipsOf(props.view.rule) : []))
const conditions = computed(() => props.view?.rule.conditions.length ?? 0)
// An answer for another version of the draft is not shown against this one.
const funnelNow = computed(() => (props.funnel.status === 'ready' && props.funnel.version === props.view?.version ? props.funnel.data : null))
const sampleNow = computed(() => (props.sample.status === 'ready' && props.sample.version === props.view?.version ? props.sample.data : null))
// In Turkish a saved rule is worded here from its conditions, as the chips are: the server's description is English.
const words = computed(() => (locale() === 'tr' && props.view ? props.view.rule.conditions.map(describeCondition).join(' · ') : props.view?.description || props.audience?.description || ''))
// The server's own sentence is English: while no rule is saved to describe it from, it is shown as it is, marked as English.
const wordsLang = computed(() => (locale() === 'tr' && !props.view && words.value !== '' ? 'en' : undefined))
const name = computed(() => whoName(props.who))
const json = computed(() => (props.view ? JSON.stringify(props.view.rule, null, 2) : ''))

// --- the line under the chips -------------------------------------------------------------------
const hovered = ref<number | null>(null)
const lock = ref(false)
const without = computed(() => {
  const i = hovered.value
  if (i === null || !funnelNow.value) return null
  return funnelNow.value.without.find((w) => w.index === i)?.total ?? null
})
const message = computed(() => {
  if (without.value !== null) return m().aud.without(format(without.value))
  if (lock.value) return m().aud.locked(name.value)
  return m().aud.lockedDefault
})

function chipIndex(event: Event): number | null {
  const die = (event.target as Element | null)?.closest('.dp-die')
  if (!die?.parentElement) return null
  const i = Array.from(die.parentElement.children).indexOf(die)
  // The consent chip comes last and is not a condition: it has no "without".
  return i >= 0 && i < conditions.value ? i : null
}
function point(event: Event) {
  lock.value = false
  hovered.value = chipIndex(event)
}
const leave = () => (hovered.value = null)

const waitText = computed(() => {
  if (props.crmDown) return m().aud.cantCount
  return props.ended && !props.streaming ? m().aud.nothingCounted : m().aud.counts(name.value)
})
const reachTotal = computed(() => props.audience?.total ?? 0)
// The split by language is the server's count that came with the proposal (or the saved audience): with none, nothing is said.
const languages = computed(() => props.view?.count.languages ?? null)
const splitText = computed(() => splitLine(languages.value))
const smsOn = computed(() => props.view?.channels.includes('sms') ?? true)
const emailOn = computed(() => props.view?.channels.includes('email') ?? true)
const reachOf = (l: { sms: number; email: number }) =>
  [smsOn.value ? m().aud.bySms(format(l.sms)) : '', emailOn.value ? m().aud.byEmail(format(l.email)) : ''].filter(Boolean).join(' · ')
const tipPerson = (index: number) => {
  const c = sampleNow.value?.customers[index]
  return c ? { name: `${c.first_name} ${c.last_initial}.`, where: c.district ?? c.city } : null
}
</script>

<template>
  <section class="dp-card dp-cq" aria-labelledby="aud-h">
    <div class="cp-card-h">
      <h2 id="aud-h" class="dp-card__title">{{ m().aud.title }}</h2>
      <span v-if="population !== null" class="dp-card__aside">{{ m().aud.crm(format(population)) }}</span>
    </div>

    <div v-if="!audience" class="cp-wait" data-cp="audience-wait">
      <span class="cp-wait__dash" aria-hidden="true">– – – –</span>
      <span class="cp-wait__sub">{{ waitText }}</span>
    </div>
    <template v-else>
      <DpConstellation :total="audience.total" :sms="audience.sms" :email="audience.email" :both="audience.both ?? undefined" :population="population">
        <template #tip="{ point: p }">
          <template v-if="tipPerson(p.sample)">{{ tipPerson(p.sample)?.name }} · <span lang="tr">{{ tipPerson(p.sample)?.where }}</span><small>{{ m().aud.tipOf(p.sample + 1, sampleNow?.customers.length) }}</small></template>
          <template v-else>{{ m().aud.tip(p.sample + 1) }}</template>
        </template>
      </DpConstellation>

      <p v-if="words" class="cp-checked__line cp-words" data-cp="rule-words"><span>{{ m().aud.inWords }}<span :lang="wordsLang">{{ words }}</span></span></p>

      <div v-if="view && funnel.status === 'ready' && funnelNow" class="cp-funnel-wrap"><FunnelBars :funnel="funnelNow" :rule="view.rule" /></div>
      <p v-else-if="view && funnel.status === 'error' && funnel.version === view.version" class="cp-quiet" data-cp="funnel-error" role="status">
        {{ m().aud.narrowError }}
        <DpButton size="sm" @click="emit('reload-insights')">{{ m().notice.actions.retry }}</DpButton>
      </p>
      <p v-else-if="view && funnel.status === 'loading'" class="cp-quiet" role="status">{{ m().aud.narrowLoading }}</p>

      <div class="cp-rule" :class="{ 'cp-rule--solo': !view }">
        <div v-if="view">
          <template v-if="view">
            <p id="rule-h" class="dp-eyebrow cp-rule__h">{{ m().aud.ruleHead }}</p>
            <div @mouseover="point" @mouseout="leave" @focusin="point" @focusout="leave">
              <DpDieSet :chips="chips" :label="m().aud.ruleLabel" :removable="!streaming" @remove="emit('drop', $event)" @locked="lock = true" />
            </div>
            <p class="cp-msg" :class="{ 'is-lock': lock && without === null, 'is-without': without !== null }" data-cp="rule-msg" role="status">{{ message }}</p>
          </template>
        </div>
        <div class="cp-split" data-cp="reach">
          <p class="dp-eyebrow">{{ m().aud.reach }}</p>
          <DpMeter :label="common().channel.sms" :value="audience.sms" :total="reachTotal" channel="sms" />
          <DpMeter :label="common().channel.email" :value="audience.email" :total="reachTotal" channel="email" />
          <p class="dp-help">{{ m().aud.consentHelp }}</p>
          <div v-if="splitText" class="cp-langs" data-cp="languages">
            <p class="dp-eyebrow">{{ m().aud.languages }}</p>
            <p class="cp-langs__split" data-cp="language-split">{{ splitText }}</p>
            <ul class="cp-langs__rows">
              <li v-for="l in languages" :key="l.language" data-cp="language-row"><b>{{ languageName(l.language) }}</b> {{ reachOf(l) }}</li>
            </ul>
            <p class="dp-help">{{ m().aud.languagesHelp }}</p>
          </div>
        </div>
      </div>

      <div v-if="view" class="cp-checked">
        <p class="cp-checked__line"><span class="dp-check" aria-hidden="true"></span><span>{{ m().aud.checked(name) }}</span></p>
        <details class="dp-details">
          <summary>{{ m().aud.json }}</summary>
          <div class="cp-code">
            <span class="cp-code__lab">{{ m().aud.jsonNote }}</span>
            <pre class="dp-code" lang="tr">{{ json }}</pre>
          </div>
        </details>
      </div>

      <SampleTable v-if="view && sampleNow" :sample="sampleNow" :total="view.count.total" />
      <p v-else-if="view && sample.status === 'error' && sample.version === view.version" class="cp-quiet" data-cp="sample-error" role="status">{{ m().aud.sampleError }}</p>
    </template>
  </section>
</template>
