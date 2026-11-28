<script setup lang="ts">
// Review and edit (FE5, the approved app-review.html): the marketer reads each message as a real
// recipient will get it, edits it, and sees the server's verdict on every edit before approval. Every
// counter is the server's (`POST .../check`, debounced, the latest asked wins); the screen counts only
// the person on screen, at once, while typing, and the server's numbers replace what it guessed. Saving
// is the marketer's own press (a versioned PATCH), and nothing is queued until the signature.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import ScheduledBanner from '@/components/ScheduledBanner.vue'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpField from '@/components/ds/DpField.vue'
import DpMail from '@/components/ds/DpMail.vue'
import DpPhone from '@/components/ds/DpPhone.vue'
import DpSegmented from '@/components/ds/DpSegmented.vue'
import { useToast } from '@/components/ds/useToast'
import { useAppStore } from '@/stores/app'
import { useDraftStore, type CopyField } from '@/stores/draft'
import { copyChoice, languageName, uncoveredLine } from '@/utils/language'
import { problemText } from '@/utils/errors'
import { createPoller } from '@/utils/polling'
import { clockMinutes } from '@/utils/time'
import { whoOf } from './compose/voice'
import ChecksBar from './review/ChecksBar.vue'
import { warningTitle } from './compose/proposal'
import { checkItems, SMS_LIMIT, SUBJECT_LIMIT, verdictOf } from './review/checks'
import CopyEditor from './review/CopyEditor.vue'
import DiffView from './review/DiffView.vue'
import { langOf } from './review/highlight'
import AltSection from './review/AltSection.vue'
import LimitCount from './review/LimitCount.vue'
import { m as t } from './review/messages'
import RuleCard from './review/RuleCard.vue'
import { issueText, ruleWords, warningText } from './review/serverText'
import './review/review.css'

const route = useRoute()
const router = useRouter()
const store = useDraftStore()
const app = useAppStore()
const toast = useToast()

const who = computed(() => whoOf(app.llm?.mode))
onMounted(() => void app.load())

// --- which campaign, and what the link asked for --------------------------------------------------------
// The compose screen sends the marketer here with `?drop=<index>` (take that rule off, to be checked and
// saved here) and `?focus=<field>` (the field a failure names). Both are read once and taken out of the
// address, so a reload or a bookmark does not do them a second time to a draft that has moved on.
const FOCUS: Readonly<Record<string, string>> = {
  sms_body: 'sms-body',
  email_subject: 'email-subject',
  email_body: 'email-body',
  alt_sms_body: 'alt-sms-body',
  alt_email_subject: 'alt-email-subject',
  alt_email_body: 'alt-email-body',
}

async function begin(id: string) {
  const asked = route.query
  const drop = typeof asked.drop === 'string' && /^\d{1,6}$/.test(asked.drop) ? Number(asked.drop) : null
  const focus = typeof asked.focus === 'string' && Object.hasOwn(FOCUS, asked.focus) ? FOCUS[asked.focus] : null
  await store.open(id, { drop })
  if (asked.drop !== undefined || asked.focus !== undefined) await router.replace({ name: 'review', params: { id }, query: {} })
  if (focus && store.loadStatus === 'ready' && !store.redirect) {
    await nextTick()
    document.getElementById(focus)?.focus()
  }
}
watch(() => route.params.id, (id) => void begin(String(id)), { immediate: true })

// A campaign that is no longer a draft belongs to its send or its report.
let leaving = false
watch(
  () => store.redirect,
  (where) => {
    if (!where || !store.campaignId) return
    leaving = true
    void router.replace({ name: where, params: { id: store.campaignId } })
  },
)

// --- Claude holds the draft: look again every few seconds until it lets go ---------------------------------
const lease = createPoller({ intervalMs: 3000, run: () => store.refresh() })
watch(() => store.composing, (on) => (on ? lease.start({ immediate: false }) : lease.stop()), { immediate: true })

// --- unsaved changes ----------------------------------------------------------------------------------
onBeforeRouteLeave(() => {
  if (leaving || !store.dirty) return true
  return window.confirm(t().confirmLeave)
})
function beforeUnload(event: BeforeUnloadEvent) {
  if (!store.dirty) return
  event.preventDefault()
  event.returnValue = ''
}
onMounted(() => window.addEventListener('beforeunload', beforeUnload))
onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', beforeUnload)
  lease.stop()
  store.leave()
})

