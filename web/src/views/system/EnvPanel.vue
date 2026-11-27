<script setup lang="ts">
// Which environment this is, and what each one means. It is a statement, not a control: the
// environment is fixed when the stack starts, so nothing here switches it (U8, F6).
import { computed } from 'vue'
import type { AppInfo, ServiceStatus } from '@/api'
import DpBanner from '@/components/ds/DpBanner.vue'
import { ENV_COPY, ENVIRONMENTS, llmSentence, modeMismatches } from './model'

const props = defineProps<{ app: AppInfo | null; services: readonly ServiceStatus[] }>()

const copy = computed(() => (props.app ? ENV_COPY[props.app.environment] : null))
const mismatches = computed(() => (props.app ? modeMismatches(props.app.environment, props.services) : []))
const modeClass = (mode: string) => (mode === 'prod' ? 'dp-health--prod' : 'dp-health--mock')
</script>

<template>
  <section class="dp-card sy-envcard" aria-labelledby="sy-env-h">
    <div class="dp-card__head">
      <h2 id="sy-env-h" class="dp-card__title">Environments: what is mock and what is real</h2>
      <span class="sy-ids"><span class="dp-tag">U5</span><span class="dp-tag">U8</span><span class="dp-tag">F6</span><span class="dp-tag">D-010</span></span>
    </div>
    <p v-if="!app || !copy" class="dp-muted">We could not read the environment from the server, so this page cannot say which one it is. Check before you send anything.</p>
    <div v-else class="sy-env">
      <div class="sy-env__now">
        <span class="dp-env" :class="{ 'dp-env--uat': app.environment === 'uat' }"><b>{{ copy.badge }}</b><span>{{ copy.note }}</span></span>
        <h3>{{ copy.title }}</h3>
        <p>{{ copy.text }} {{ llmSentence(app) }}</p>
        <DpBanner v-for="m in mismatches" :key="m" tone="warning" role="alert">{{ m }}</DpBanner>
      </div>
      <div class="dp-table-wrap">
        <table class="dp-table dp-table--compact">
          <caption>The app sees the same contract in every row; only the services' mode changes.</caption>
          <thead>
            <tr><th scope="col">Setup</th><th scope="col">sms-service</th><th scope="col">email-service</th><th scope="col">Who can receive</th></tr>
          </thead>
          <tbody>
            <tr v-for="e in ENVIRONMENTS" :key="e.key" :data-env="e.key" :aria-current="e.key === app.environment ? 'true' : undefined" :class="{ 'sy-env__dim': e.key !== app.environment }">
              <th scope="row">{{ e.label }}<br /><span class="dp-muted" style="font-weight: 400">{{ e.start }}</span></th>
              <td><span class="dp-health" :class="modeClass(e.sms.mode)">{{ e.sms.mode }} <b>{{ e.sms.provider }}</b></span></td>
              <td><span class="dp-health" :class="modeClass(e.email.mode)">{{ e.email.mode }} <b>{{ e.email.provider }}</b></span></td>
              <td>{{ e.who }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </section>
</template>
