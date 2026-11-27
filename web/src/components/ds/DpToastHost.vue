<script setup lang="ts">
// The one place toasts appear: a polite live region at the bottom right. It is mounted once, in
// the shell, so the region already exists when the first toast arrives (a region that appears
// together with its first message is often not announced). useToast() puts the toasts into it
// through motion.toast, which finds the region by its class; Vue never renders its children.
</script>

<template>
  <div class="dp-toasts" role="status" aria-live="polite"></div>
</template>
