<script setup lang="ts">
// The messages (F2): each field on its own receipt tape, printed as the model writes it. The
// counters under them are the backend's, measured for the longest first name of the audience; the
// screen draws the tapes and reads the numbers, and counts nothing itself.
import { computed } from 'vue'
import DpTape from '@/components/ds/DpTape.vue'
import { segments } from '@/components/ds/template'
import type { ProposalView } from './proposal'
import { SMS_LIMIT, SUBJECT_LIMIT } from './proposal'
import { format } from '@/motion'
import { languageName } from '@/utils/language'
import { m } from './messages'
import type { Tapes } from './tapes'
import { whoName, type Who } from './voice'

const props = defineProps<{
  tapes: Tapes
  view: ProposalView | null
  /** The first person of the sample: what the variables stand for. */
  sampleName: string | null
  /** The first person of the sample who speaks the alternate's language: what the variables of that copy stand for. */
  altSampleName: string | null
  /** The audience's split by language, as the server counted it; null is unknown. */
  languages: readonly { language: string; total: number }[] | null
  /** The language of the main copy; null is unknown. */
  mainLanguage: string | null
  who: Who
  /** "Repaired once": the drafts the validator turned down before this one passed, with why. */
  repaired: { phrase: string; why: string[] } | null
}>()

const vars = computed(() => {
  const out: Record<string, string> = {}
  if (props.sampleName) out.first_name = props.sampleName
  return out
})
const lang = computed(() => props.view?.language ?? undefined)
const altVars = computed(() => {
  const out: Record<string, string> = {}
  if (props.altSampleName) out.first_name = props.altSampleName
  return out
})
const altShown = computed(() => [props.tapes.altSms.text, props.tapes.altSubject.text, props.tapes.altBody.text].some((t) => t !== ''))
const altRejected = computed(() => props.tapes.altSms.rejected || props.tapes.altSubject.rejected || props.tapes.altBody.rejected)
const mainHead = computed(() => (props.mainLanguage ? m().msg.mainCopyOf(languageName(props.mainLanguage)) : m().msg.mainCopy))
// While the copy is being written the stream does not say which language it is in; the head says so rather than guess.
const altHead = computed(() => {
  const code = props.tapes.altLanguage
  if (!code) return m().msg.secondLanguage
  const row = props.languages?.find((l) => l.language === code)
  return row ? m().msg.forPeople(languageName(code), format(row.total), row.total) : languageName(code)
})
const smsOn = computed(() => props.tapes.channels === null || props.tapes.channels.includes('sms'))
const emailOn = computed(() => props.tapes.channels === null || props.tapes.channels.includes('email'))
const forWhom = computed(() => props.sampleName ?? m().msg.sampleCustomer)
const byline = computed(() => (props.view?.source === 'saved' ? m().msg.saved : m().msg.streamed(whoName(props.who))))

const smsWorst = computed(() => props.view?.worstCase.sms_body)
const subjectWorst = computed(() => props.view?.worstCase.email_subject)
const encoding = computed(() => {
  const sms = props.view?.sms
  if (!sms) return null
  const letters = sms.nonGsm.length > 0 ? ` (${sms.nonGsm.join(' ')})` : ''
  return m().msg.encodingValue(sms.encoding, letters, sms.parts)
})
// The variables the copy uses, from the copy that is on the tapes: the allow-list is the server's too (C2), this only names them.
const used = computed(() => {
  const names = new Set<string>()
  for (const t of [props.tapes.sms.text, props.tapes.subject.text, props.tapes.body.text]) for (const s of segments(t)) if (s.kind === 'var') names.add(`{{${s.name}}}`)
  return [...names]
})
</script>

