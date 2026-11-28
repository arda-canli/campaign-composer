<script setup lang="ts">
// What this run proves (S1, S2, A2, F5): one mark per claim, green when a number the server sent proves it and
// amber, with that number, when it does not. Under each claim is where its number comes from.
import type { Claim } from './claims'
import { m } from './messages'

defineProps<{ claims: readonly Claim[] }>()
</script>

<template>
  <div class="dp-checks rp-claims" role="group" :aria-label="m().claimsLabel" data-rp="claims">
    <span
      v-for="c in claims"
      :key="c.key"
      class="dp-checks__item rp-claim"
      :class="{ 'is-amber': !c.ok }"
      :data-rp="`claim-${c.key}`"
      :data-tone="c.ok ? 'ok' : 'amber'"
    >
      <span class="dp-check" :class="{ 'dp-check--bad': !c.ok, 'rp-check--amber': !c.ok }" aria-hidden="true"></span>
      <span class="rp-claim__body">
        <span><span class="dp-sr">{{ c.ok ? m().proven : m().notProven }}</span><span data-rp="claim-text">{{ c.text }}</span></span>
        <small data-rp="claim-source">{{ c.source }}</small>
      </span>
    </span>
  </div>
</template>
