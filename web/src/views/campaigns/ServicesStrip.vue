<script setup lang="ts">
// The strip of the mock under the tiles: are the services the sends depend on up, and how deep
// is the queue. It reads the system store, which the page polls; nothing here asks the server.
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import type { ServiceStatus } from '@/api'
import { useSystemStore } from '@/stores/system'
import { clockTime } from '@/utils/time'
import { m } from './messages'

const system = useSystemStore()

interface Pill {
  name: string
  label: string
  cls: string
  title: string
}

const WATCHED = ['crm', 'sms-service', 'email-service'] as const

function pillOf(name: string, svc: ServiceStatus | undefined): Pill {
  const t = m().services
  if (!svc) return { name, label: t.notReported, cls: '', title: t.didNotReport(name) }
  const title = t.detail(name, svc.mode ?? '', Object.hasOwn(t.status, svc.status) ? t.status[svc.status]! : svc.status, svc.latency_ms)
  if (svc.status === 'down') return { name, label: t.status.down!, cls: 'dp-health--down', title }
  // The crm is ours and a mock in every environment: its mode is no news, its health is.
  if (name === 'crm') return { name, label: t.status.up!, cls: 'dp-health--up', title }
  if (svc.mode === 'prod') return { name, label: 'prod', cls: 'dp-health--prod', title }
  if (svc.mode === 'mock') return { name, label: 'mock', cls: 'dp-health--mock', title }
  return { name, label: t.status.up!, cls: 'dp-health--up', title }
}

const pills = computed<Pill[]>(() => {
  const status = system.status
  if (!status) return []
  const out = WATCHED.map((name) => pillOf(name, status.services.find((s) => s.name === name)))
  const depth = system.queueDepth
  out.push(
    depth === null
      ? { name: 'queue', label: m().services.notReported, cls: '', title: m().services.queueUnread }
      : { name: 'queue', label: m().services.jobs(depth), cls: 'dp-health--up', title: m().services.jobsTitle },
  )
  return out
})
</script>

<template>
  <div class="pg-services" :aria-label="m().services.aria">
    <span class="dp-eyebrow">{{ m().services.eyebrow }}</span>
    <template v-if="system.status">
      <span v-for="pill in pills" :key="pill.name" class="dp-health" :class="pill.cls" :title="pill.title">{{ pill.name }} <b>{{ pill.label }}</b></span>
      <span v-if="system.stale" class="pg-note">{{ m().services.lastChecked(clockTime(system.status.checked_at)) }}</span>
    </template>
    <span v-else-if="system.error" class="pg-note">{{ m().services.unreadable }}</span>
    <span v-else class="pg-note">{{ m().services.checking }}</span>
    <RouterLink :to="{ name: 'system' }">{{ m().services.healthLink }}<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></RouterLink>
  </div>
</template>
