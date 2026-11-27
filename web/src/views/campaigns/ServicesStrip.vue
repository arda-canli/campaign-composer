<script setup lang="ts">
// The strip of the mock under the tiles: are the services the sends depend on up, and how deep
// is the queue. It reads the system store, which the page polls; nothing here asks the server.
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import type { ServiceStatus } from '@/api'
import { useSystemStore } from '@/stores/system'
import { clockTime } from '@/utils/time'

const system = useSystemStore()

interface Pill {
  name: string
  label: string
  cls: string
  title: string
}

const WATCHED = ['crm', 'sms-service', 'email-service'] as const

function pillOf(name: string, svc: ServiceStatus | undefined): Pill {
  if (!svc) return { name, label: 'not reported', cls: '', title: `${name} did not report` }
  const title = `${name} · ${svc.mode ? `mode ${svc.mode} · ` : ''}${svc.status} · ${svc.latency_ms} ms`
  if (svc.status === 'down') return { name, label: 'down', cls: 'dp-health--down', title }
  // The crm is ours and a mock in every environment: its mode is no news, its health is.
  if (name === 'crm') return { name, label: 'up', cls: 'dp-health--up', title }
  if (svc.mode === 'prod') return { name, label: 'prod', cls: 'dp-health--prod', title }
  if (svc.mode === 'mock') return { name, label: 'mock', cls: 'dp-health--mock', title }
  return { name, label: 'up', cls: 'dp-health--up', title }
}

const pills = computed<Pill[]>(() => {
  const status = system.status
  if (!status) return []
  const out = WATCHED.map((name) => pillOf(name, status.services.find((s) => s.name === name)))
  const depth = system.queueDepth
  out.push(
    depth === null
      ? { name: 'queue', label: 'not reported', cls: '', title: 'The queue depth could not be read' }
      : { name: 'queue', label: `${depth} ${depth === 1 ? 'job' : 'jobs'}`, cls: 'dp-health--up', title: 'Jobs waiting or running, over all queues' },
  )
  return out
})
</script>

<template>
  <div class="pg-services" aria-label="Service health">
    <span class="dp-eyebrow">Services</span>
    <template v-if="system.status">
      <span v-for="pill in pills" :key="pill.name" class="dp-health" :class="pill.cls" :title="pill.title">{{ pill.name }} <b>{{ pill.label }}</b></span>
      <span v-if="system.stale" class="pg-note">last checked {{ clockTime(system.status.checked_at) }}</span>
    </template>
    <span v-else-if="system.error" class="pg-note">Service health could not be read just now.</span>
    <span v-else class="pg-note">checking…</span>
    <RouterLink :to="{ name: 'system' }">Health and metrics<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></RouterLink>
  </div>
</template>
