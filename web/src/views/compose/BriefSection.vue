<script setup lang="ts">
// The brief (FE4 behaviour 1): the marketer's one sentence, with three starters beside it. Once a
// run has begun the brief is the marketer's words kept on the page, not a box to edit under it:
// the brief of a campaign cannot be changed, and a different brief is a different campaign.
import { computed, useId, useTemplateRef } from 'vue'
import DpButton from '@/components/ds/DpButton.vue'
import { format } from '@/motion'
import { MAX_TEXT } from '@/stores/compose'
import { m } from './messages'
import { starters } from './starters'

const props = defineProps<{
  modelValue: string
  /** Why the brief cannot be sent, in words; set while it is wrong. */
  error: string | null
  /** The campaign is being made, so the press has been taken. */
  busy: boolean
  /** The app has said which model is in use: until then Draft it waits, so nothing is ever labelled with the wrong one. */
  ready: boolean
  /** A run is going or has gone: the brief is shown as kept, not editable. */
  locked: boolean
  /** The same words were just declined: pressing again would only be declined again. */
  unchangedAfterRefusal: boolean
  /** The id of the page title, which names the box. */
  titleId: string
}>()
const emit = defineEmits<{ 'update:modelValue': [value: string]; draft: [] }>()

const box = useTemplateRef<HTMLTextAreaElement>('box')
const startersId = useId()
const count = computed(() => Array.from(props.modelValue).length)
const over = computed(() => count.value > MAX_TEXT)

function pick(text: string) {
  emit('update:modelValue', text)
  box.value?.focus()
}

function onKeydown(event: KeyboardEvent) {
  // Cmd or Ctrl + Enter sends, as in the mock.
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    event.preventDefault()
    if (!props.busy && props.ready && !props.unchangedAfterRefusal) emit('draft')
  }
}

defineExpose({ focus: () => box.value?.focus() })
</script>

<template>
  <section class="cp-brief" :aria-label="m().brief.yours">
    <div v-if="locked" class="cp-brief__main">
      <div class="cp-brief__kept" data-cp="brief-kept">
        <p class="dp-eyebrow">{{ m().brief.yours }}</p>
        <p class="dp-voice-text">{{ modelValue }}</p>
      </div>
    </div>
    <template v-else>
      <div class="cp-brief__main">
        <textarea
          id="brief"
          ref="box"
          class="dp-voice"
          rows="2"
          spellcheck="false"
          :value="modelValue"
          :readonly="busy"
          :aria-labelledby="titleId"
          :aria-describedby="error ? 'brief-err' : undefined"
          :aria-invalid="error ? 'true' : undefined"
          @input="emit('update:modelValue', ($event.target as HTMLTextAreaElement).value)"
          @keydown="onKeydown"
        ></textarea>
        <p v-if="error" id="brief-err" class="dp-error"><span>{{ error }}</span></p>
        <div class="cp-brief__bar">
          <DpButton variant="primary" size="lg" :loading="busy" :disabled="!ready || unchangedAfterRefusal" @click="emit('draft')">
            <i class="dp-ico dp-ico--spark" aria-hidden="true"></i>{{ busy ? m().brief.drafting : m().brief.draftIt }}
          </DpButton>
          <span v-if="unchangedAfterRefusal" class="dp-help">{{ m().brief.changeToRetry }}</span>
          <span class="cp-count" :class="{ 'is-over': over }" data-cp="brief-count">{{ format(count) }} / {{ format(MAX_TEXT) }}</span>
        </div>
      </div>
      <div class="cp-starters" role="group" :aria-labelledby="startersId">
        <p :id="startersId" class="dp-eyebrow">{{ m().brief.examples }}</p>
        <button v-for="s in starters()" :key="s.kicker" class="cp-starter" type="button" :aria-pressed="modelValue === s.text ? 'true' : 'false'" @click="pick(s.text)">
          <span class="cp-starter__k">{{ s.kicker }}</span>
          <span class="cp-starter__t dp-voice-text" lang="tr">{{ s.text }}</span>
        </button>
      </div>
    </template>
  </section>
</template>
