<script setup lang="ts">
// The checks after personalisation and the way on (F3). It sticks to the bottom of the page while the
// editors are long. Continue is a link to the sign-off and opens only when the server's latest check is
// ok for the text on screen and that text is saved; Save is the marketer's own press.
import DpButton from '@/components/ds/DpButton.vue'
import type { CheckItem } from './checks'
import { m, parts as t } from './messages'

defineProps<{
  items: CheckItem[]
  verdict: string
  bad: boolean
  campaignId: string
  version: number | null
  dirty: boolean
  canSave: boolean
  saving: boolean
  canContinue: boolean
  /** The check could not be asked. */
  failure: string | null
}>()
const emit = defineEmits<{ save: []; retry: [] }>()
</script>

<template>
  <div class="rv-actionbar" role="region" :aria-label="t().checksLabel">
    <div class="dp-checks" data-rv="checks" :aria-label="t().checksLabel">
      <span v-for="c in items" :key="c.key" class="dp-checks__item" :class="{ 'is-bad': c.ok === false }">
        <span class="dp-check" :class="{ 'dp-check--bad': c.ok === false, 'dp-check--pending': c.ok === null }" aria-hidden="true"></span>{{ c.text }}
      </span>
    </div>
    <div class="rv-actionbar__go">
      <span class="rv-verdict" :class="{ 'is-bad': bad }" data-rv="verdict" role="status">{{ verdict }}</span>
      <span v-if="!dirty && version !== null" class="rv-saved" data-rv="saved">{{ t().saved(version) }}</span>
      <DpButton v-if="failure !== null" size="sm" data-rv="check-retry" @click="emit('retry')">{{ m().tryAgain }}</DpButton>
      <DpButton :variant="dirty ? 'primary' : 'secondary'" :disabled="!canSave" :loading="saving" data-rv="save" @click="emit('save')">{{ t().save }}</DpButton>
      <DpButton :variant="dirty ? 'secondary' : 'primary'" :to="{ name: 'approve', params: { id: campaignId } }" :disabled="!canContinue" data-rv="continue">
        {{ t().continue }}<i class="dp-ico dp-ico--arrow" aria-hidden="true"></i>
      </DpButton>
    </div>
    <p v-if="failure !== null" class="rv-bar-note" data-rv="check-error">{{ failure }}</p>
  </div>
</template>
