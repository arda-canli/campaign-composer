<script setup lang="ts">
// The review screen's instant SMS counter (C1), on motion.counterGSM: characters against the
// limit, the encoding, parts and units, and which letters forced UCS-2. It counts text that is
// already rendered for a sample customer. The server counts the same way (the Go and browser
// counters are tested against one golden file) and stays the authority.
import { computed } from 'vue'
import { counterGSM } from '@/motion'
import { m } from './messages'
import DpFlap from './DpFlap.vue'

const props = withDefaults(defineProps<{ text: string; limit?: number }>(), { limit: 160 })

const MAX_LISTED = 10

const r = computed(() => counterGSM(props.text))
const over = computed(() => r.value.chars > props.limit)
const spoken = computed(() => m().smsCounter.spoken(r.value.chars))
const listed = computed(() => {
  const all = r.value.nonGsm
  const shown = all.slice(0, MAX_LISTED).join(' ')
  return all.length > MAX_LISTED ? `${shown} ${m().smsCounter.more(all.length - MAX_LISTED)}` : shown
})
const unitsText = computed(() => (r.value.encoding === 'GSM-7' ? m().smsCounter.septets(r.value.units) : m().smsCounter.utf16(r.value.units)))
const why = computed(() => m().smsCounter.why(listed.value, r.value.nonGsm.length, r.value.single))
</script>

<template>
  <div class="app-sms-counter" :class="{ 'is-over': over }">
    <dl class="app-sms-counter__stats">
      <div>
        <dt>{{ m().smsCounter.characters }}</dt>
        <!-- The tiles are zero-padded to keep their width ("013"), and the flap's own screen-reader copy is padded too, so the tiles are hidden and the plain number is spoken instead. -->
        <dd class="app-sms-counter__count"><DpFlap aria-hidden="true" :value="r.chars" size="md" :pad="3" :tone="over ? 'alarm' : undefined" /><span class="dp-sr">{{ spoken }}</span> <span>/ {{ limit }}</span></dd>
      </div>
      <div>
        <dt>{{ m().smsCounter.encoding }}</dt>
        <dd>{{ r.encoding }}</dd>
      </div>
      <div>
        <dt>{{ m().smsCounter.parts }}</dt>
        <dd>{{ r.parts }}</dd>
      </div>
      <div>
        <dt>{{ m().smsCounter.units }}</dt>
        <dd>{{ unitsText }}</dd>
      </div>
      <div>
        <dt>{{ m().smsCounter.notGsm }}</dt>
        <dd>{{ r.nonGsm.length ? listed : m().smsCounter.none }}</dd>
      </div>
    </dl>
    <p v-if="r.nonGsm.length" class="app-sms-counter__why">{{ why }}</p>
    <!-- The same words however far over it is, so a screen reader hears it once, not on every keystroke. -->
    <p v-if="over" class="dp-error" role="alert"><span>{{ m().smsCounter.over(limit) }}</span></p>
  </div>
</template>
