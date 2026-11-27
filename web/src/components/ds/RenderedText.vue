<script setup lang="ts">
// A template rendered for a sample customer, for the previews: text and known values as plain
// text (that is what the recipient reads), and a variable with no value, or an unknown one, as
// its token so the marketer sees what is missing. Always text nodes, never markup.
import { computed } from 'vue'
import DpVar from './DpVar.vue'
import { segments } from './template'

const props = defineProps<{ template: string; vars?: Readonly<Record<string, string>> }>()
const parts = computed(() => segments(props.template, props.vars))
</script>

<template>
  <template v-for="(p, i) in parts" :key="i">
    <template v-if="p.kind === 'text'">{{ p.text }}</template>
    <template v-else-if="p.kind === 'var' && p.value !== undefined">{{ p.value }}</template>
    <DpVar v-else :name="p.name" :value="p.kind === 'var' ? p.value : undefined" />
  </template>
</template>
