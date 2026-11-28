<script setup lang="ts">
import { RouterLink } from 'vue-router'
import DpButton from '@/components/ds/DpButton.vue'
import DpEmpty from '@/components/ds/DpEmpty.vue'
import { EXAMPLE_BRIEFS } from './examples'
import { m } from './messages'
</script>

<template>
  <section class="pg-empty" :aria-label="m().empty.aria">
    <DpEmpty :title="m().empty.title" :body="m().empty.body">
      <template #action>
        <DpButton variant="primary" :to="{ name: 'new' }"><i class="dp-ico dp-ico--plus" aria-hidden="true"></i>{{ m().empty.newCampaign }}</DpButton>
        <p class="dp-help">{{ m().empty.example }}</p>
        <div class="pg-starts">
          <RouterLink v-for="brief in EXAMPLE_BRIEFS" :key="brief" class="dp-voice-text" lang="tr" :to="{ name: 'new', query: { brief } }">{{ brief }}</RouterLink>
        </div>
      </template>
    </DpEmpty>
  </section>
</template>
