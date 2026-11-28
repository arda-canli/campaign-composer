<script setup lang="ts">
// One field of the copy (F3): a transparent textarea over a mirror that paints the variables as chips
// and marks the letters that force UCS-2, so neither needs a contenteditable. Both layers share every
// metric. The problems under it are the server's own sentences, and the field says it was edited and
// whether the server has looked at the new text yet. Insert puts the one known variable at the cursor.
import { computed, nextTick, onMounted, useTemplateRef, watch } from 'vue'
import { KNOWN_VARIABLES } from '@/components/ds/template'
import { highlight, langOf } from './highlight'
import { parts as t } from './messages'

const props = defineProps<{
  id: string
  label: string
  modelValue: string
  /** SMS: the letters outside GSM-7 are marked. */
  sms?: boolean
  /** The subject is one line: Enter does nothing and a pasted line break becomes a space. */
  line?: boolean
  rows?: number
  disabled?: boolean
  /** The server's sentences about this field. */
  errors: string[]
  /** The text on screen differs from the saved one. */
  edited: boolean
  /** The server has not yet answered for the text on screen. */
  checking: boolean
  /** Prefix of the page's own hooks (`data-rv`). */
  hook: string
  help?: string
}>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const box = useTemplateRef<HTMLTextAreaElement>('box')
const pieces = computed(() => highlight(props.modelValue, !!props.sms))
const lang = computed(() => langOf(props.modelValue))
const errorId = computed(() => `${props.id}-err`)
const helpId = computed(() => `${props.id}-help`)
const describedBy = computed(() => [props.errors.length > 0 && errorId.value, helpId.value].filter(Boolean).join(' '))

// Height 0 first, so scrollHeight is the content's own and not the rows attribute's.
function grow(): void {
  const ta = box.value
  if (!ta) return
  ta.style.height = '0px'
  ta.style.height = `${ta.scrollHeight + 2}px`
}
onMounted(grow)
watch(() => props.modelValue, () => void nextTick(grow))

function onInput(event: Event): void {
  const ta = event.target as HTMLTextAreaElement
  if (props.line && /\n/.test(ta.value)) {
    const at = ta.selectionStart
    ta.value = ta.value.replace(/\n+/g, ' ')
    ta.setSelectionRange(at, at)
  }
  emit('update:modelValue', ta.value)
}

function onKeydown(event: KeyboardEvent): void {
  if (props.line && event.key === 'Enter') event.preventDefault()
}

// Built here: braces inside a template expression would be read as the end of it.
const token = (name: string): string => `{{${name}}}`

function insert(variable: string): void {
  const ta = box.value
  if (!ta || props.disabled) return
  let { selectionStart: start, selectionEnd: end } = ta
  // A button press takes the focus, so a caret that never moved (0, 0) while the box was not focused means "at the end".
  if (document.activeElement !== ta && start === 0 && end === 0) start = end = ta.value.length
  ta.setRangeText(variable, start, end, 'end')
  ta.focus()
  emit('update:modelValue', ta.value)
}

defineExpose({ focus: () => box.value?.focus() })
</script>

<template>
  <div class="rv-field">
    <div class="rv-field__top">
      <label class="dp-label" :for="id">{{ label }}</label>
      <span v-if="edited" class="dp-tag dp-tag--signal" :data-rv="`${hook}-edited`">{{ checking ? t().editor.checking : t().editor.rechecked }}</span>
    </div>
    <div class="rv-ed" :class="{ 'rv-ed--line': line }">
      <div class="rv-ed__hl" aria-hidden="true" :lang="lang"><template v-for="(p, i) in pieces" :key="i"><span v-if="p.kind === 'var'" class="rv-v">{{ p.text }}</span><span v-else-if="p.kind === 'badvar'" class="rv-v rv-v--bad">{{ p.text }}</span><span v-else-if="p.kind === 'stray'" class="rv-stray">{{ p.text }}</span><mark v-else-if="p.kind === 'nongsm'" class="dp-nongsm">{{ p.text }}</mark><template v-else>{{ p.text }}</template></template>{{ '\n' }}</div>
      <textarea
        :id="id"
        ref="box"
        class="dp-textarea rv-ed__ta"
        :value="modelValue"
        :rows="rows ?? 3"
        :lang="lang"
        :disabled="disabled"
        :aria-invalid="errors.length > 0 ? 'true' : undefined"
        :aria-describedby="describedBy"
        spellcheck="false"
        @input="onInput"
        @keydown="onKeydown"
      ></textarea>
    </div>
    <!-- The region is always there, so a problem that appears while typing is announced. -->
    <div aria-live="polite">
      <p v-if="errors.length > 0" :id="errorId" class="dp-error" :data-rv="errorId"><span v-for="(e, i) in errors" :key="i">{{ e }}{{ ' ' }}</span></p>
    </div>
    <div class="rv-vars" role="group" :aria-label="t().editor.insertInto(label)" :data-rv="`${hook}-insert`">
      <span :id="helpId" class="dp-help">{{ help ?? t().editor.insert }}</span>
      <button v-for="v in KNOWN_VARIABLES" :key="v" class="rv-ins" type="button" :disabled="disabled" @click="insert(token(v))">{{ token(v) }}</button>
      <span class="dp-help">{{ t().editor.onlyKnown }}</span>
    </div>
  </div>
</template>
