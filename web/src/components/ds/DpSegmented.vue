<script setup lang="ts">
// The gallery's segmented control: a small group of buttons where one is pressed ("Preview as",
// a channel switch). Arrow keys move and pick, Home/End jump, and the group is one tab stop.
import { computed, useTemplateRef } from 'vue'

interface Option {
  value: string
  label: string
  lang?: string
}

const props = defineProps<{ modelValue: string; options: readonly Option[]; label: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const buttons = useTemplateRef<HTMLButtonElement[]>('buttons')

const selected = computed(() => props.options.findIndex((o) => o.value === props.modelValue))
// With nothing pressed the first button is the way in, so the group is never unreachable.
const stop = computed(() => (selected.value >= 0 ? selected.value : 0))

function pick(index: number, focus: boolean) {
  const option = props.options[index]
  if (!option) return
  if (focus) buttons.value?.[index]?.focus()
  if (option.value !== props.modelValue) emit('update:modelValue', option.value)
}

function onKeydown(event: KeyboardEvent, index: number) {
  const last = props.options.length - 1
  const to =
    event.key === 'ArrowRight' || event.key === 'ArrowDown'
      ? (index + 1) % (last + 1)
      : event.key === 'ArrowLeft' || event.key === 'ArrowUp'
        ? (index + last) % (last + 1)
        : event.key === 'Home'
          ? 0
          : event.key === 'End'
            ? last
            : null
  if (to === null) return
  event.preventDefault()
  pick(to, true)
}
</script>

<template>
  <div class="dp-segmented" role="group" :aria-label="label">
    <button
      v-for="(option, i) in options"
      ref="buttons"
      :key="option.value"
      type="button"
      :aria-pressed="option.value === modelValue ? 'true' : 'false'"
      :tabindex="i === stop ? 0 : -1"
      :lang="option.lang"
      @click="pick(i, false)"
      @keydown="onKeydown($event, i)"
    >
      {{ option.label }}
    </button>
  </div>
</template>
