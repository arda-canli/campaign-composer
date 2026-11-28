<script setup lang="ts">
// A labelled control of the design system: label, input, textarea or select, help and an
// error. Everything the control needs for assistive tech is wired here once: the label's for/id,
// aria-describedby for the help and the error, and aria-invalid.
import { computed, useAttrs, useId } from 'vue'

defineOptions({ inheritAttrs: false })

const props = withDefaults(
  defineProps<{
    modelValue: string
    label: string
    as?: 'input' | 'textarea' | 'select'
    /** The brief's own look: a big upright serif textarea on frosted paper. */
    voice?: boolean
    type?: string
    rows?: number
    help?: string
    error?: string
    lang?: string
    id?: string
  }>(),
  { as: 'input', type: 'text' },
)
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const attrs = useAttrs()
const generated = useId()
const controlId = computed(() => props.id ?? `dp-field-${generated}`)
const helpId = computed(() => `${controlId.value}-help`)
const errorId = computed(() => `${controlId.value}-err`)

const slots = defineSlots<{ default?(): unknown; counter?(): unknown; help?(): unknown; error?(): unknown }>()
const hasHelp = computed(() => !!props.help || !!slots.help)
const hasError = computed(() => !!props.error || !!slots.error)

// Read the error first, then the help: what is wrong matters before how to do it right.
const describedBy = computed(() => [hasError.value && errorId.value, hasHelp.value && helpId.value].filter(Boolean).join(' ') || undefined)

const controlClass = computed(() => (props.as === 'select' ? 'dp-select' : props.as === 'textarea' ? (props.voice ? 'dp-voice' : 'dp-textarea') : 'dp-input'))

// class and style belong to the wrapper; everything else (placeholder, maxlength, autocomplete…) to the control.
const controlAttrs = computed(() => {
  const { class: _class, style: _style, ...rest } = attrs
  return rest
})

function onInput(event: Event) {
  emit('update:modelValue', (event.target as HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement).value)
}
</script>

<template>
  <div class="dp-field" :class="attrs.class" :style="attrs.style as never">
    <label class="dp-label" :for="controlId">{{ label }}<template v-if="slots.counter">{{ ' ' }}<span class="dp-label__aside"><slot name="counter" /></span></template></label>
    <component
      :is="as"
      v-bind="controlAttrs"
      :id="controlId"
      :class="controlClass"
      :type="as === 'input' ? type : undefined"
      :rows="as === 'textarea' ? rows : undefined"
      :value="modelValue"
      :lang="lang"
      :aria-invalid="hasError ? 'true' : undefined"
      :aria-describedby="describedBy"
      @input="onInput"
    >
      <slot />
    </component>
    <p v-if="hasError" :id="errorId" class="dp-error"><span><slot name="error">{{ error }}</slot></span></p>
    <p v-if="hasHelp" :id="helpId" class="dp-help"><slot name="help">{{ help }}</slot></p>
  </div>
</template>
