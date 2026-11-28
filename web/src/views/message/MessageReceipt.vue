<script setup lang="ts">
// The receipt of one message (S2, T1), printed like the rest of the press: a head, who it was to, the key, the
// timeline in time order, and what the provider did at the foot. It is the approved paper of app-message.html;
// every line is the message's own record (timeline.ts). The paper feeds out of its slot line by line when the
// receipt opens (motion.tape, which honours reduced motion).
import { onMounted, useTemplateRef } from 'vue'
import { locale } from '@/i18n'
import { tape } from '@/motion'
import { shortKey } from '@/utils/ids'
import { clockTimeMs } from '@/utils/time'
import { m } from './messages'
import type { Receipt } from './timeline'

defineProps<{
  receipt: Receipt
  /** `Message #9b2e6c1d · SMS` (Turkish `Mesaj #9b2e6c1d · SMS`). */
  head: string
  /** The slot's label under the paper. */
  slotLabel: string
  campaign: string | null
  recipient: string
  idempotencyKey: string
}>()

const paper = useTemplateRef<HTMLElement>('paper')
onMounted(() => void tape(paper.value, { lineDuration: 0.06 }))
</script>

<template>
  <div class="dp-receipt-unit msg-unit" data-lv="receipt">
    <div class="dp-receipt">
      <div ref="paper" class="dp-receipt__paper">
        <span class="dp-receipt__row dp-receipt__head" :lang="locale()">{{ head }}</span>
        <span v-if="campaign" class="dp-receipt__row dp-receipt__kv"><span>{{ m().campaign }}</span> <span lang="tr">{{ campaign }}</span></span>
        <span class="dp-receipt__row dp-receipt__kv"><span>{{ m().recipient }}</span> <span>{{ recipient }}</span></span>
        <span class="dp-receipt__row dp-receipt__kv"><span>Idempotency-Key</span> <span class="msg-same" :title="idempotencyKey" data-lv="receipt-key">{{ shortKey(idempotencyKey) }}</span></span>
        <span class="dp-receipt__row dp-receipt__lab" :lang="locale()">{{ m().timeline }}</span>
        <span
          v-for="(row, i) in receipt.rows"
          :key="i"
          class="dp-receipt__row msg-ev"
          :class="{ 'msg-ev--att': row.kind === 'attempt', 'msg-ev--sub': row.kind === 'sub', 'msg-ev--err': row.tone === 'err', 'msg-ev--ok': row.tone === 'ok' }"
          :data-att="row.kind === 'attempt' ? row.attempt : undefined"
          data-lv="receipt-row"
        >
          <time v-if="row.at" :datetime="row.at">{{ clockTimeMs(row.at) }}</time><time v-else></time>
          <span data-lv="row-text" :data-att="row.kind === 'attempt' ? row.attempt : undefined">{{ row.text }}<template v-if="row.sameKey"> · <span class="msg-same">{{ m().sameKey }}</span></template></span>
        </span>
        <span v-for="(t, i) in receipt.totals" :key="t.label" class="dp-receipt__row dp-receipt__kv" :class="{ 'dp-receipt__total': i === 0 }" data-lv="receipt-total"><span>{{ t.label }}</span> <span>{{ t.value }}</span></span>
        <span class="dp-receipt__row dp-receipt__cut" aria-hidden="true" :lang="locale()">{{ m().cut }}</span>
      </div>
    </div>
    <div class="dp-slot" aria-hidden="true"><span>{{ slotLabel }}</span><i class="dp-slot__led"></i></div>
  </div>
</template>
