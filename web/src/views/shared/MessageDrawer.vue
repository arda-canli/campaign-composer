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
import { common, locale, stateLabel } from '@/i18n'
import { format } from '@/motion'
import { problemText } from '@/utils/errors'
import { shortId } from '@/utils/ids'
import MessageView from '../message/MessageView.vue'
import { useMessageDetail } from '../message/useMessageDetail'
import { m, reasonText } from './messages'
import { useMessageList, type ListTarget } from './useMessageList'

const props = defineProps<{
  campaignId: string
  /** The server's counts: what each state button says. */
  counts: Counts | null
  /** What an error code means in words; null for a code the server has not worded. */
  reasonLabel: (channel: Channel, code: string) => string | null
}>()
const target = defineModel<ListTarget | null>('target', { default: null })

const NAME = (c: Channel): string => common().channel[c]
const STATE = (s: MessageState): string => stateLabel('message', s)

// The server words a code in English; Turkish chooses its own sentence by the code, and keeps the server's for a code it does not know.
function reasonOf(channel: Channel, code: string): string | null {
  const label = props.reasonLabel(channel, code)
  return label === null ? (locale() === 'tr' ? reasonText(code, code) : null) : reasonText(code, label)
}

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
  if (inspecting.value) return m().drawer.message(shortId(inspecting.value))
  const t = target.value
  if (!t) return m().drawer.messages
  const base = `${NAME(t.channel)} · ${STATE(t.state)}`
  return t.code === undefined ? base : `${base} · ${reasonOf(t.channel, t.code) ?? t.code}`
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

const why = (row: MessageRow): string => (row.error_code ? (reasonOf(row.channel, row.error_code) ?? row.error_code) : '')
const countOf = (state: MessageState): number | null => (target.value && props.counts ? props.counts[target.value.channel][state] : null)
</script>

<template>
  <DpDrawer v-model:open="open" :title="title" :close-label="m().drawer.closeList" class="lv-drawer">
    <template #status><DpStatusPill v-if="pill" :status="pill" kind="message" /></template>

    <div v-if="inspecting" data-lv="drawer-inspector" class="lv-insp">
      <DpButton variant="ghost" size="sm" data-lv="back-to-list" @click="back"><i class="dp-ico dp-ico--arrow dp-ico--sm lv-flip" aria-hidden="true"></i>{{ m().drawer.back }}</DpButton>
      <p v-if="one.status.value === 'loading'" class="lv-quiet" role="status">{{ m().drawer.opening }}</p>
      <DpBanner v-else-if="one.status.value === 'error'" tone="error" :title="m().drawer.cannotOpen" role="alert" data-lv="inspector-error">{{ problemText(one.error.value) }}</DpBanner>
      <MessageView v-else-if="one.detail.value" :detail="one.detail.value" compact />
    </div>

    <template v-else-if="target">
      <div v-if="target.code === undefined" class="dp-filter lv-states" role="group" :aria-label="m().drawer.showThat" data-lv="state-filter">
        <button v-for="state in MESSAGE_STATES" :key="state" type="button" :aria-pressed="target.state === state ? 'true' : 'false'" @click="pick(state)">
          {{ STATE(state) }} <b>{{ format(countOf(state) ?? 0) }}</b>
        </button>
      </div>
      <div v-else class="lv-code" data-lv="code-note">
        <p>{{ m().drawer.codeNote(target.count === undefined ? null : m().drawer.messageCount(target.count, format(target.count)), STATE(target.state)) }}<code>{{ target.code }}</code></p>
        <DpButton size="sm" variant="ghost" data-lv="all-in-state" @click="pick(target.state)">{{ m().drawer.every(STATE(target.state)) }}</DpButton>
      </div>

      <p v-if="list.status.value === 'loading'" class="lv-quiet" role="status">{{ m().drawer.loading }}</p>
      <DpBanner v-else-if="list.status.value === 'error'" tone="error" :title="m().drawer.listError" role="alert" data-lv="list-error">
        {{ problemText(list.error.value) }}
        <template #actions><DpButton size="sm" data-lv="list-retry" @click="list.show(target)">{{ m().drawer.tryAgain }}</DpButton></template>
      </DpBanner>
      <p v-else-if="list.rows.value.length === 0" class="lv-none" data-lv="none">
        <template v-if="target.code === undefined">{{ m().drawer.noneInState(NAME(target.channel), STATE(target.state)) }}</template>
        <template v-else>{{ m().drawer.noneWithCode(NAME(target.channel), STATE(target.state), target.code) }}</template>
      </p>
      <template v-else>
        <DpTable compact :caption="m().drawer.caption(NAME(target.channel), STATE(target.state))" class="lv-msgs">
          <template #head>
            <tr><th scope="col">{{ m().drawer.recipient }}</th><th scope="col">{{ m().drawer.state }}</th><th scope="col" class="is-num">{{ m().drawer.attempts }}</th><th scope="col">{{ m().drawer.why }}</th></tr>
          </template>
          <tr v-for="row in list.rows.value" :key="row.id" class="lv-msg" data-lv="msg-row" @click="inspect(row)">
            <td>
              <button type="button" class="lv-rowbtn" :aria-label="m().drawer.openReceipt(row.first_name, row.to)">{{ row.first_name }}</button>
              <span class="dp-mask lv-to">{{ row.to }}</span>
            </td>
            <td><DpStatusPill :status="row.state" kind="message" /></td>
            <td class="is-num" data-lv="attempts">{{ row.attempts }}</td>
            <td class="lv-why">{{ why(row) }}</td>
          </tr>
        </DpTable>
        <div v-if="list.next.value !== null" class="lv-more">
          <span v-if="list.moreError.value" class="lv-more__err" role="alert">{{ problemText(list.moreError.value) }}</span>
          <DpButton size="sm" :loading="list.loadingMore.value" data-lv="more" @click="list.more()">{{ m().drawer.more }}</DpButton>
        </div>
      </template>
    </template>

    <template v-if="inspecting" #footer>
      <DpButton :to="{ name: 'message', params: { id: campaignId, mid: inspecting } }" data-lv="full-page">{{ m().drawer.fullPage }}<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></DpButton>
      <DpButton variant="ghost" data-dp-close>{{ common().close }}</DpButton>
    </template>
  </DpDrawer>
</template>
