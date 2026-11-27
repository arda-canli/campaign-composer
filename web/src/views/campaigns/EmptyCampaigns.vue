<script setup lang="ts">
import { RouterLink } from 'vue-router'
import DpButton from '@/components/ds/DpButton.vue'
import DpEmpty from '@/components/ds/DpEmpty.vue'
import { EXAMPLE_BRIEFS } from './examples'
</script>

<template>
  <section class="pg-empty" aria-label="First campaign">
    <DpEmpty title="No campaigns yet" body="Write one sentence about who should hear from you and why. Claude drafts the audience, the SMS and the email; you decide what goes out.">
      <template #action>
        <DpButton variant="primary" :to="{ name: 'new' }"><i class="dp-ico dp-ico--plus" aria-hidden="true"></i>New campaign</DpButton>
        <p class="dp-help">Or start from an example</p>
        <div class="pg-starts">
          <RouterLink v-for="brief in EXAMPLE_BRIEFS" :key="brief" class="dp-voice-text" lang="tr" :to="{ name: 'new', query: { brief } }">{{ brief }}</RouterLink>
        </div>
      </template>
    </DpEmpty>
  </section>
</template>
