<script setup lang="ts">
import type { QueueDepth } from '@/api'
import { m } from './messages'

// null is "the API could not read them": not a table of zeros, which would claim all is quiet.
defineProps<{ queues: readonly QueueDepth[] | null }>()
</script>

<template>
  <section class="dp-card sy-queues" aria-labelledby="sy-queues-h">
    <div class="dp-card__head"><h2 id="sy-queues-h" class="dp-card__title">{{ m().queues.title }}</h2><span class="dp-card__aside">{{ m().queues.aside }}</span></div>
    <p v-if="queues === null" class="dp-muted">{{ m().queues.unread }}</p>
    <template v-else>
      <div class="dp-table-wrap">
        <table class="dp-table dp-table--compact">
          <caption class="dp-sr">{{ m().queues.caption }}</caption>
          <thead>
            <tr>
              <th scope="col">{{ m().queues.queue }}</th>
              <th scope="col" class="is-num">{{ m().queues.available }}</th>
              <th scope="col" class="is-num">{{ m().queues.running }}</th>
              <th scope="col" class="is-num">{{ m().queues.retryable }}</th>
              <th scope="col" class="is-num">{{ m().queues.scheduled }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="q in queues" :key="q.name">
              <th scope="row">{{ q.name }}</th>
              <td class="is-num">{{ q.available }}</td>
              <td class="is-num">{{ q.running }}</td>
              <td class="is-num">{{ q.retryable }}</td>
              <td class="is-num">{{ q.scheduled }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="dp-help">
        {{ m().queues.help }}
        {{ m().queues.helpSend }}
      </p>
    </template>
  </section>
</template>