// --- the person on screen --------------------------------------------------------------------------------
const chosen = ref('0')
const customers = computed(() => (store.sample.status === 'ready' ? (store.sample.data?.customers ?? []) : []))
const person = computed(() => customers.value[Number(chosen.value)] ?? customers.value[0] ?? null)
watch(customers, (list) => {
  if (Number(chosen.value) >= list.length) chosen.value = '0'
})
// A person's language is the server's word, shown beside their name; one with none recorded has no tag.
const choices = computed(() => customers.value.map((c, i) => ({ value: String(i), label: `${c.first_name} ${c.last_initial}.${c.language ? ` · ${c.language.toUpperCase()}` : ''}`, lang: langOf(c.first_name) })))
const vars = computed(() => {
  const out: Record<string, string> = {}
  if (person.value) out.first_name = person.value.first_name
  return out
})

// --- the copy each person is sent (D-024) -----------------------------------------------------------------
// What the server's `domain.CopyFor` decides at send time, applied to the text on screen: the alternate for
// someone who speaks its language when it holds the channel whole, the main copy for everyone else.
const altOn = computed(() => (store.alt.present ? { language: store.alt.language, sms_body: store.alt.sms_body, email_subject: store.alt.email_subject, email_body: store.alt.email_body } : null))
const shown = (channel: 'sms' | 'email') => (copyChoice(person.value?.language ?? null, channel, altOn.value) === 'alt' ? store.alt : store.working)
const smsText = computed(() => shown('sms').sms_body)
const subjectText = computed(() => shown('email').email_subject)
const bodyText = computed(() => shown('email').email_body)
const mainLanguage = computed(() => store.campaign?.language ?? null)
function copyTag(channel: 'sms' | 'email'): { text: string; fallback: boolean } {
  const lang = person.value?.language ?? null
  if (copyChoice(lang, channel, altOn.value) === 'alt') return { text: t().copyOf(languageName(store.alt.language)), fallback: false }
  const main = mainLanguage.value ? t().copyOf(languageName(mainLanguage.value)) : t().mainCopy
  // Someone whose language is known, is not the main copy's, and has no copy of their own is told so; one with no recorded language is not.
  if (person.value && lang && mainLanguage.value && lang !== mainLanguage.value) return { text: t().noCopyFor(main, languageName(lang), person.value.first_name), fallback: true }
  return { text: main, fallback: false }
}
const smsTag = computed(() => copyTag('sms'))
const emailTag = computed(() => copyTag('email'))

// --- the alternate copy's section ------------------------------------------------------------------------
const languageRow = (code: string) => audience.value?.languages?.find((l) => l.language === code) ?? null
const reachOf = (code: string): string | null => {
  const row = languageRow(code)
  if (!row) return null
  const parts = [t().reach.speak(row.total, languageName(code))]
  if (smsOn.value) parts.push(t().reach.sms(row.sms))
  if (emailOn.value) parts.push(t().reach.email(row.email))
  return parts.join(' · ')
}
const altReach = computed(() => reachOf(store.alt.language))
const altIssues = computed(() => store.issues.filter((i) => i.field.startsWith('alt_')))
// The sample person whose language the alternate is in, for its live count; none when the sample has none.
const altPerson = computed(() => customers.value.find((c) => c.language === store.alt.language) ?? null)
const offerLanguage = computed(() => store.addableLanguage)
const personName = (c: { first_name: string; last_initial: string }) => `${c.first_name} ${c.last_initial}.`
const sampleFailed = computed(() => store.sample.status === 'error')
const smsOn = computed(() => store.working.sms_body.trim() !== '')
const emailOn = computed(() => store.working.email_subject.trim() !== '' || store.working.email_body.trim() !== '')
const phoneTime = computed(() => clockMinutes(new Date()))

