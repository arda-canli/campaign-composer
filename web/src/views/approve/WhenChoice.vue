<script setup lang="ts">
// When the send goes out (D-023): now, or at a time the marketer picks, in their own clock. The page
// owns the validation (it mirrors the server's window, utils/schedule.ts); this is the control and the
// words around it, so a refusal and a preview appear beside the field they are about.
import { computed } from 'vue'
import { inputValue, MAX_LEAD_MS, MIN_LEAD_MS } from '@/utils/schedule'

const props = defineProps<{
  mode: 'now' | 'later'
  /** The datetime-local value as typed. */
  local: string
  /** Why the time cannot be used (ours or the server's); null when it can. */
  error: string | null
  /** "Starts 1 Dec 09:05 (in 3 days)" for a time that can be used. */
  preview: string | null
  now: Date
  zone: string
  disabled: boolean
}>()
const emit = defineEmits<{ 'update:mode': [mode: 'now' | 'later']; 'update:local': [value: string] }>()

const min = computed(() => inputValue(new Date(props.now.getTime() + MIN_LEAD_MS)))
const max = computed(() => inputValue(new Date(props.now.getTime() + MAX_LEAD_MS)))
</script>

<template>
  <fieldset class="ap-when" :disabled="disabled" data-ap="when">
    <legend class="dp-label">When</legend>
    <div class="ap-when__opts" role="radiogroup">
      <label class="ap-when__opt">
        <input type="radio" name="when" value="now" :checked="mode === 'now'" :disabled="disabled" data-ap="when-now" @change="emit('update:mode', 'now')" />
        <b>Send now</b>
        <small>Starts the moment you sign.</small>
      </label>
      <label class="ap-when__opt">
        <input type="radio" name="when" value="later" :checked="mode === 'later'" :disabled="disabled" data-ap="when-later" @change="emit('update:mode', 'later')" />
        <b>Schedule for later</b>
        <small>Any time from 1 minute to 30 days ahead.</small>
      </label>
    </div>
    <div v-if="mode === 'later'" class="ap-when__pick" data-ap="when-pick">
      <div class="dp-field">
        <label class="dp-label" for="ap-send-at">Date and time</label>
        <input
          id="ap-send-at"
          class="dp-input"
          type="datetime-local"
          :value="local"
          :min="min"
          :max="max"
          :disabled="disabled"
          :aria-invalid="error ? 'true' : undefined"
          aria-describedby="ap-send-at-note"
          data-ap="send-at"
          @input="emit('update:local', ($event.target as HTMLInputElement).value)"
        />
      </div>
      <div id="ap-send-at-note" class="ap-when__note">
        <p v-if="error" class="dp-error" role="alert" data-ap="send-at-error"><span>{{ error }}</span></p>
        <p v-else-if="preview" class="ap-when__preview" data-ap="send-at-preview">{{ preview }}</p>
        <p class="dp-help">Times are in your browser's time zone: {{ zone }}.</p>
        <p class="dp-help">The audience is counted again when it starts, and each person's consent is checked at that moment, so the numbers on this sheet are an estimate.</p>
      </div>
    </div>
  </fieldset>
</template>
