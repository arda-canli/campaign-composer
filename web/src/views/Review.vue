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
import { format } from '@/motion'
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
import RuleCard from './review/RuleCard.vue'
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
  return window.confirm('You have changes that are not saved. Leave without saving them?')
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
  if (copyChoice(lang, channel, altOn.value) === 'alt') return { text: `${languageName(store.alt.language)} copy`, fallback: false }
  const main = mainLanguage.value ? `${languageName(mainLanguage.value)} copy` : 'Main copy'
  // Someone whose language is known, is not the main copy's, and has no copy of their own is told so; one with no recorded language is not.
  if (person.value && lang && mainLanguage.value && lang !== mainLanguage.value) return { text: `${main} · no ${languageName(lang)} copy for ${person.value.first_name}`, fallback: true }
  return { text: main, fallback: false }
}
const smsTag = computed(() => copyTag('sms'))
const emailTag = computed(() => copyTag('email'))

// --- the alternate copy's section ------------------------------------------------------------------------
const languageRow = (code: string) => audience.value?.languages?.find((l) => l.language === code) ?? null
const reachOf = (code: string): string | null => {
  const row = languageRow(code)
  if (!row) return null
  const parts = [`${format(row.total)} ${row.total === 1 ? 'person speaks' : 'people speak'} ${languageName(code)}`]
  if (smsOn.value) parts.push(`${format(row.sms)} reached by SMS`)
  if (emailOn.value) parts.push(`${format(row.email)} by email`)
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
const issuesOf = (field: string) => store.issues.filter((i) => i.field === field).map((i) => i.message)
const ruleIssues = computed(() => store.issues.filter((i) => i.field === 'rule' || i.field.startsWith('rule.')).map((i) => i.message))
const NAMED = ['name', 'sms_body', 'email_subject', 'email_body', 'alt_language', 'alt_sms_body', 'alt_email_subject', 'alt_email_body']
const otherIssues = computed(() => store.issues.filter((i) => !NAMED.includes(i.field) && i.field !== 'rule' && !i.field.startsWith('rule.')).map((i) => i.message))
const worstNote = computed(() => {
  const a = store.check?.audience
  if (!a) return null
  const sms = a.max_first_name_len.sms
  const email = a.max_first_name_len.email
  if (sms === 0 && email === 0) return null
  if (sms > 0 && email > 0 && sms !== email) {
    return `The longest first name has ${sms} letters among the SMS recipients and ${email} among the email recipients; each limit is checked against its own.`
  }
  return `The longest first name in this audience has ${sms > 0 ? sms : email} letters; limits are checked against it.`
})
const warnings = computed(() => store.check?.warnings ?? [])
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
        title: 'This draft changed since you opened it',
        text: 'Someone saved a newer version, or it was edited in another tab. Your text is still here: copy anything you want to keep, then reload to continue from the latest version.',
        action: { label: 'Reload', hook: 'notice-reload', run: () => void store.reload() },
      }
    case 'composing':
      return { tone: 'info', title: `${who.value} is drafting this campaign right now`, text: 'Editing is paused until it finishes. This page looks again every few seconds.' }
    case 'invalid':
      return { tone: 'error', title: 'Nothing was saved', text: 'The draft has problems. They are marked on the fields, and your text is still here.' }
    case 'unavailable':
      return { tone: 'error', title: 'The save did not go through', text: `${problemText(store.noticeError)} Your text is still here: press Save changes to try again.` }
    case 'missing':
      return { tone: 'error', title: 'This campaign no longer exists', text: 'It may have been deleted. Go back to the list of campaigns.' }
    default:
      // A draft opened while Claude holds it has no failed press behind it, so the lease itself is the notice.
      return store.composing
        ? { tone: 'info', title: `${who.value} is drafting this campaign right now`, text: 'Editing is paused until it finishes. This page looks again every few seconds.' }
        : null
  }
})

// --- what the buttons do -------------------------------------------------------------------------------------
async function save() {
  await store.save()
}
function reset() {
  store.resetToProposal()
  toast.show(`Back to ${who.value}'s draft. Save changes to keep it.`, { tone: 'info', timeout: 3200 })
}
const consentOff = (channel: 'sms' | 'email') => {
  const p = person.value
  if (!p || (channel === 'sms' ? p.sms_consent : p.email_consent)) return null
  const other = channel === 'sms' ? p.email_consent : p.sms_consent
  const gets = other ? (channel === 'sms' ? 'the email only' : 'the SMS only') : 'nothing from this campaign'
  return `${personName(p)} has not agreed to ${channel === 'sms' ? 'SMS' : 'email'}, so they get ${gets}. The consent filter keeps them out of the ${channel === 'sms' ? 'SMS' : 'email'} send, and consent is checked again right before each message.`
}
</script>