// --- what the server said ----------------------------------------------------------------------------------
const audience = computed(() => store.check?.audience ?? store.campaign?.audience ?? null)
const checked = computed(() => store.check !== null)
// An answer for older text is stale: shown, marked, and replaced when the new one arrives.
const stale = computed(() => store.check !== null && !store.fresh)
const letters = (channel: 'sms' | 'email') => store.check?.audience?.max_first_name_len[channel] ?? 0
const issuesOf = (field: string) => store.issues.filter((i) => i.field === field).map(issueText)
const ruleIssues = computed(() => store.issues.filter((i) => i.field === 'rule' || i.field.startsWith('rule.')).map(issueText))
const NAMED = ['name', 'sms_body', 'email_subject', 'email_body', 'alt_language', 'alt_sms_body', 'alt_email_subject', 'alt_email_body']
const otherIssues = computed(() => store.issues.filter((i) => !NAMED.includes(i.field) && i.field !== 'rule' && !i.field.startsWith('rule.')).map(issueText))
const worstNote = computed(() => {
  const a = store.check?.audience
  if (!a) return null
  const sms = a.max_first_name_len.sms
  const email = a.max_first_name_len.email
  if (sms === 0 && email === 0) return null
  if (sms > 0 && email > 0 && sms !== email) return t().worstBoth(sms, email)
  return t().worstOne(sms > 0 ? sms : email)
})
const warnings = computed(() => store.check?.warnings ?? [])
const words = computed(() =>
  ruleWords(
    store.conditions.filter((c) => !c.removed).map((c) => c.condition),
    store.check?.rule_description ?? store.campaign?.rule_description ?? '',
  ),
)
const editedField = (field: CopyField) => store.campaign !== null && store.working[field] !== store.campaign[field]
const checking = computed(() => !store.fresh || store.checkState !== 'idle')

const items = computed(() => checkItems(store.check, store.working))
const verdict = computed(() =>
  verdictOf({ composing: store.composing, scheduled: store.scheduled, saving: store.saving, checkState: store.checkState, fresh: store.fresh, check: store.check, incomplete: store.incomplete, dirty: store.dirty }),
)
const failure = computed(() => (store.checkState === 'error' ? problemText(store.checkError) : null))
const canSave = computed(() => store.dirty && !store.saving && !store.locked)

// --- the notice -------------------------------------------------------------------------------------------
interface Notice {
  tone: 'info' | 'warning' | 'error'
  title: string
  text: string
  action?: { label: string; hook: string; run: () => void }
}
// A cancel that did not go through is said by the banner that has the button, not by a second notice.
const cancelError = computed(() => (store.scheduled && store.notice === 'unavailable' ? problemText(store.noticeError) : null))
const notice = computed<Notice | null>(() => {
  if (cancelError.value) return null
  switch (store.notice) {
    case 'conflict':
      return {
        tone: 'warning',
        title: t().notice.conflictTitle,
        text: t().notice.conflictText,
        action: { label: t().notice.reload, hook: 'notice-reload', run: () => void store.reload() },
      }
    case 'composing':
      return { tone: 'info', title: t().notice.composingTitle(who.value), text: t().notice.composingText }
    case 'invalid':
      return { tone: 'error', title: t().notice.invalidTitle, text: t().notice.invalidText }
    case 'unavailable':
      return { tone: 'error', title: t().notice.unavailableTitle, text: t().notice.unavailableText(problemText(store.noticeError)) }
    case 'missing':
      return { tone: 'error', title: t().notice.missingTitle, text: t().notice.missingText }
    default:
      // A draft opened while Claude holds it has no failed press behind it, so the lease itself is the notice.
      return store.composing
        ? { tone: 'info', title: t().notice.composingTitle(who.value), text: t().notice.composingText }
        : null
  }
})

// --- what the buttons do -------------------------------------------------------------------------------------
async function save() {
  await store.save()
}
function reset() {
  store.resetToProposal()
  toast.show(t().resetToast(who.value), { tone: 'info', timeout: 3200 })
}
const consentOff = (channel: 'sms' | 'email') => {
  const p = person.value
  if (!p || (channel === 'sms' ? p.sms_consent : p.email_consent)) return null
  const other = channel === 'sms' ? p.email_consent : p.sms_consent
  return t().consentOff(personName(p), channel, other)
}
</script>

