<script setup lang="ts">
// The print run (F5, S1, S2, T1): one receipt per channel, the approved mock's paper. Every line is a number the
// server sent or a sum of two, named beside it (receipt.ts). The paper feeds out of its slot line by line when the
// page opens and again on "Reprint", and the zero of duplicates is circled once it is printed (motion.tape and
// motion.circle, which honour reduced motion).
import { onBeforeUnmount, onMounted, useTemplateRef } from 'vue'
import type { Channel } from '@/api'
import DpButton from '@/components/ds/DpButton.vue'
import { locale } from '@/i18n'
import { circle, reduced, tape } from '@/motion'
import { m } from './messages'
import type { ReceiptRow } from './receipt'

defineProps<{ receipts: ReadonlyArray<{ channel: Channel; rows: ReceiptRow[] }> }>()

const root = useTemplateRef<HTMLElement>('root')
let alive = true

function print(fresh: boolean): void {
  const el = root.value
  if (!el) return
  const papers = Array.from(el.querySelectorAll<HTMLElement>('.dp-receipt__paper'))
  const zeros = Array.from(el.querySelectorAll<HTMLElement>('[data-rp="receipt-zero"]'))
  // A reprint draws every ring again; one still on the paper would be drawn over.
  if (fresh && !reduced()) for (const z of zeros) z.querySelector(':scope > .dp-circle__ring')?.remove()
  void Promise.all(papers.map((p, i) => tape(p, { lineDuration: 0.07, delay: i * 0.3 }))).then((done) => {
    if (!alive || done.some((ok) => !ok)) return
    zeros.forEach((z, i) => void circle(z, { delay: i * 0.15 }))
  })
}

onMounted(() => print(false))
onBeforeUnmount(() => (alive = false))
</script>

<template>
  <section ref="root" class="dp-stage rp-press" aria-labelledby="rp-press-h" data-rp="press">
    <div class="rp-press__head">
      <h2 id="rp-press-h">{{ m().printTitle }}</h2>
      <p>{{ m().printNote }}</p>
      <DpButton size="sm" data-rp="reprint" @click="print(true)"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>{{ m().reprint }}</DpButton>
    </div>
    <div class="rp-tapes">
      <div v-for="r in receipts" :key="r.channel" class="dp-receipt-unit" :data-rp="`receipt-${r.channel}`">
        <div class="dp-receipt">
          <div class="dp-receipt__paper">
            <template v-for="(row, i) in r.rows" :key="i">
              <span v-if="row.kind === 'head'" class="dp-receipt__row dp-receipt__head" :lang="locale()">{{ row.text }}</span>
              <span v-else-if="row.kind === 'sec'" class="dp-receipt__row rp-sec" :lang="locale()"><span>{{ row.label }}</span> <span>{{ row.tag }}</span></span>
              <span v-else-if="row.kind === 'note'" class="dp-receipt__row rp-note" :lang="locale()">{{ row.text }}</span>
              <span
                v-else
                class="dp-receipt__row dp-receipt__kv"
                :class="{ 'rp-drop': row.style === 'drop', 'dp-receipt__total': row.style === 'total', 'rp-big': row.style === 'big', 'rp-ok': row.ok }"
                :lang="locale()"
              ><span>{{ row.label }}</span> <span><span v-if="row.zero" class="rp-zero" data-rp="receipt-zero">{{ row.value }}</span><template v-else>{{ row.value }}</template></span></span>
            </template>
            <span class="dp-receipt__row dp-receipt__cut" aria-hidden="true" :lang="locale()">{{ m().cut }}</span>
          </div>
        </div>
        <div class="dp-slot" aria-hidden="true"><span>{{ m().ch[r.channel] }}</span><i class="dp-slot__led"></i></div>
      </div>
    </div>
  </section>
</template>