<template>
  <div class="rv-head">
    <div class="rv-head__lead">
      <p class="dp-eyebrow"><span :lang="langOf(store.working.name)">{{ store.working.name }}</span> · draft<template v-if="audience"> · {{ format(audience.total) }} people</template></p>
      <h1 class="dp-pagehead__title">Review and edit</h1>
      <p class="dp-pagehead__sub">What each person will receive, rendered with their own name. Every edit is checked again, after personalisation, before you can approve.</p>
      <DpField
        id="campaign-name"
        data-rv="name"
        label="Campaign name"
        :model-value="store.working.name"
        :error="issuesOf('name').join(' ')"
        :disabled="store.locked || store.loadStatus !== 'ready'"
        @update:model-value="store.edit('name', $event)"
      />
    </div>
    <div class="rv-head__side">
      <ol class="rv-steps" aria-label="Campaign steps">
        <li class="is-done"><RouterLink :to="{ name: 'compose', params: { id: String(route.params.id) } }">1 Draft ✓</RouterLink></li>
        <li aria-current="step">2 Review</li>
        <li>3 Approve</li>
        <li>4 Send</li>
      </ol>
      <DpButton size="sm" :to="{ name: 'compose', params: { id: String(route.params.id) } }">Back to draft</DpButton>
    </div>
  </div>

  <div v-if="store.loadStatus === 'loading'" class="rv-quiet" role="status">Loading the draft…</div>

  <DpBanner v-else-if="store.loadStatus === 'error'" class="rv-notice" tone="error" title="This campaign could not be opened" role="alert" data-rv="load-error">
    {{ problemText(store.loadError) }}
    <template #actions><DpButton size="sm" data-rv="load-retry" @click="begin(String(route.params.id))">Try again</DpButton></template>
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
      <template v-else-if="store.notice === 'missing'" #actions><DpButton size="sm" :to="{ name: 'campaigns' }">Campaigns</DpButton></template>
    </DpBanner>

    <RuleCard
      :conditions="store.conditions"
      :audience="audience"
      :saved-total="store.campaign?.audience?.total ?? null"
      :words="store.check?.rule_description ?? store.campaign?.rule_description ?? ''"
      :counted="store.fresh"
      :errors="ruleIssues"
      :removable="!store.locked && !store.saving"
      @remove="store.removeCondition($event)"
      @restore="store.restoreCondition($event)"
      @undo="store.restoreAll()"
    />

    <ul v-if="warnings.length > 0" class="rv-notes" data-rv="notes" aria-label="Notes from the check">
      <li v-for="w in warnings" :key="w.code"><b>{{ warningTitle(w.code) }}.</b> {{ w.message }}<template v-if="uncoveredLine(w.languages)"> {{ uncoveredLine(w.languages) }}.</template></li>
    </ul>
    <ul v-if="otherIssues.length > 0" class="rv-notes" data-rv="other-issues">
      <li v-for="(m, i) in otherIssues" :key="i" class="dp-error"><span>{{ m }}</span></li>
    </ul>

    <div class="rv-toolbar">
      <template v-if="choices.length > 0">
        <span id="as-h" class="dp-label">Preview as</span>
        <DpSegmented v-model="chosen" :options="choices" label="Preview as" data-rv="preview-as" />
        <p v-if="worstNote" class="rv-toolbar__note" data-rv="worst-note">{{ worstNote }}</p>
      </template>
      <p v-else-if="sampleFailed" class="rv-toolbar__note" data-rv="sample-error" role="status">
        A sample of the audience could not be drawn just now, so the copy is shown with its variables.
        <DpButton size="sm" data-rv="sample-retry" @click="store.retrySample()">Try again</DpButton>
      </p>
      <p v-else-if="worstNote" class="rv-toolbar__note" data-rv="worst-note">{{ worstNote }}</p>
      <p v-if="store.removed.length > 0 && choices.length > 0" class="rv-sample-note" data-rv="sample-note">These people come from the saved rule; save the change to draw them again.</p>
      <DpButton v-if="store.proposal" size="sm" variant="ghost" :disabled="!store.differsFromProposal || store.locked" tip="Already the same as the draft" data-rv="reset" @click="reset">
        <i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Reset to {{ who }}'s draft
      </DpButton>
    </div>

    <div class="rv-grid">
      <!-- SMS editor -->
      <section class="dp-card rv-ed-card dp-cq" aria-labelledby="sms-h">
        <div class="rv-ed-card__h">
          <h2 id="sms-h" class="dp-card__title">SMS</h2>
          <span v-if="audience" class="dp-card__aside">{{ format(audience.sms) }} recipients with SMS consent</span>
        </div>
        <CopyEditor
          id="sms-body"
          label="SMS text"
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
      <div class="dp-stage rv-stage" aria-label="SMS preview">
        <div class="dp-panel dp-panel--tilt rv-pv">
          <p class="rv-pv__h">
            <span class="dp-eyebrow">What <span :lang="langOf(person?.first_name ?? '')">{{ person?.first_name ?? 'a recipient' }}</span> receives</span>
            <span v-if="smsOn" class="dp-tag rv-copytag" :class="{ 'is-fallback': smsTag.fallback }" data-rv="copy-tag-sms">{{ smsTag.text }}</span>
          </p>
          <div v-if="smsOn" class="rv-pv__mail" :class="{ 'is-off': consentOff('sms') !== null }" data-rv="phone-wrap">
            <DpPhone data-rv="phone" :text="smsText" :vars="vars" :tilt="false" :time="phoneTime" :lang="langOf(smsText)" />
            <div v-if="consentOff('sms')" class="rv-off" data-rv="consent-off-sms">
              <span class="dp-state dp-state--skipped">no SMS consent</span>
              <p>{{ consentOff('sms') }}</p>
            </div>
          </div>
          <p v-else class="rv-pv__note" data-rv="phone-none">No SMS in this campaign. Write one in the editor to preview it.</p>
        </div>
      </div>

      <!-- Email editor -->
      <section class="dp-card rv-ed-card dp-cq" aria-labelledby="mail-h">
        <div class="rv-ed-card__h">
          <h2 id="mail-h" class="dp-card__title">Email</h2>
          <span v-if="audience" class="dp-card__aside">{{ format(audience.email) }} recipients with email consent</span>
        </div>
        <div class="rv-field-group">
          <CopyEditor
            id="email-subject"
            label="Subject"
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
            label="Body"
            hook="body"
            :rows="5"
            help="Variables are checked as you type. Insert"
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
      <div class="dp-stage rv-stage" aria-label="Email preview">
        <div class="dp-panel dp-panel--tilt-r rv-pv rv-pv--mail">
          <p class="rv-pv__h"><span class="dp-eyebrow">What <span :lang="langOf(person?.first_name ?? '')">{{ person?.first_name ?? 'a recipient' }}</span> receives</span><span v-if="emailOn" class="dp-tag rv-copytag" :class="{ 'is-fallback': emailTag.fallback }" data-rv="copy-tag-email">{{ emailTag.text }}</span><span class="dp-tag dp-tag--cobalt">email</span></p>
          <div v-if="emailOn" class="rv-pv__mail" :class="{ 'is-off': consentOff('email') !== null }" data-rv="mail-wrap">
            <DpMail
              data-rv="mail"
              :subject="subjectText"
              :body="bodyText"
              :vars="vars"
              :to="person?.email"
              foot="Preview · addresses masked"
              :tilt="false"
              :lang="langOf(bodyText)"
            />
            <div v-if="consentOff('email')" class="rv-off" data-rv="consent-off">
              <span class="dp-state dp-state--skipped">no email consent</span>
              <p>{{ consentOff('email') }}</p>
            </div>
          </div>
          <p v-else class="rv-pv__note" data-rv="mail-none">No email in this campaign. Write a subject and a body to preview it.</p>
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
      <p>{{ reachOf(offerLanguage) }}. Until you add {{ languageName(offerLanguage) }} copy they get the main copy.</p>
      <DpButton size="sm" data-rv="alt-add" @click="store.addAlt()">Add {{ languageName(offerLanguage) }} copy</DpButton>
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
