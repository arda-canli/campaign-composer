<script setup lang="ts">
// The gallery's drawer: a native <dialog class="dp-drawer"> driven by motion.drawer, which gives
// the focus trap, Escape, the backdrop and the focus return to whatever opened it. open is a
// v-model: the screen sets it to open the drawer, and it goes back to false when the person
// closes it (the close buttons, Escape or the backdrop).
import { onBeforeUnmount, onMounted, useId, useTemplateRef, watch } from 'vue'
import { drawer, type DrawerController } from '@/motion'
import { m } from './messages'

const open = defineModel<boolean>('open', { default: false })
defineProps<{ title: string; closeLabel?: string }>()

const titleId = `dp-drawer-title-${useId()}`
const dialog = useTemplateRef<HTMLDialogElement>('dialog')
let controller: DrawerController | null = null

// The dialog's own close event is the single place the drawer reports it was closed.
function onClose() {
  open.value = false
}

onMounted(() => {
  controller = drawer(dialog.value)
  dialog.value?.addEventListener('close', onClose)
  if (open.value) controller.open()
})

watch(open, (value) => (value ? controller?.open() : controller?.close()))

onBeforeUnmount(() => {
  // Unhook first: closing below must not report to a parent that is going away.
  dialog.value?.removeEventListener('close', onClose)
  // Close it for real, so the page is not left inert behind a dialog that no longer exists,
  // and focus goes back to the opener.
  if (dialog.value?.open) dialog.value.close()
})
</script>

<template>
  <dialog ref="dialog" class="dp-drawer" :aria-labelledby="titleId">
    <div class="dp-drawer__head">
      <span :id="titleId" class="dp-drawer__title">{{ title }}</span>
      <slot name="status" />
      <button class="dp-btn dp-btn--ghost dp-btn--icon dp-btn--sm" type="button" data-dp-close :aria-label="closeLabel ?? m().close">
        <i class="dp-ico dp-ico--x" aria-hidden="true"></i>
      </button>
    </div>
    <div class="dp-drawer__body"><slot /></div>
    <div class="dp-drawer__foot">
      <slot name="footer"><button class="dp-btn dp-btn--secondary" type="button" data-dp-close>{{ m().close }}</button></slot>
    </div>
  </dialog>
</template>