<template>
  <section class="dp-card dp-cq" aria-labelledby="copy-h">
    <div class="cp-card-h">
      <h2 id="copy-h" class="dp-card__title">{{ m().msg.title }}</h2>
      <span class="dp-card__aside" data-cp="messages-for">{{ byline }} · {{ m().msg.forWhom(forWhom) }}</span>
    </div>

    <div v-if="repaired" class="cp-repair" data-cp="repaired">
      <b>{{ repaired.phrase }}</b><span>{{ m().msg.repaired }}</span>
      <ul>
        <li v-for="(w, i) in repaired.why" :key="i">{{ w }}</li>
      </ul>
    </div>

    <p v-if="altShown" class="cp-lang-h" data-cp="main-lang">{{ mainHead }}</p>
    <div class="cp-tapes">
      <div class="cp-tape">
        <template v-if="smsOn">
          <div class="cp-tape__paper" :class="{ 'is-rejected': tapes.sms.rejected }" data-cp="tape-sms" :data-rejected="tapes.sms.rejected ? 'true' : undefined">
            <DpTape :text="tapes.sms.text" :final="tapes.sms.final" :head="m().msg.smsHead(tapes.label)" channel="sms" :vars="vars" :lang="lang" />
            <span v-if="tapes.sms.rejected" class="cp-mark" aria-hidden="true">{{ m().msg.rejected }}</span>
          </div>
          <dl class="cp-tape__meta" data-cp="sms-meta">
            <div>
              <dt>{{ m().msg.worstCase }}</dt>
              <dd v-if="smsWorst !== undefined" :class="{ 'is-bad': smsWorst > SMS_LIMIT }">{{ m().msg.worst(smsWorst, SMS_LIMIT, view?.count.longestName.sms) }}</dd>
              <dd v-else>{{ m().msg.later }}</dd>
            </div>
            <div v-if="encoding">
              <dt>{{ m().msg.encoding }}</dt>
              <dd>{{ encoding }}</dd>
            </div>
          </dl>
        </template>
        <p v-else class="cp-tape__off" data-cp="sms-off">{{ m().msg.noSms }}</p>
      </div>

      <div class="cp-tape">
        <template v-if="emailOn">
          <div class="cp-tape__paper" :class="{ 'is-rejected': tapes.subject.rejected || tapes.body.rejected }">
            <div data-cp="tape-subject" :data-rejected="tapes.subject.rejected ? 'true' : undefined">
              <DpTape :text="tapes.subject.text" :final="tapes.subject.final" :head="m().msg.emailHead(tapes.label)" :label="m().msg.subject" :vars="vars" :lang="lang" />
            </div>
            <div data-cp="tape-body" :data-rejected="tapes.body.rejected ? 'true' : undefined">
              <DpTape :text="tapes.body.text" :final="tapes.body.final" :label="m().msg.body" channel="email" :vars="vars" :lang="lang" />
            </div>
          </div>
          <dl class="cp-tape__meta" data-cp="subject-meta">
            <div>
              <dt>{{ m().msg.subjectWorst }}</dt>
              <dd v-if="subjectWorst !== undefined" :class="{ 'is-bad': subjectWorst > SUBJECT_LIMIT }">{{ m().msg.worst(subjectWorst, SUBJECT_LIMIT, view?.count.longestName.email) }}</dd>
              <dd v-else>{{ m().msg.later }}</dd>
            </div>
            <div>
              <dt>{{ m().msg.variables }}</dt>
              <dd>
                <template v-if="used.length > 0"><span v-for="v in used" :key="v" class="dp-var">{{ v }}</span>{{ m().msg.allowListed }}</template>
                <template v-else>{{ m().msg.noneYet }}</template>
              </dd>
            </div>
          </dl>
        </template>
        <p v-else class="cp-tape__off" data-cp="email-off">{{ m().msg.noEmail }}</p>
      </div>
    </div>
    <template v-if="altShown">
      <p class="cp-lang-h" data-cp="alt-lang">{{ altHead }}</p>
      <div class="cp-tapes" data-cp="alt-tapes">
        <div v-if="smsOn" class="cp-tape">
          <div class="cp-tape__paper" :class="{ 'is-rejected': tapes.altSms.rejected }" data-cp="tape-alt-sms" :data-rejected="tapes.altSms.rejected ? 'true' : undefined">
            <DpTape :text="tapes.altSms.text" :final="tapes.altSms.final" :head="m().msg.smsHead(tapes.label)" channel="sms" :vars="altVars" />
            <span v-if="tapes.altSms.rejected" class="cp-mark" aria-hidden="true">{{ m().msg.rejected }}</span>
          </div>
        </div>
        <div v-if="emailOn" class="cp-tape">
          <div class="cp-tape__paper" :class="{ 'is-rejected': tapes.altSubject.rejected || tapes.altBody.rejected }">
            <div data-cp="tape-alt-subject" :data-rejected="tapes.altSubject.rejected ? 'true' : undefined">
              <DpTape :text="tapes.altSubject.text" :final="tapes.altSubject.final" :head="m().msg.emailHead(tapes.label)" :label="m().msg.subject" :vars="altVars" />
            </div>
            <div data-cp="tape-alt-body" :data-rejected="tapes.altBody.rejected ? 'true' : undefined">
              <DpTape :text="tapes.altBody.text" :final="tapes.altBody.final" :label="m().msg.body" channel="email" :vars="altVars" />
            </div>
          </div>
        </div>
      </div>
      <p v-if="altRejected" class="cp-quiet">{{ m().msg.altRejected }}</p>
    </template>
    <p class="cp-stream">{{ m().msg.streamPre }}<code>propose_campaign</code>{{ m().msg.streamPost }}</p>
  </section>
</template>
