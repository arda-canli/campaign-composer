<script setup lang="ts">
// The Health screen (the approved mock app-system.html; named System in the mock) on live data. It shows the stack as the
// API reports it every 3 s while the page is visible: each service's health, mode and latency,
// the pacer, the queues, and which environment this is. Figures the API does not carry (the
// mock's throughput, percentiles and counters) are not here; a station shows what it was told.
import { computed, onMounted } from 'vue'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import { reduced } from '@/motion'
import { useAppStore } from '@/stores/app'
import { useSystemStore } from '@/stores/system'
import { problemText } from '@/utils/errors'
import { usePolling } from '@/utils/polling'
import { clockTime } from '@/utils/time'
import { EDGE_ENDS } from './system/edges'
import EnvPanel from './system/EnvPanel.vue'
import { buildStations, edgeFlags } from './system/model'
import QueuePanel from './system/QueuePanel.vue'
import StackMap from './system/StackMap.vue'
import './system/system.css'

const app = useAppStore()
const system = useSystemStore()

onMounted(() => void app.load())
usePolling((signal) => system.refresh(signal), 3000)

const status = computed(() => system.status)
const stations = computed(() => (status.value ? buildStations(app.info, status.value) : []))

const flags = computed(() => (status.value ? edgeFlags(app.info, status.value, EDGE_ENDS) : {}))

// Reduced motion is read when the data changes (every poll), and the stylesheet backs it up.
const flowing = computed(() => system.sending && !reduced())

const down = computed(() => status.value?.services.filter((s) => s.status === 'down').length ?? 0)
const checked = computed(() => (status.value ? clockTime(status.value.checked_at) : ''))

const pacing = computed(() => app.info?.pacing)
const flowList = computed(() => [
  { from: 'web', to: 'api', text: 'through nginx; live status comes back over SSE' },
  { from: 'api', to: 'Claude', text: 'Messages API, tool use; none with the mock LLM' },
  { from: 'api', to: 'crm', text: 'audience tools: count, sample, find' },
  { from: 'api', to: 'postgres', text: 'message rows and their jobs, one transaction' },
  { from: 'postgres', to: 'worker', text: 'River hands out jobs' },
  { from: 'worker', to: 'crm', text: 'consent re-check before each send' },
  { from: 'worker', to: 'sms-service', text: `bearer token, Idempotency-Key${pacing.value ? `, capped at ${pacing.value.sms_per_sec}/s` : ''}` },
  { from: 'worker', to: 'email-service', text: `the same contract${pacing.value ? `, its own cap of ${pacing.value.email_per_sec}/s` : ''}` },
  { from: 'sms-service', to: 'api', text: 'HMAC-signed delivery reports', cb: true },
  { from: 'email-service', to: 'api', text: 'HMAC-signed delivery reports', cb: true },
  { from: 'sms-service', to: 'Twilio', text: 'prod mode only' },
  { from: 'email-service', to: 'Resend', text: 'UAT and prod' },
])
</script>