<template>
  <div class="rv-head">
    <div class="rv-head__lead">
      <p class="dp-eyebrow"><span :lang="langOf(store.working.name)">{{ store.working.name }}</span> · {{ t().draftTag }}<template v-if="audience"> · {{ t().people(audience.total) }}</template></p>
      <h1 class="dp-pagehead__title">{{ t().title }}</h1>
      <p class="dp-pagehead__sub">{{ t().sub }}</p>
      <DpField
        id="campaign-name"
        data-rv="name"
        :label="t().campaignName"
        :model-value="store.working.name"
        :error="issuesOf('name').join(' ')"
        :disabled="store.locked || store.loadStatus !== 'ready'"
        @update:model-value="store.edit('name', $event)"
      />
    </div>
    <div class="rv-head__side">
      <ol class="rv-steps" :aria-label="t().steps.label">
        <li class="is-done"><RouterLink :to="{ name: 'compose', params: { id: String(route.params.id) } }">{{ t().steps.draft }}</RouterLink></li>
        <li aria-current="step">{{ t().steps.review }}</li>
        <li>{{ t().steps.approve }}</li>
        <li>{{ t().steps.send }}</li>
      </ol>
      <DpButton size="sm" :to="{ name: 'compose', params: { id: String(route.params.id) } }">{{ t().backToDraft }}</DpButton>
    </div>
  </div>

  <div v-if="store.loadStatus === 'loading'" class="rv-quiet" role="status">{{ t().loading }}</div>

  <DpBanner v-else-if="store.loadStatus === 'error'" class="rv-notice" tone="error" :title="t().loadFailed" role="alert" data-rv="load-error">
    {{ problemText(store.loadError) }}
    <template #actions><DpButton size="sm" data-rv="load-retry" @click="begin(String(route.params.id))">{{ t().tryAgain }}</DpButton></template>
  </DpBanner>

  <template v-else-if="store.loadStatus === 'ready'">
    <ScheduledBanner
      v-if="store.scheduled"
      class="rv-notice"
      :send-at="store.sendAt"
      :busy="store.cancelling"
      :error="cancelError"
      @cancel="store.cancelSchedule()"
    />

    <DpBanner v-if="notice" class="rv-notice" :tone="notice.tone" :title="notice.title" :role="notice.tone === 'error' ? 'alert' : 'status'" data-rv="notice">
      {{ notice.text }}
      <template v-if="notice.action" #actions><DpButton size="sm" :data-rv="notice.action.hook" @click="notice.action.run()">{{ notice.action.label }}</DpButton></template>
      <template v-else-if="store.notice === 'missing'" #actions><DpButton size="sm" :to="{ name: 'campaigns' }">{{ t().notice.campaigns }}</DpButton></template>
    </DpBanner>

    <RuleCard
      :conditions="store.conditions"
      :audience="audience"
      :saved-total="store.campaign?.audience?.total ?? null"
      :words="words"
      :counted="store.fresh"
      :errors="ruleIssues"
      :removable="!store.locked && !store.saving"
      @remove="store.removeCondition($event)"
      @restore="store.restoreCondition($event)"
      @undo="store.restoreAll()"
    />

    <ul v-if="warnings.length > 0" class="rv-notes" data-rv="notes" :aria-label="t().notesLabel">
      <li v-for="w in warnings" :key="w.code"><b>{{ warningTitle(w.code) }}.</b> {{ warningText(w) }}<template v-if="uncoveredLine(w.languages)"> {{ uncoveredLine(w.languages) }}.</template></li>
    </ul>
    <ul v-if="otherIssues.length > 0" class="rv-notes" data-rv="other-issues">
      <li v-for="(m, i) in otherIssues" :key="i" class="dp-error"><span>{{ m }}</span></li>
    </ul>

    <div class="rv-toolbar">
      <template v-if="choices.length > 0">
        <span id="as-h" class="dp-label">{{ t().previewAs }}</span>
        <DpSegmented v-model="chosen" :options="choices" :label="t().previewAs" data-rv="preview-as" />
        <p v-if="worstNote" class="rv-toolbar__note" data-rv="worst-note">{{ worstNote }}</p>
      </template>
      <p v-else-if="sampleFailed" class="rv-toolbar__note" data-rv="sample-error" role="status">
        {{ t().sampleFailed }}
        <DpButton size="sm" data-rv="sample-retry" @click="store.retrySample()">{{ t().tryAgain }}</DpButton>
      </p>
      <p v-else-if="worstNote" class="rv-toolbar__note" data-rv="worst-note">{{ worstNote }}</p>
      <p v-if="store.removed.length > 0 && choices.length > 0" class="rv-sample-note" data-rv="sample-note">{{ t().sampleNote }}</p>
      <DpButton v-if="store.proposal" size="sm" variant="ghost" :disabled="!store.differsFromProposal || store.locked" :tip="t().resetTip" data-rv="reset" @click="reset">
        <i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>{{ t().reset(who) }}
      </DpButton>
    </div>

    <div class="rv-grid">
      <!-- SMS editor -->
      <section class="dp-card rv-ed-card dp-cq" aria-labelledby="sms-h">
        <div class="rv-ed-card__h">
          <h2 id="sms-h" class="dp-card__title">{{ t().smsTitle }}</h2>
          <span v-if="audience" class="dp-card__aside">{{ t().smsConsent(audience.sms) }}</span>
        </div>
        <CopyEditor
          id="sms-body"
          :label="t().smsText"
          hook="sms"
          sms
          :model-value="store.working.sms_body"
          :errors="issuesOf('sms_body')"
          :edited="editedField('sms_body')"
          :checking="checking"
          :disabled="store.locked"
          @update:model-value="store.edit('sms_body', $event)"
        />
        <LimitCount
          kind="sms"
          :text="store.working.sms_body"
          :limit="SMS_LIMIT"
          :person="person"
          :checked="checked"
          :stale="stale"
          :worst="store.check?.worst_case.sms_body"
          :letters="letters('sms')"
          :sms="store.check?.sms ?? null"
          :reach="audience?.sms ?? null"
        />
        <DiffView v-if="store.diffs" field="sms_body" :parts="store.diffs.sms_body" :who="who" :lang="langOf(store.working.sms_body)" />
      </section>

      <!-- SMS preview -->
      <div class="dp-stage rv-stage" :aria-label="t().smsPreview">
        <div class="dp-panel dp-panel--tilt rv-pv">
          <p class="rv-pv__h">
            <span class="dp-eyebrow">{{ t().receivesBefore }}<span :lang="langOf(person?.first_name ?? '')">{{ person?.first_name ?? t().aRecipient }}</span>{{ t().receivesAfter }}</span>
            <span v-if="smsOn" class="dp-tag rv-copytag" :class="{ 'is-fallback': smsTag.fallback }" data-rv="copy-tag-sms">{{ smsTag.text }}</span>
          </p>
          <div v-if="smsOn" class="rv-pv__mail" :class="{ 'is-off': consentOff('sms') !== null }" data-rv="phone-wrap">
            <DpPhone data-rv="phone" :text="smsText" :vars="vars" :tilt="false" :time="phoneTime" :lang="langOf(smsText)" />
            <div v-if="consentOff('sms')" class="rv-off" data-rv="consent-off-sms">
              <span class="dp-state dp-state--skipped">{{ t().noConsent.sms }}</span>
              <p>{{ consentOff('sms') }}</p>
            </div>
          </div>
          <p v-else class="rv-pv__note" data-rv="phone-none">{{ t().noSms }}</p>
        </div>
      </div>

      <!-- Email editor -->
      <section class="dp-card rv-ed-card dp-cq" aria-labelledby="mail-h">
        <div class="rv-ed-card__h">
          <h2 id="mail-h" class="dp-card__title">{{ t().emailTitle }}</h2>
          <span v-if="audience" class="dp-card__aside">{{ t().emailConsent(audience.email) }}</span>
        </div>
        <div class="rv-field-group">
          <CopyEditor
            id="email-subject"
            :label="t().subject"
            hook="subject"
            line
            :rows="1"
            :model-value="store.working.email_subject"
            :errors="issuesOf('email_subject')"
            :edited="editedField('email_subject')"
            :checking="checking"
            :disabled="store.locked"
            @update:model-value="store.edit('email_subject', $event)"
          />
          <LimitCount
            kind="subject"
            :text="store.working.email_subject"
            :limit="SUBJECT_LIMIT"
            :person="person"
            :checked="checked"
            :stale="stale"
            :worst="store.check?.worst_case.email_subject"
            :letters="letters('email')"
            :sms="null"
            :reach="null"
          />
          <DiffView v-if="store.diffs" field="email_subject" :parts="store.diffs.email_subject" :who="who" :lang="langOf(store.working.email_subject)" />
        </div>
        <div class="rv-field-group">
          <CopyEditor
            id="email-body"
            :label="t().body"
            hook="body"
            :rows="5"
            :help="t().bodyHelp"
            :model-value="store.working.email_body"
            :errors="issuesOf('email_body')"
            :edited="editedField('email_body')"
            :checking="checking"
            :disabled="store.locked"
            @update:model-value="store.edit('email_body', $event)"
          />
          <DiffView v-if="store.diffs" field="email_body" :parts="store.diffs.email_body" :who="who" :lang="langOf(store.working.email_body)" />
        </div>
      </section>

      <!-- Email preview -->
      <div class="dp-stage rv-stage" :aria-label="t().emailPreview">
        <div class="dp-panel dp-panel--tilt-r rv-pv rv-pv--mail">
          <p class="rv-pv__h"><span class="dp-eyebrow">{{ t().receivesBefore }}<span :lang="langOf(person?.first_name ?? '')">{{ person?.first_name ?? t().aRecipient }}</span>{{ t().receivesAfter }}</span><span v-if="emailOn" class="dp-tag rv-copytag" :class="{ 'is-fallback': emailTag.fallback }" data-rv="copy-tag-email">{{ emailTag.text }}</span><span class="dp-tag dp-tag--cobalt">{{ t().emailTag }}</span></p>
          <div v-if="emailOn" class="rv-pv__mail" :class="{ 'is-off': consentOff('email') !== null }" data-rv="mail-wrap">
            <DpMail
              data-rv="mail"
              :subject="subjectText"
              :body="bodyText"
              :vars="vars"
              :to="person?.email"
              :foot="t().mailFoot"
              :tilt="false"
              :lang="langOf(bodyText)"
            />
            <div v-if="consentOff('email')" class="rv-off" data-rv="consent-off">
              <span class="dp-state dp-state--skipped">{{ t().noConsent.email }}</span>
              <p>{{ consentOff('email') }}</p>
            </div>
          </div>
          <p v-else class="rv-pv__note" data-rv="mail-none">{{ t().noEmail }}</p>
        </div>
      </div>
    </div>

    <AltSection
      v-if="store.alt.present"
      :alt="store.alt"
      :saved="{ sms_body: store.campaign?.alt_copy?.sms_body ?? '', email_subject: store.campaign?.alt_copy?.email_subject ?? '', email_body: store.campaign?.alt_copy?.email_body ?? '' }"
      :reach="altReach"
      :issues="altIssues"
      :checking="checking"
      :checked="checked"
      :stale="stale"
      :person="altPerson"
      :diffs="store.altDiffs"
      :who="who"
      :disabled="store.locked || store.saving"
      :sms-on="smsOn"
      :email-on="emailOn"
      @edit="(field, value) => store.edit(field, value)"
      @remove="store.removeAlt()"
    />
    <div v-else-if="offerLanguage && !store.locked" class="rv-alt--offer" data-rv="alt-offer">
      <p>{{ t().altOffer(reachOf(offerLanguage) ?? '', languageName(offerLanguage)) }}</p>
      <DpButton size="sm" data-rv="alt-add" @click="store.addAlt()">{{ t().altAdd(languageName(offerLanguage)) }}</DpButton>
    </div>

    <ChecksBar
      :items="items"
      :verdict="verdict.text"
      :bad="verdict.bad"
      :campaign-id="String(route.params.id)"
      :version="store.campaign?.version ?? null"
      :dirty="store.dirty"
      :can-save="canSave"
      :saving="store.saving"
      :can-continue="store.canContinue"
      :failure="failure"
      @save="save"
      @retry="store.retryCheck()"
    />
  </template>
</template>
