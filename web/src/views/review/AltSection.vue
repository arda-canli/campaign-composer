<script setup lang="ts">
// The copy in the other language (D-024), edited beside the main copy: the SMS and the email the people
// who speak that language are sent instead of the main ones. The fields are the same editors with the
// same server check; what the server said about each is under it. Taking the copy away is an edit of the
// page like any other: everyone then gets the main copy, and the check says how many that is.
import { computed } from 'vue'
import type { Issue } from '@/api'
import DpButton from '@/components/ds/DpButton.vue'
import type { AltField, AltWorking } from '@/stores/draft'
import type { DiffPart } from '@/utils/diff'
import { languageName } from '@/utils/language'
import AltCount from './AltCount.vue'
import CopyEditor from './CopyEditor.vue'
import DiffView from './DiffView.vue'
import { m, parts as t } from './messages'
import { issueText } from './serverText'

const props = defineProps<{
  alt: AltWorking
  /** The saved text of each field, to tell what was edited. */
  saved: { sms_body: string; email_subject: string; email_body: string }
  /** How many people the copy is for, in words, from the server's count; null when it did not give one. */
  reach: string | null
  /** The server's problems with the alternate's fields. */
  issues: readonly Issue[]
  /** The server has not yet answered for the text on screen. */
  checking: boolean
  checked: boolean
  stale: boolean
  /** A person of the sample in the alternate's language, for the live count. */
  person: { first_name: string } | null
  diffs: Record<'sms_body' | 'email_subject' | 'email_body', DiffPart[]> | null
  who: string
  disabled: boolean
  smsOn: boolean
  emailOn: boolean
}>()
const emit = defineEmits<{ edit: [field: AltField, value: string]; remove: [] }>()

const name = computed(() => languageName(props.alt.language))
const of = (field: string) => props.issues.filter((i) => i.field === field)
const sentences = (field: string) => of(field).map(issueText)
const edited = (field: 'sms_body' | 'email_subject' | 'email_body') => props.alt[field] !== props.saved[field]
</script>

<template>
  <section class="rv-alt" aria-labelledby="alt-h" data-rv="alt-section">
    <div class="rv-alt__head">
      <h2 id="alt-h" class="dp-card__title" data-rv="alt-title">{{ t().alt.title(name) }}</h2>
      <p v-if="reach" class="rv-alt__reach" data-rv="alt-reach">{{ reach }}</p>
      <DpButton size="sm" variant="ghost" :disabled="disabled" data-rv="alt-remove" @click="emit('remove')">{{ t().alt.removeLabel(name) }}</DpButton>
    </div>
    <p v-if="of('alt_language').length > 0" class="dp-error" data-rv="alt-language-err">{{ sentences('alt_language').join(' ') }}</p>
    <div class="rv-alt__grid">
      <div v-if="smsOn" class="dp-card rv-ed-card dp-cq">
        <div class="rv-ed-card__h"><h3 class="dp-card__title">{{ t().alt.smsHeading(name) }}</h3></div>
        <CopyEditor
          id="alt-sms-body"
          :label="t().alt.smsLabel(name)"
          hook="alt-sms"
          sms
          :model-value="alt.sms_body"
          :errors="sentences('alt_sms_body')"
          :edited="edited('sms_body')"
          :checking="checking"
          :disabled="disabled"
          @update:model-value="emit('edit', 'alt_sms_body', $event)"
        />
        <AltCount kind="sms" :text="alt.sms_body" :person="person" :checked="checked" :stale="stale" :issues="of('alt_sms_body')" />
        <DiffView v-if="diffs" field="alt_sms_body" :parts="diffs.sms_body" :who="who" />
      </div>
      <div v-if="emailOn" class="dp-card rv-ed-card dp-cq">
        <div class="rv-ed-card__h"><h3 class="dp-card__title">{{ t().alt.emailHeading(name) }}</h3></div>
        <div class="rv-field-group">
          <CopyEditor
            id="alt-email-subject"
            :label="t().alt.subjectLabel(name)"
            hook="alt-subject"
            line
            :rows="1"
            :model-value="alt.email_subject"
            :errors="sentences('alt_email_subject')"
            :edited="edited('email_subject')"
            :checking="checking"
            :disabled="disabled"
            @update:model-value="emit('edit', 'alt_email_subject', $event)"
          />
          <AltCount kind="subject" :text="alt.email_subject" :person="person" :checked="checked" :stale="stale" :issues="of('alt_email_subject')" />
          <DiffView v-if="diffs" field="alt_email_subject" :parts="diffs.email_subject" :who="who" />
        </div>
        <div class="rv-field-group">
          <CopyEditor
            id="alt-email-body"
            :label="t().alt.bodyLabel(name)"
            hook="alt-body"
            :rows="5"
            :help="m().bodyHelp"
            :model-value="alt.email_body"
            :errors="sentences('alt_email_body')"
            :edited="edited('email_body')"
            :checking="checking"
            :disabled="disabled"
            @update:model-value="emit('edit', 'alt_email_body', $event)"
          />
          <DiffView v-if="diffs" field="alt_email_body" :parts="diffs.email_body" :who="who" />
        </div>
      </div>
    </div>
  </section>
</template>
