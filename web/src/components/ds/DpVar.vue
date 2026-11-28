<script setup lang="ts">
import { computed } from 'vue'
import { m } from './messages'
import { KNOWN_VARIABLES } from './template'

// A personalisation variable as an inline token (C2). One the server would reject is shown in
// the error style, so the marketer sees the problem where it is, not only in a list.
const props = defineProps<{
  name: string
  /** What it renders to for the sample customer; the receipt tape counts characters by it. */
  value?: string
}>()

const known = computed(() => KNOWN_VARIABLES.includes(props.name))
// Built here: braces inside a template expression would be read as the end of it.
const token = computed(() => `{{${props.name}}}`)
</script>

<template>
  <span class="dp-var" :class="{ 'dp-var--invalid': !known }" :data-value="known ? value : undefined" :title="known ? undefined : m().unknownVariable">{{ token }}</span>
</template>
