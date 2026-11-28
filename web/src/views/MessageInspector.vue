<script setup lang="ts">
// The message inspector (FE6, the approved app-message.html): one message's receipt on its own page: every
// attempt with the same key, the delivery reports, the consent outcome and the text its recipient got. The
// live screen's drawer shows the same receipt (message/MessageView.vue); this is the page it links to.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import * as api from '@/api'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpStatusPill from '@/components/ds/DpStatusPill.vue'
import { common } from '@/i18n'
import { problemText } from '@/utils/errors'
import { shortId } from '@/utils/ids'
import { m } from './message/messages'
import MessageView from './message/MessageView.vue'
import { useMessageDetail } from './message/useMessageDetail'

const route = useRoute()
const one = useMessageDetail()

const id = computed(() => String(route.params.id))
const mid = computed(() => String(route.params.mid))

// The campaign's name is a courtesy for the receipt: the message is shown without it when it cannot be read.
const campaignName = ref<string | null>(null)
let seq = 0
async function loadName(campaignId: string): Promise<void> {
  const mine = ++seq
  campaignName.value = null
  try {
    const got = await api.getCampaign(campaignId)
    if (mine === seq) campaignName.value = got.name
  } catch {
    // keep the receipt as it is
  }
}

function load(): void {
  void one.load(id.value, mid.value)
  void loadName(id.value)
}
watch([id, mid], load, { immediate: true })
onBeforeUnmount(() => {
  seq++
  one.clear()
})

const detail = computed(() => one.detail.value)
const notFound = computed(() => one.status.value === 'error' && one.error.value?.status === 404)
</script>

<template>
  <div class="dp-pagehead">
    <div>
      <p class="dp-eyebrow">{{ m().inspector }}</p>
      <h1 class="dp-pagehead__title">
        <span data-lv="title">{{ m().title(shortId(mid)) }}</span>
        <DpStatusPill v-if="detail" :status="detail.state" kind="message" data-lv="pill" />
      </h1>
      <p v-if="detail" class="dp-pagehead__sub">
        <span data-lv="who">{{ common().channel[detail.channel] }} · {{ detail.first_name }} · {{ detail.to }}</span>
        <template v-if="campaignName"> · <span lang="tr" data-lv="campaign-name">{{ campaignName }}</span></template>
      </p>
      <p v-else class="dp-pagehead__sub">{{ m().intro }}</p>
    </div>
    <div class="dp-pagehead__actions">
      <DpButton size="sm" :to="{ name: 'live', params: { id } }" data-lv="back"><i class="dp-ico dp-ico--arrow dp-ico--sm msg-flip" aria-hidden="true"></i>{{ m().liveSend }}</DpButton>
    </div>
  </div>

  <p v-if="one.status.value === 'loading' || one.status.value === 'idle'" class="msg-quiet" role="status" data-lv="loading">{{ m().opening }}</p>

  <DpBanner v-else-if="notFound" tone="warning" :title="m().notFound" data-lv="not-found">
    {{ m().notFoundBody }}
    <template #actions><DpButton size="sm" :to="{ name: 'live', params: { id } }" data-lv="not-found-back">{{ m().backToLive }}</DpButton></template>
  </DpBanner>

  <DpBanner v-else-if="one.status.value === 'error'" tone="error" :title="m().cannotOpen" role="alert" data-lv="load-error">
    {{ problemText(one.error.value) }}
    <template #actions><DpButton size="sm" data-lv="load-retry" @click="load()">{{ m().tryAgain }}</DpButton></template>
  </DpBanner>

  <template v-else-if="detail">
    <MessageView :detail="detail" :campaign-name="campaignName" />
    <div class="msg-actions">
      <DpButton :to="{ name: 'live', params: { id } }">{{ m().backToLive }}</DpButton>
      <DpButton variant="ghost" :to="{ name: 'report', params: { id } }" data-lv="to-report">{{ m().campaignReport }}<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></DpButton>
    </div>
  </template>
</template>
