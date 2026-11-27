<script setup lang="ts">
// The review screen's instant SMS counter (C1), on motion.counterGSM: characters against the
// limit, the encoding, parts and units, and which letters forced UCS-2. It counts text that is
// already rendered for a sample customer. The server counts the same way (the Go and browser
// counters are tested against one golden file) and stays the authority.
import { computed } from 'vue'
import { counterGSM } from '@/motion'
import DpFlap from './DpFlap.vue'

const props = withDefaults(defineProps<{ text: string; limit?: number }>(), { limit: 160 })

const MAX_LISTED = 10

const r = computed(() => counterGSM(props.text))
const over = computed(() => r.value.chars > props.limit)
const spoken = computed(() => `${r.value.chars} ${r.value.chars === 1 ? 'character' : 'characters'}`)
const listed = computed(() => {
  const all = r.value.nonGsm
  const shown = all.slice(0, MAX_LISTED).join(' ')
  return all.length > MAX_LISTED ? `${shown} +${all.length - MAX_LISTED} more` : shown
})
const unitsText = computed(() => `${r.value.units} ${r.value.encoding === 'GSM-7' ? 'septets' : 'UTF-16 units'}`)
const why = computed(() => `${listed.value} ${r.value.nonGsm.length === 1 ? 'forces' : 'force'} UCS-2: ${r.value.single} per SMS`)
</script>

<template>
  <div class="app-sms-counter" :class="{ 'is-over': over }">
    <dl class="app-sms-counter__stats">
      <div>
        <dt>Characters</dt>
        <!-- The tiles are zero-padded to keep their width ("013"), and the flap's own screen-reader copy is padded too, so the tiles are hidden and the plain number is spoken instead. -->
        <dd class="app-sms-counter__count"><DpFlap aria-hidden="true" :value="r.chars" size="md" :pad="3" :tone="over ? 'alarm' : undefined" /><span class="dp-sr">{{ spoken }}</span> <span>/ {{ limit }}</span></dd>
      </div>
      <div>
        <dt>Encoding</dt>
        <dd>{{ r.encoding }}</dd>
      </div>
      <div>
        <dt>Parts</dt>
        <dd>{{ r.parts }}</dd>
      </div>
      <div>
        <dt>Units</dt>
        <dd>{{ unitsText }}</dd>
      </div>
      <div>
        <dt>Not in GSM-7</dt>
        <dd>{{ r.nonGsm.length ? listed : 'none' }}</dd>
      </div>
    </dl>
    <p v-if="r.nonGsm.length" class="app-sms-counter__why">{{ why }}</p>
    <!-- The same words however far over it is, so a screen reader hears it once, not on every keystroke. -->
    <p v-if="over" class="dp-error" role="alert"><span>Over the limit of {{ limit }} characters. Shorten the text before approving.</span></p>
  </div>
</template>
