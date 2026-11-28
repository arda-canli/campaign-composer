<script setup lang="ts">
// The Health screen (the approved mock app-system.html; named System in the mock) on live data. It shows the stack as the
// API reports it every 3 s while the page is visible: each service's health, mode and latency,
// the pacer, the queues, and which environment this is. Figures the API does not carry (the
// mock's throughput, percentiles and counters) are not here; a station shows what it was told.
import { computed, onMounted } from 'vue'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import { common } from '@/i18n'
import { reduced } from '@/motion'
import { useAppStore } from '@/stores/app'
import { useSystemStore } from '@/stores/system'
import { problemText } from '@/utils/errors'
import { usePolling } from '@/utils/polling'
import { clockTime } from '@/utils/time'
import { EDGE_ENDS } from './system/edges'
import { m } from './system/messages'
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
const flowList = computed(() => {
  const f = m().flows
  return [
    { from: 'web', to: 'api', text: f.web },
    { from: 'api', to: 'Claude', text: f.claude },
    { from: 'api', to: 'crm', text: f.crm },
    { from: 'api', to: 'postgres', text: f.postgres },
    { from: 'postgres', to: 'worker', text: f.river },
    { from: 'worker', to: 'crm', text: f.consent },
    { from: 'worker', to: 'sms-service', text: f.sms(pacing.value?.sms_per_sec ?? null) },
    { from: 'worker', to: 'email-service', text: f.email(pacing.value?.email_per_sec ?? null) },
    { from: 'sms-service', to: 'api', text: f.reports, cb: true },
    { from: 'email-service', to: 'api', text: f.reports, cb: true },
    { from: 'sms-service', to: 'Twilio', text: f.twilio },
    { from: 'email-service', to: 'Resend', text: f.resend },
  ]
})
</script>

<template>
  <div class="dp-pagehead">
    <div>
      <p class="dp-eyebrow">{{ m().page.eyebrow }}</p>
      <h1 class="dp-pagehead__title" style="margin-top: 6px">{{ m().page.title }}</h1>
      <p class="dp-pagehead__sub">{{ m().page.sub }}</p>
    </div>
    <div v-if="status" class="dp-pagehead__actions">
      <span v-if="down === 0" class="dp-health dp-health--up">{{ m().page.allServices }} <b>{{ m().page.up }}</b></span>
      <span v-else class="dp-health dp-health--down">{{ m().page.servicesDown(down) }} <b>{{ m().page.down }}</b></span>
    </div>
  </div>

  <DpBanner v-if="!status && system.error" tone="error" :title="m().page.loadFailed" role="alert" class="app-banner">
    {{ problemText(system.error) }}
    <template #actions>
      <DpButton size="sm" @click="system.refresh()"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>{{ common().retry }}</DpButton>
    </template>
  </DpBanner>

  <p v-else-if="!status" class="sy-loading" role="status">{{ m().page.loading }}</p>

  <div v-else class="sy">
    <section class="dp-stage sy-plane" aria-labelledby="sy-map-h">
      <div class="sy-plane__head">
        <h2 id="sy-map-h" class="dp-h2">{{ m().page.theStack }}</h2>
        <p id="sy-map-note">{{ m().page.legend(checked) }}</p>
        <p v-if="system.stale" class="sy-stale" role="status">{{ m().page.stale(checked) }}</p>
      </div>
      <StackMap :stations="stations" :flags="flags" :flowing="flowing" />
      <ol class="sy-flows" :aria-label="m().page.flowsAria">
        <li v-for="(flow, i) in flowList" :key="i" :class="{ 'is-cb': flow.cb }">
          <span>{{ i + 1 }}</span><span><b>{{ flow.from }} → {{ flow.to }}</b> · {{ flow.text }}</span>
        </li>
      </ol>
    </section>

    <QueuePanel :queues="status.queues" />

    <EnvPanel :app="app.info" :services="status.services" />

    <div class="sy-two">
      <section class="dp-card" aria-labelledby="sy-talk-h">
        <div class="dp-card__head"><h2 id="sy-talk-h" class="dp-card__title">{{ m().talk.title }}</h2><span class="sy-ids"><span class="dp-tag">U6</span><span class="dp-tag">S2</span></span></div>
        <div class="sy-rules">
          <p class="sy-rule"><i class="dp-ico dp-ico--lock" aria-hidden="true"></i><span><b>{{ m().talk.network.lead }}</b> {{ m().talk.network.text }}</span></p>
          <p class="sy-rule"><i class="dp-ico dp-ico--lock" aria-hidden="true"></i><span><b>{{ m().talk.token.lead }}</b> {{ m().talk.token.text }}</span></p>
          <p class="sy-rule"><i class="dp-ico dp-ico--check" aria-hidden="true"></i><span><b>{{ m().talk.message.lead }}</b> {{ m().talk.message.before }} <code>Idempotency-Key = uuid5(campaign · recipient · channel)</code>{{ m().talk.message.after }}</span></p>
          <p class="sy-rule"><i class="dp-ico dp-ico--clock" aria-hidden="true"></i><span><b>{{ m().talk.accepted.lead }}</b>{{ m().talk.accepted.text }} <code>Retry-After</code>{{ m().talk.accepted.after }}</span></p>
          <p class="sy-rule"><i class="dp-ico dp-ico--check" aria-hidden="true"></i><span><b>{{ m().talk.signed.lead }}</b> <code>X-Signature: t=…,v1=HMAC-SHA256(secret, t.body)</code>{{ m().talk.signed.between }} <code>event_id</code> {{ m().talk.signed.after }}</span></p>
        </div>
      </section>

      <section class="dp-card" aria-labelledby="sy-metrics-h">
        <div class="dp-card__head"><h2 id="sy-metrics-h" class="dp-card__title">{{ m().endpoints.title }}</h2><span class="sy-ids"><span class="dp-tag">T1</span></span></div>
        <p class="dp-muted" style="margin-bottom: 10px">{{ m().endpoints.intro }}</p>
        <div class="sy-ep">
          <code>GET /healthz</code> <span class="dp-help">{{ m().endpoints.alive }}</span>
          <code>GET /readyz</code> <span class="dp-help">{{ m().endpoints.ready }}</span>
          <code>GET /metrics</code> <span class="dp-help">{{ m().endpoints.metrics }}</span>
        </div>
        <p class="dp-help" style="margin-top: 10px">{{ m().endpoints.logs }}</p>
      </section>
    </div>
  </div>
</template>
