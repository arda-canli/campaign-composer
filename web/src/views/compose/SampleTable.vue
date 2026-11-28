<script setup lang="ts">
// A few of the people the saved rule reaches, as the crm masks them. The caption counts them against
// the audience; a person's channels show what they agreed to (A2), a withdrawn one struck through.
import type { Sample } from '@/api'
import DpTable from '@/components/ds/DpTable.vue'
import { common } from '@/i18n'
import { format } from '@/motion'
import { m } from './messages'

defineProps<{ sample: Sample; total: number }>()
</script>

<template>
  <DpTable class="cp-sample" data-cp="sample" compact :caption="m().sample.caption(sample.customers.length, format(total))">
    <template #head>
      <tr><th scope="col">{{ m().sample.customer }}</th><th scope="col">{{ m().sample.district }}</th><th scope="col">{{ m().sample.phone }}</th><th scope="col">{{ m().sample.email }}</th><th scope="col">{{ m().sample.consent }}</th></tr>
    </template>
    <tr v-for="(c, i) in sample.customers" :key="i">
      <td lang="tr">{{ c.first_name }} {{ c.last_initial }}.</td>
      <td lang="tr">{{ c.district ?? '—' }}</td>
      <td class="dp-mask">{{ c.phone }}</td>
      <td class="dp-mask">{{ c.email }}</td>
      <td>
        <span class="cp-c" :class="{ 'is-off': !c.sms_consent }"><span class="dp-check" :class="{ 'dp-check--pending': !c.sms_consent }" aria-hidden="true"></span>{{ common().channel.sms }}<span v-if="!c.sms_consent" class="dp-sr">{{ m().sample.noConsent }}</span></span>{{ ' ' }}
        <span class="cp-c" :class="{ 'is-off': !c.email_consent }"><span class="dp-check" :class="{ 'dp-check--pending': !c.email_consent }" aria-hidden="true"></span>{{ common().channel.email }}<span v-if="!c.email_consent" class="dp-sr">{{ m().sample.noConsent }}</span></span>
      </td>
    </tr>
  </DpTable>
</template>
