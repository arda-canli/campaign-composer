<script setup lang="ts">
// The drawer a ticket (or a state of the press) opens: one channel's messages in one state, a page at
// a time, and from a row the message's own receipt, without leaving the live screen. "Open the full
// page" goes to the inspector route. A ticket stands for a run of messages by number, not for
// particular ones, so the state switch is how a person gets to any other state of the channel.
import { computed, ref, watch } from 'vue'
import { MESSAGE_STATES, type Channel, type Counts, type MessageRow, type MessageState } from '@/api'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpDrawer from '@/components/ds/DpDrawer.vue'
import DpStatusPill from '@/components/ds/DpStatusPill.vue'
import DpTable from '@/components/ds/DpTable.vue'
import { format } from '@/motion'
import { problemText } from '@/utils/errors'
import { shortId } from '@/utils/ids'
import MessageView from '../message/MessageView.vue'
import { useMessageDetail } from '../message/useMessageDetail'
import { useMessageList, type ListTarget } from './useMessageList'

const props = defineProps<{
  campaignId: string
  /** The server's counts: what each state button says. */
  counts: Counts | null
  /** What an error code means in words; null for a code the server has not worded. */
  reasonLabel: (channel: Channel, code: string) => string | null
}>()
const target = defineModel<ListTarget | null>('target', { default: null })

const NAME: Record<Channel, string> = { sms: 'SMS', email: 'Email' }

const list = useMessageList(() => props.campaignId)
const one = useMessageDetail()
const inspecting = ref<string | null>(null)

watch(
  target,
  (t) => {
    inspecting.value = null
    one.clear()
    void list.show(t)
  },
  { immediate: true },
)

const open = computed({
  get: () => target.value !== null,
  set: (value) => {
    if (!value) target.value = null
  },
})

const title = computed(() => {
  if (inspecting.value) return `Message ${shortId(inspecting.value)}`
  const t = target.value
  if (!t) return 'Messages'
  const base = `${NAME[t.channel]} · ${t.state}`
  return t.code === undefined ? base : `${base} · ${props.reasonLabel(t.channel, t.code) ?? t.code}`
})
const pill = computed<MessageState | null>(() => (inspecting.value ? (one.detail.value?.state ?? null) : (target.value?.state ?? null)))

function pick(state: MessageState): void {
  if (target.value) target.value = { channel: target.value.channel, state }
}

function inspect(row: MessageRow): void {
  inspecting.value = row.id
  void one.load(props.campaignId, row.id)
}

function back(): void {
  inspecting.value = null
  one.clear()
}

const why = (row: MessageRow): string => (row.error_code ? (props.reasonLabel(row.channel, row.error_code) ?? row.error_code) : '')
const countOf = (state: MessageState): number | null => (target.value && props.counts ? props.counts[target.value.channel][state] : null)
</script>

<template>
  <DpDrawer v-model:open="open" :title="title" close-label="Close the list" class="lv-drawer">
    <template #status><DpStatusPill v-if="pill" :status="pill" kind="message" /></template>

    <div v-if="inspecting" data-lv="drawer-inspector" class="lv-insp">
      <DpButton variant="ghost" size="sm" data-lv="back-to-list" @click="back"><i class="dp-ico dp-ico--arrow dp-ico--sm lv-flip" aria-hidden="true"></i>Back to the list</DpButton>
      <p v-if="one.status.value === 'loading'" class="lv-quiet" role="status">Opening the receipt…</p>
      <DpBanner v-else-if="one.status.value === 'error'" tone="error" title="This message could not be opened" role="alert" data-lv="inspector-error">{{ problemText(one.error.value) }}</DpBanner>
      <MessageView v-else-if="one.detail.value" :detail="one.detail.value" compact />
    </div>

    <template v-else-if="target">
      <div v-if="target.code === undefined" class="dp-filter lv-states" role="group" aria-label="Show the messages that are" data-lv="state-filter">
        <button v-for="state in MESSAGE_STATES" :key="state" type="button" :aria-pressed="target.state === state ? 'true' : 'false'" @click="pick(state)">
          {{ state }} <b>{{ format(countOf(state) ?? 0) }}</b>
        </button>
      </div>
      <div v-else class="lv-code" data-lv="code-note">
        <p>{{ target.count === undefined ? 'Messages' : `${format(target.count)} ${target.count === 1 ? 'message' : 'messages'}` }} ended {{ target.state }} with <code>{{ target.code }}</code></p>
        <DpButton size="sm" variant="ghost" data-lv="all-in-state" @click="pick(target.state)">Every {{ target.state }} message</DpButton>
      </div>

      <p v-if="list.status.value === 'loading'" class="lv-quiet" role="status">Loading the messages…</p>
      <DpBanner v-else-if="list.status.value === 'error'" tone="error" title="The list could not be read" role="alert" data-lv="list-error">
        {{ problemText(list.error.value) }}
        <template #actions><DpButton size="sm" data-lv="list-retry" @click="list.show(target)">Try again</DpButton></template>
      </DpBanner>
      <p v-else-if="list.rows.value.length === 0" class="lv-none" data-lv="none">
        <template v-if="target.code === undefined">No {{ NAME[target.channel] }} message is {{ target.state }} right now.</template>
        <template v-else>No {{ NAME[target.channel] }} message ended {{ target.state }} with {{ target.code }}.</template>
      </p>
      <template v-else>
        <DpTable compact :caption="`${NAME[target.channel]} messages that are ${target.state}, newest first`" class="lv-msgs">
          <template #head>
            <tr><th scope="col">Recipient</th><th scope="col">State</th><th scope="col" class="is-num">Attempts</th><th scope="col">Why</th></tr>
          </template>
          <tr v-for="row in list.rows.value" :key="row.id" class="lv-msg" data-lv="msg-row" @click="inspect(row)">
            <td>
              <button type="button" class="lv-rowbtn" :aria-label="`Open the receipt of ${row.first_name}, ${row.to}`">{{ row.first_name }}</button>
              <span class="dp-mask lv-to">{{ row.to }}</span>
            </td>
            <td><DpStatusPill :status="row.state" kind="message" /></td>
            <td class="is-num" data-lv="attempts">{{ row.attempts }}</td>
            <td class="lv-why">{{ why(row) }}</td>
          </tr>
        </DpTable>
        <div v-if="list.next.value !== null" class="lv-more">
          <span v-if="list.moreError.value" class="lv-more__err" role="alert">{{ problemText(list.moreError.value) }}</span>
          <DpButton size="sm" :loading="list.loadingMore.value" data-lv="more" @click="list.more()">Show more</DpButton>
        </div>
      </template>
    </template>

    <template v-if="inspecting" #footer>
      <DpButton :to="{ name: 'message', params: { id: campaignId, mid: inspecting } }" data-lv="full-page">Open the full page<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></DpButton>
      <DpButton variant="ghost" data-dp-close>Close</DpButton>
    </template>
  </DpDrawer>
</template>