<template>
  <div class="dp-pagehead">
    <div>
      <p class="dp-eyebrow">Health</p>
      <h1 class="dp-pagehead__title" style="margin-top: 6px">Every service, its health and its mode</h1>
      <p class="dp-pagehead__sub">The stack as it runs right now. The numbers are live: they are read again every 3 seconds while this page is open and visible.</p>
    </div>
    <div v-if="status" class="dp-pagehead__actions">
      <span v-if="down === 0" class="dp-health dp-health--up">all services <b>up</b></span>
      <span v-else class="dp-health dp-health--down">{{ down }} {{ down === 1 ? 'service' : 'services' }} <b>down</b></span>
    </div>
  </div>

  <DpBanner v-if="!status && system.error" tone="error" title="We could not read the system status" role="alert" class="app-banner">
    {{ problemText(system.error) }}
    <template #actions>
      <DpButton size="sm" @click="system.refresh()"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Retry</DpButton>
    </template>
  </DpBanner>

  <p v-else-if="!status" class="sy-loading" role="status">Reading the stack…</p>

  <div v-else class="sy">
    <section class="dp-stage sy-plane" aria-labelledby="sy-map-h">
      <div class="sy-plane__head">
        <h2 id="sy-map-h" class="dp-h2">The stack</h2>
        <p id="sy-map-note">Solid: requests. Green dashes: signed delivery reports. Checked {{ checked }}.</p>
        <p v-if="system.stale" class="sy-stale" role="status">Could not refresh just now · last checked {{ checked }}; showing the last values.</p>
      </div>
      <StackMap :stations="stations" :flags="flags" :flowing="flowing" />
      <ol class="sy-flows" aria-label="Flows between services">
        <li v-for="(flow, i) in flowList" :key="i" :class="{ 'is-cb': flow.cb }">
          <span>{{ i + 1 }}</span><span><b>{{ flow.from }} → {{ flow.to }}</b> · {{ flow.text }}</span>
        </li>
      </ol>
    </section>

    <QueuePanel :queues="status.queues" />

    <EnvPanel :app="app.info" :services="status.services" />

    <div class="sy-two">
      <section class="dp-card" aria-labelledby="sy-talk-h">
        <div class="dp-card__head"><h2 id="sy-talk-h" class="dp-card__title">How the app talks to its services</h2><span class="sy-ids"><span class="dp-tag">U6</span><span class="dp-tag">S2</span></span></div>
        <div class="sy-rules">
          <p class="sy-rule"><i class="dp-ico dp-ico--lock" aria-hidden="true"></i><span><b>Internal network.</b> Only web publishes a port. api, crm, worker, both services and postgres can't be reached from outside.</span></p>
          <p class="sy-rule"><i class="dp-ico dp-ico--lock" aria-hidden="true"></i><span><b>A bearer token per service</b> on every call in, the way Twilio and Resend authenticate callers. Anything else gets 401. mTLS is the production upgrade.</span></p>
          <p class="sy-rule"><i class="dp-ico dp-ico--check" aria-hidden="true"></i><span><b>One message per request</b> over keep-alive, with <code>Idempotency-Key = uuid5(campaign · recipient · channel)</code>, which is also the message id.</span></p>
          <p class="sy-rule"><i class="dp-ico dp-ico--clock" aria-hidden="true"></i><span><b>202 at once</b>, status later. A repeated key gets the original 202 back and nothing is sent. 429 pauses the whole channel for <code>Retry-After</code>; 5xx and timeouts retry with backoff and jitter; 422 fails.</span></p>
          <p class="sy-rule"><i class="dp-ico dp-ico--check" aria-hidden="true"></i><span><b>Signed delivery reports.</b> <code>X-Signature: t=…,v1=HMAC-SHA256(secret, t.body)</code>. Older than 5 minutes or a bad signature: rejected. Each <code>event_id</code> is applied once; states only move forward.</span></p>
        </div>
      </section>

      <section class="dp-card" aria-labelledby="sy-metrics-h">
        <div class="dp-card__head"><h2 id="sy-metrics-h" class="dp-card__title">Health and metrics endpoints</h2><span class="sy-ids"><span class="dp-tag">T1</span></span></div>
        <p class="dp-muted" style="margin-bottom: 10px">Every service serves the same three endpoints on its own internal port. They are listed here, not called from this page.</p>
        <div class="sy-ep">
          <code>GET /healthz</code> <span class="dp-help">alive</span>
          <code>GET /readyz</code> <span class="dp-help">its database and queue answer</span>
          <code>GET /metrics</code> <span class="dp-help">Prometheus text</span>
        </div>
        <p class="dp-help" style="margin-top: 10px">Logs are JSON with request and campaign ids; phone numbers and emails are masked.</p>
      </section>
    </div>
  </div>
</template>
