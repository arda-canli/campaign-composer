<script setup lang="ts">
// The sign-off sheet (F3, the approved app-approve.html): everything the marketer is putting their
// name to, one row each, then the line, the stamp and the button. The rows are made of the API's
// numbers (sheet.ts); the stamp is the server's word on who approved and when.
import { ref, useTemplateRef } from 'vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpStamp from '@/components/ds/DpStamp.vue'
import DpVar from '@/components/ds/DpVar.vue'
import SignaturePad from './SignaturePad.vue'
import { parts as t } from './messages'
import type { SheetRow } from './sheet'

defineProps<{
  title: string
  state: string
  rows: SheetRow[]
  /** Who signs, as the signed-in user is named in the app. */
  signAs: string
  /** The time of the approval, once the server has given it. */
  time: string | null
  /** The server's approver, once there is one. */
  approvedBy: string | null
  signed: boolean
  busy: boolean
  canSign: boolean
  label: string
  help: string
  /** Why the button is off, for the person who tabs to it. */
  tip: string
}>()
const emit = defineEmits<{ sign: []; stamped: []; ink: [has: boolean] }>()

const pad = useTemplateRef<InstanceType<typeof SignaturePad>>('pad')
// Something is drawn on the line: the button says so and Clear appears.
const inked = ref(false)
function onInk(has: boolean): void {
  inked.value = has
  emit('ink', has)
}

defineExpose({
  sign: (): Promise<boolean> => pad.value?.sign() ?? Promise.resolve(false),
  reset: () => pad.value?.reset(),
})
</script>

<template>
  <article class="dp-signoff ap-sheet" :class="{ 'is-signed': signed }" aria-labelledby="sheet-h" data-ap="sheet">
    <header class="dp-signoff__head">
      <span id="sheet-h">{{ t().sheet.title }}<span lang="tr">{{ title }}</span></span>
      <span data-ap="sheet-state">{{ state }}</span>
    </header>
    <dl class="dp-signoff__rows">
      <div v-for="r in rows" :key="r.key" class="dp-signoff__row" :data-ap="`row-${r.key}`">
        <dt>{{ r.label }}</dt>
        <dd>
          <template v-if="r.vars !== null">
            <template v-if="r.vars.length === 0">{{ t().sheet.noVariables }}</template>
            <template v-else>
              {{ r.vars.length === 1 ? t().sheet.onlyBefore : '' }}<template v-for="(v, i) in r.vars" :key="v">{{ i > 0 ? t().sheet.and : '' }}<DpVar :name="v" /></template>{{ r.vars.length === 1 ? t().sheet.onlyAfter : '' }}
            </template>
          </template>
          <template v-else>{{ r.main }}</template>
          <small v-if="r.small">{{ r.small }}</small>
        </dd>
        <span class="dp-check" :class="{ 'dp-check--bad': r.ok === false, 'dp-check--pending': r.ok === null }" role="img" :aria-label="t().sheet.marks[String(r.ok)]"></span>
      </div>
    </dl>
    <slot name="when" />
    <div class="dp-signoff__foot">
      <div class="dp-signoff__sign">
        <SignaturePad ref="pad" :locked="busy || signed" :name="signAs" @ink="onInk" />
        <p class="dp-signoff__name" data-ap="signer">{{ signAs }}<template v-if="time"> · {{ time }}</template></p>
      </div>
      <div class="dp-signoff__slot" :data-label="t().sheet.slot">
        <DpStamp
          :text="t().sheet.stamp"
          :detail="approvedBy && time ? `${approvedBy} · ${time}` : signAs"
          :label="approvedBy && time ? t().sheet.stampLabelBy(approvedBy, time) : t().sheet.stampLabel(signAs)"
          :stamped="signed"
          :aria-hidden="signed ? undefined : 'true'"
          data-ap="stamp"
          @played="emit('stamped')"
        />
      </div>
    </div>
    <div class="ap-signbar">
      <DpButton variant="primary" size="lg" :loading="busy" :disabled="!canSign" :tip="tip" data-ap="sign" @click="emit('sign')">{{ label }}</DpButton>
      <DpButton v-if="inked && !signed && !busy" variant="ghost" size="sm" data-ap="clear" @click="pad?.reset()">{{ t().sheet.clear }}</DpButton>
      <p class="dp-help" data-ap="sign-help">{{ help }}</p>
    </div>
  </article>
</template>
