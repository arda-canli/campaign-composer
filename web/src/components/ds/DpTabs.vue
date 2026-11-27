<script setup lang="ts">
// The gallery's tabs. The tablist is wired by motion.tabs (click, arrows, Home/End, roving
// tabindex, aria-selected, the panels' hidden); this component renders the markup, keeps the
// selected tab in sync with v-model and reports a change.
import { computed, onMounted, ref, useId, useTemplateRef, watch } from 'vue'
import { tabs as wireTabs, type TabChangeDetail, type TabsController } from '@/motion'

interface Tab {
  id: string
  label: string
  /** A small tag after the label, e.g. "extra". */
  tag?: string
}

const props = defineProps<{ modelValue?: string; tabs: readonly Tab[]; label: string }>()
const emit = defineEmits<{ 'update:modelValue': [id: string]; change: [detail: { id: string; index: number }] }>()

const uid = useId()
const tabId = (t: Tab) => `dp-tab-${uid}-${t.id}`
const panelId = (t: Tab) => `dp-tabpanel-${uid}-${t.id}`

const startIndex = () => Math.max(0, props.tabs.findIndex((t) => t.id === props.modelValue))
const selected = ref(startIndex())

watch(
  () => props.modelValue,
  () => {
    const i = props.tabs.findIndex((t) => t.id === props.modelValue)
    if (i >= 0 && i !== selected.value) {
      selected.value = i
      controller?.select(i)
    }
  },
)

const list = useTemplateRef<HTMLElement>('list')
let controller: TabsController | null = null
// A different set of tabs is a different tablist element (the key), wired again after it renders.
const listKey = computed(() => props.tabs.map((t) => t.id).join('|'))

function onTabChange(event: Event) {
  const { index } = (event as CustomEvent<TabChangeDetail>).detail
  if (index === selected.value) return // the echo of our own select()
  selected.value = index
  const tab = props.tabs[index]
  if (!tab) return
  emit('update:modelValue', tab.id)
  emit('change', { id: tab.id, index })
}

function wire() {
  controller = wireTabs(list.value)
  // After wiring: motion.tabs announces the tab it starts on, which is not a change.
  list.value?.addEventListener('dp:tabchange', onTabChange)
}

onMounted(wire)
// After the DOM update, so the new tablist element is there to wire.
watch(
  listKey,
  () => {
    selected.value = Math.min(selected.value, Math.max(0, props.tabs.length - 1))
    wire()
  },
  { flush: 'post' },
)
</script>

<template>
  <div>
    <div :key="listKey" ref="list" class="dp-tabs" role="tablist" :aria-label="label">
      <button
        v-for="(t, i) in tabs"
        :id="tabId(t)"
        :key="t.id"
        class="dp-tab"
        role="tab"
        type="button"
        :aria-controls="panelId(t)"
        :aria-selected="i === selected ? 'true' : 'false'"
        :tabindex="i === selected ? 0 : -1"
      >
        {{ t.label }}<template v-if="t.tag">{{ ' ' }}<span class="dp-tag">{{ t.tag }}</span></template>
      </button>
    </div>
    <div v-for="(t, i) in tabs" :id="panelId(t)" :key="t.id" class="dp-tabpanel" role="tabpanel" :aria-labelledby="tabId(t)" :hidden="i !== selected">
      <slot :name="`panel-${t.id}`" />
    </div>
  </div>
</template>
