<script setup lang="ts">
// The counter of a limited field (C1): split-flap characters for the person on screen, a bar with the
// seams where an SMS is cut into parts, and the facts behind it. The person's count is made here, at
// once, while typing; every number about the worst case, the encoding and the parts is the server's, and
// replaces what was guessed as soon as its check arrives (until then they are the last answer, marked
// as stale). Segments to send is an estimate made of the server's numbers, and says so.
import { computed } from 'vue'
import type { CheckSMS } from '@/api'
import DpFlap from '@/components/ds/DpFlap.vue'
import { renderTemplate } from '@/components/ds/template'
import { counterGSM, format } from '@/motion'
import { segmentsToSend } from '@/utils/estimate'
import { langOf } from './highlight'

const props = defineProps<{
  kind: 'sms' | 'subject'
  /** The template in the editor. */
  text: string
  limit: number
  /** The person on screen; null while there is no sample. */
  person: { first_name: string } | null
  /** The server has answered at all (it may still be an answer for older text). */
  checked: boolean
  /** The server's answer is for older text than the one on screen. */
  stale: boolean
  /** The server's worst case in characters; undefined when the text does not parse. */
  worst: number | undefined
  /** Letters of the longest first name among the people this channel reaches. */
  letters: number
  /** The server's encoding and parts for the worst case (SMS). */
  sms: CheckSMS | null
  /** People the SMS reaches, from the server's count (SMS). */
  reach: number | null
}>()

const sms = computed(() => props.kind === 'sms')
const prefix = computed(() => (sms.value ? '' : 'subject-'))
const hook = (name: string) => `${prefix.value}${name}`
const empty = computed(() => props.text.trim() === '')

// The person on screen, counted with the same algorithm the server is tested against.
const local = computed(() => counterGSM(renderTemplate(props.text, props.person ? { first_name: props.person.first_name } : {})))
const chars = computed(() => local.value.chars)
const worstKnown = computed(() => props.checked && !props.stale && props.worst !== undefined)
// A stale answer is for text that is gone: while the server looks, the person's own count decides.
const over = computed(() => (worstKnown.value ? props.worst! > props.limit : local.value.chars > props.limit))
const spoken = computed(() => `${chars.value} ${chars.value === 1 ? 'character' : 'characters'}`)

const worstText = computed(() => {
  if (empty.value) return '—'
  if (!props.checked) return 'counting…'
  if (props.worst === undefined) return 'not counted until the text is valid'
  const who = props.letters > 0 ? ` · the longest first name (${props.letters} letters)` : ''
  const by = props.worst > props.limit ? ` · over by ${props.worst - props.limit}` : ''
  return `${props.worst} / ${props.limit}${who}${by}`
})
const worstBad = computed(() => props.checked && props.worst !== undefined && props.worst > props.limit)

// The server's encoding and parts for the worst case once it has said; the person's own until then.
const encoding = computed(() => props.sms?.encoding ?? local.value.encoding)
const parts = computed(() => props.sms?.parts ?? local.value.parts)
const encodingText = computed(() => {
  if (empty.value) return '—'
  if (encoding.value === 'GSM-7') return 'GSM-7 · plain GSM alphabet'
  const letters = local.value.nonGsm
  return letters.length > 0 ? `UCS-2 · ${letters.join(' ')} not in GSM-7` : 'UCS-2'
})
const partsText = computed(() => {
  if (empty.value || parts.value === 0) return '—'
  // 153 and 67 are what a part holds once a message is split; 160 and 70 are what a single one holds.
  return parts.value > 1 ? `${parts.value} · ${encoding.value === 'UCS-2' ? 67 : 153} each` : `${parts.value} · up to ${encoding.value === 'UCS-2' ? 70 : 160}`
})
const segments = computed(() => (props.reach === null || empty.value ? null : segmentsToSend(parts.value, props.reach)))

// The bar shows the person's own count on the limit's scale, cut where an SMS becomes several parts.
const fill = computed(() => Math.min(1, chars.value / props.limit).toFixed(3))
const seams = computed(() => {
  if (!sms.value || local.value.parts < 2) return []
  const out: number[] = []
  for (let at = local.value.perPart; at < Math.min(local.value.units, props.limit); at += local.value.perPart) out.push((at / props.limit) * 100)
  return out
})
</script>

<template>
  <div class="rv-count" :class="{ 'is-over': over }" :data-rv="`${kind}-count`" :data-stale="checked && stale ? 'true' : undefined">
    <div class="rv-count__row">
      <template v-if="person">
        <DpFlap aria-hidden="true" :value="chars" size="md" :pad="sms ? 3 : 2" :tone="over ? 'alarm' : undefined" />
        <span class="dp-sr" :data-rv="hook('chars')">{{ spoken }}</span>
      </template>
      <span class="rv-count__of" :data-rv="hook('chars-of')">/ {{ limit }}</span>
      <span v-if="person" class="rv-count__who" :data-rv="hook('chars-for')">characters for <b :lang="langOf(person.first_name)">{{ person.first_name }}</b></span>
      <span v-if="checked && stale" class="dp-tag rv-count__stale" data-rv="count-stale">checking…</span>
    </div>
    <div class="rv-bar" :class="{ 'rv-bar--email': !sms, 'is-bad': over }" :style="{ '--p': fill }" aria-hidden="true">
      <i></i>
      <span v-for="at in seams" :key="at" class="rv-bar__seam" :style="{ left: `${at.toFixed(2)}%` }"></span>
    </div>
    <dl class="rv-facts">
      <div>
        <dt>Worst case</dt>
        <dd :data-rv="hook('worst')" :class="{ 'is-bad': worstBad }">{{ worstText }}</dd>
      </div>
      <template v-if="sms">
        <div>
          <dt>Encoding</dt>
          <dd data-rv="encoding">{{ encodingText }}</dd>
        </div>
        <div>
          <dt>Parts</dt>
          <dd data-rv="parts">{{ partsText }}</dd>
        </div>
        <div>
          <dt>Segments to send</dt>
          <dd data-rv="segments">
            <template v-if="segments === null">—</template>
            <template v-else-if="reach === 0">≈ 0 · nobody in this audience has agreed to SMS</template>
            <template v-else>≈ {{ format(segments) }} · <small>an estimate: shorter first names may need fewer parts</small></template>
          </dd>
        </div>
      </template>
    </dl>
  </div>
</template>
