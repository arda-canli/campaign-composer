<script setup lang="ts">
// People, not messages (D-026): how many customers the campaign targeted, reached with a send and delivered to, each
// counted once whatever the number of messages. Beside it, for a campaign that was scheduled, what the audience was
// estimated to be when it was scheduled and what was counted when it started.
import type { Estimate, PeopleFigures } from './people'

defineProps<{ people: PeopleFigures; estimate: Estimate | null }>()
</script>

<template>
  <section class="rp-people" aria-labelledby="rp-people-h" data-rp="people">
    <h2 id="rp-people-h" class="rp-people__head" data-rp="people-head">{{ people.head }}</h2>
    <ul class="rp-people__nums">
      <li data-rp="people-targeted">{{ people.targeted }}</li>
      <li data-rp="people-sent">{{ people.sent }}</li>
      <li data-rp="people-delivered">{{ people.delivered }}</li>
    </ul>
    <p class="rp-people__note" data-rp="people-note">One person with an SMS and an email is one person here and two messages in the numbers above.</p>
    <div v-if="estimate" class="rp-people__estimate" data-rp="estimate">
      <p>{{ estimate.line }}</p>
      <p v-if="estimate.channels" data-rp="estimate-channels">{{ estimate.channels }}</p>
    </div>
  </section>
</template>
