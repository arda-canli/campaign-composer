<script setup lang="ts">
import type { QueueDepth } from '@/api'

// null is "the API could not read them": not a table of zeros, which would claim all is quiet.
defineProps<{ queues: readonly QueueDepth[] | null }>()
</script>

<template>
  <section class="dp-card sy-queues" aria-labelledby="sy-queues-h">
    <div class="dp-card__head"><h2 id="sy-queues-h" class="dp-card__title">Job queues</h2><span class="dp-card__aside">River, in postgres</span></div>
    <p v-if="queues === null" class="dp-muted">The queue depths could not be read just now. The rest of the page is unaffected.</p>
    <template v-else>
      <div class="dp-table-wrap">
        <table class="dp-table dp-table--compact">
          <caption class="dp-sr">Jobs per queue</caption>
          <thead>
            <tr>
              <th scope="col">Queue</th>
              <th scope="col" class="is-num">Available</th>
              <th scope="col" class="is-num">Running</th>
              <th scope="col" class="is-num">Retryable</th>
              <th scope="col" class="is-num">Scheduled</th>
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
        Available: waiting for a worker. Running: being sent now. Retryable: failed once and waiting to try again. Scheduled: set for a later time.
        send_sms and send_email are the send queues, one per channel, so a stalled provider cannot hold up the other.
      </p>
    </template>
  </section>
</template>
