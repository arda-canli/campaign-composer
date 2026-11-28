<script setup lang="ts">
// One message's whole receipt (S2, A2, T1): the paper, the text its recipient got, the key that makes a
// retry safe, what consent said, why a retry waits, and the delivery reports it received. The full page
// shows all of it; the drawer on the live screen shows the paper, the text and the key.
import { computed } from 'vue'
import type { MessageDetail } from '@/api'
import DpMail from '@/components/ds/DpMail.vue'
import DpPhone from '@/components/ds/DpPhone.vue'
import { common, stateLabel } from '@/i18n'
import { counterGSM, format } from '@/motion'
import { languageName } from '@/utils/language'
import { clockMinutes, clockTimeMs } from '@/utils/time'
import { shortId } from '@/utils/ids'
import './message.css'
import MessageReceipt from './MessageReceipt.vue'
import { m } from './messages'
import { consentOf, receiptOf } from './timeline'

const props = defineProps<{ detail: MessageDetail; campaignName?: string | null; compact?: boolean }>()

const CHANNEL = computed(() => common().channel[props.detail.channel])
const receipt = computed(() => receiptOf(props.detail))
const consent = computed(() => consentOf(props.detail))
const sms = computed(() => counterGSM(props.detail.rendered.sms_body ?? ''))
const subjectLength = computed(() => Array.from(props.detail.rendered.email_subject ?? '').length)
// Who the person is by language, and which copy they were sent (D-024). Someone whose language is known and is not
// the copy's was sent the main copy because the campaign had none of their own for this channel.
const languageLine = computed(() => {
  const { language, copy_language: copy } = props.detail
  const who = language ? m().speaks(languageName(language)) : languageName(null)
  if (copy === null) return { text: m().copyUnknown(who), fallback: false }
  if (language && language !== copy) return { text: m().copyFallback(who, languageName(language), languageName(copy)), fallback: true }
  return { text: m().copySent(who, languageName(copy)), fallback: false }
})
const outcomeText = (outcome: string): string => (Object.hasOwn(m().outcomes, outcome) ? m().outcomes[outcome]! : outcome)
// What the phone's clock shows: when the provider took the message, else when it was queued.
const phoneTime = computed(() => clockMinutes(props.detail.accepted_at ?? props.detail.queued_at))
</script>

<template>
  <div class="msg" :class="{ 'msg--compact': compact }" data-lv="message-view">
    <div class="msg-grid">
      <div class="dp-stage msg-stage">
        <MessageReceipt
          :receipt="receipt"
          :head="m().head(shortId(detail.id), CHANNEL)"
          :slot-label="`${detail.channel} · ${shortId(detail.id)}`"
          :campaign="campaignName ?? null"
          :recipient="`${detail.first_name} · ${detail.to}`"
          :idempotency-key="detail.idempotency_key"
        />
      </div>

      <div class="msg-side">
        <p v-if="receipt.unrecorded" class="msg-note" data-lv="unrecorded">{{ m().unrecorded(format(detail.attempts)) }}</p>

        <section class="dp-card msg-card msg-rendered" aria-labelledby="msg-h-text" data-lv="rendered">
          <h2 id="msg-h-text" data-lv="rendered-title">{{ m().renderedFor(detail.first_name) }}</h2>
          <template v-if="detail.channel === 'sms'">
            <div class="msg-phone">
              <DpPhone :text="detail.rendered.sms_body ?? ''" :tilt="false" :time="phoneTime" />
              <p class="msg-meta" data-lv="rendered-meta">{{ m().smsMeta(sms.chars, sms.encoding, sms.parts) }}</p>
            </div>
          </template>
          <template v-else>
            <DpMail :subject="detail.rendered.email_subject ?? ''" :body="detail.rendered.email_body ?? ''" :to="detail.to" :tilt="false" />
            <p class="msg-meta" data-lv="rendered-meta">{{ m().emailMeta(subjectLength, detail.to) }}</p>
          </template>
          <p class="msg-meta msg-lang" :data-fallback="languageLine.fallback ? 'true' : undefined" data-lv="language-line">{{ languageLine.text }}</p>
          <p v-if="!compact">{{ m().checkedAfter }}</p>
        </section>

        <section class="dp-card msg-card" aria-labelledby="msg-h-key" data-lv="key">
          <h2 id="msg-h-key">{{ m().keyTitle }} <span class="msg-ids"><span class="dp-tag dp-tag--cobalt">S2</span></span></h2>
          <div class="msg-key">
            <p class="msg-key__in" data-lv="key-formula">{{ m().keyFormulaStart }}<span class="dp-chip">{{ m().keyFormulaCampaign }}</span> · <span class="dp-chip">{{ m().keyFormulaRecipient }}</span> · <span class="dp-chip dp-chip--sys">{{ detail.channel }}</span> )</p>
            <p class="msg-key__out" data-lv="key-value"><span>=</span> <b>{{ detail.idempotency_key }}</b> <span class="dp-tag">{{ m().alsoId }}</span></p>
          </div>
          <p>{{ m().keyBody }}</p>
        </section>

        <template v-if="!compact">
          <section class="dp-card msg-card" aria-labelledby="msg-h-consent" data-lv="consent" :data-outcome="consent.outcome">
            <h2 id="msg-h-consent">{{ m().consentTitle }} <span class="msg-ids"><span class="dp-tag">A2</span></span></h2>
            <p>{{ consent.text }}</p>
          </section>

          <section class="dp-card msg-card" aria-labelledby="msg-h-bo" data-lv="backoff">
            <h2 id="msg-h-bo">{{ m().backoffTitle }} <span class="msg-ids"><span class="dp-tag">S2</span></span></h2>
            <p>{{ m().backoffOne }}</p>
            <p>{{ m().backoffTwo }}</p>
          </section>

          <section class="dp-card msg-card" aria-labelledby="msg-h-cb" data-lv="reports">
            <h2 id="msg-h-cb">{{ m().reportTitle }} <span class="msg-ids"><span class="dp-tag">T1</span><span class="dp-tag">U6</span></span></h2>
            <ul v-if="detail.events.length > 0" class="msg-events">
              <li v-for="e in detail.events" :key="e.event_id">
                <b>{{ stateLabel('message', e.status) }}</b> · {{ e.event_id }} · {{ clockTimeMs(e.occurred_at) }} · {{ outcomeText(e.outcome) }}
              </li>
            </ul>
            <p v-else>{{ m().noReport }}</p>
            <p>{{ m().reportBody }}</p>
          </section>
        </template>
      </div>
    </div>
  </div>
</template>
