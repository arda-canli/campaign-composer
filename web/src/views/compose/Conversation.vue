<script setup lang="ts">
// The conversation (the left column of the mock): the marketer's words, the model's routing slip
// with what the backend did to it, its message and its question, and the box that continues it.
// Each run is its own turn; the slip of a refinement starts again at call 1.
import { computed, nextTick, useId, useTemplateRef } from 'vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpField from '@/components/ds/DpField.vue'
import DpRoutingSlip from '@/components/ds/DpRoutingSlip.vue'
import { format } from '@/motion'
import { MAX_TEXT } from '@/stores/compose'
import type { RunView } from '@/stores/composeRun'
import { repairNote } from './issues'
import { runStatus } from './status'
import { slipAside, slipRows, slipTitle } from './slip'
import type { Who } from './voice'

const props = defineProps<{
  runs: readonly RunView[]
  /** The brief, shown as the first turn when the page was opened on a campaign and no run of this visit carries it. */
  briefText: string | null
  who: Who
  /** What to show beside the name of the one speaking: the model, or "scripted". */
  meta: string
  mock: boolean
  userName: string
  userInitials: string
  streaming: boolean
  stopping: boolean
  stopError: string | null
  /** A proposal exists and nothing is waiting for an answer: the box to ask for a change is there. */
  canRefine: boolean
  questionOpen: boolean
  refineText: string
  answerText: string
}>()
const emit = defineEmits<{
  'update:refineText': [value: string]
  'update:answerText': [value: string]
  refine: []
  answer: []
  stop: []
}>()

const refineBox = useTemplateRef<HTMLElement>('refine')
const ids = useId()
const asked = computed(() => (props.who === 'Claude' ? 'Claude' : props.who === 'Mock LLM' ? 'the Mock LLM' : 'the assistant'))
const last = computed(() => props.runs.at(-1) ?? null)
const showBrief = computed(() => props.briefText !== null && props.runs[0]?.kind !== 'brief')
const clock = (at: number) => new Date(at).toTimeString().slice(0, 5)
const overRefine = computed(() => Array.from(props.refineText).length > MAX_TEXT)
const overAnswer = computed(() => Array.from(props.answerText).length > MAX_TEXT)
const refineBlocked = computed(() => props.streaming || props.refineText.trim() === '' || overRefine.value)
const answerBlocked = computed(() => props.streaming || props.answerText.trim() === '' || overAnswer.value)
// What the box says to a question this page no longer has (a reload forgets it).
const lostQuestion = computed(() => props.questionOpen && last.value?.question == null)

defineExpose({
  /** Puts the cursor in the box that asks for a change (after "Ask again" has filled it). */
  async focusRefine() {
    await nextTick()
    refineBox.value?.querySelector('textarea')?.focus()
  },
})
</script>

<template>
  <aside class="cp-convo dp-cq" aria-labelledby="convo-h">
    <div class="cp-convo__h"><h2 id="convo-h" class="dp-h3">Conversation</h2><span class="dp-tag">tool loop</span></div>
    <ol class="cp-thread" aria-live="polite" aria-relevant="additions">
      <li v-if="showBrief" class="cp-turn">
        <p class="cp-who"><span class="dp-avatar dp-avatar--sm" aria-hidden="true">{{ userInitials }}</span><b>{{ userName }}</b></p>
        <p class="cp-say dp-voice-text">{{ briefText }}</p>
      </li>
      <template v-for="(run, i) in runs" :key="i">
        <li class="cp-turn">
          <p class="cp-who">
            <span class="dp-avatar dp-avatar--sm" aria-hidden="true">{{ userInitials }}</span><b>{{ userName }}</b
            ><time :datetime="new Date(run.at).toISOString()">{{ clock(run.at) }}</time>
          </p>
          <p class="cp-say dp-voice-text">{{ run.text }}</p>
        </li>
        <li v-if="run.slip.length > 0 || run.runId !== null" class="cp-turn">
          <p class="cp-who">
            <span class="cp-claude" :class="{ 'cp-claude--mock': mock }" aria-hidden="true"><i class="dp-ico dp-ico--spark dp-ico--sm"></i></span><b>{{ who }}</b
            ><span class="cp-meta">{{ meta }}</span>
          </p>
          <DpRoutingSlip :steps="slipRows(run, !(streaming && i === runs.length - 1))" :title="slipTitle(who)" :aside="slipAside(run)" />
          <p v-if="mock" class="cp-slipfoot cp-slipfoot--mock" data-cp="mock-note">A scripted stand-in is drafting; the tools, the audience count and the validation are real.</p>
          <p class="cp-slipfoot">every call validated and logged · the backend runs the tools</p>
        </li>
        <li v-for="f in run.failed" :key="`f${f.repair}`" class="cp-turn"><p class="cp-note cp-note--fix">{{ repairNote(f, who) }}</p></li>
        <li v-if="run.proposal?.audience_summary" class="cp-turn" data-cp="claude-says">
          <p class="cp-who">
            <span class="cp-claude" :class="{ 'cp-claude--mock': mock }" aria-hidden="true"><i class="dp-ico dp-ico--spark dp-ico--sm"></i></span><b>{{ who }}</b>
          </p>
          <p class="cp-reply">
            {{ run.proposal.audience_summary }}
            <span class="cp-reply__cap">{{ who }}&rsquo;s own summary. The numbers in the panels are counted by the backend.</span>
          </p>
        </li>
        <li v-if="run.question" class="cp-turn" data-cp="question">
          <p class="cp-who">
            <span class="cp-claude" :class="{ 'cp-claude--mock': mock }" aria-hidden="true"><i class="dp-ico dp-ico--spark dp-ico--sm"></i></span><b>{{ who }}</b
            ><span class="cp-meta">asks</span>
          </p>
          <p class="cp-reply cp-reply--ask">{{ run.question }}</p>
        </li>
      </template>
    </ol>

    <div v-if="streaming && last" class="cp-run">
      <span class="cp-run__status"><span class="dp-spinner" aria-hidden="true"><i></i><i></i><i></i></span><span data-cp="status" role="status">{{ runStatus(last, who, stopping) }}</span></span>
      <DpButton size="sm" :loading="stopping" :disabled="last.runId === null" @click="emit('stop')"><i class="dp-ico dp-ico--stop dp-ico--sm" aria-hidden="true"></i>Stop</DpButton>
      <span v-if="stopError" class="cp-run__err" data-cp="stop-error" role="alert">{{ stopError }}</span>
    </div>
    <p v-else-if="stopError" class="cp-run__err" data-cp="stop-error" role="alert">{{ stopError }}</p>

    <form v-if="questionOpen" class="cp-refine" data-cp="answer" novalidate @submit.prevent="emit('answer')">
      <p v-if="lostQuestion" class="dp-help">{{ who }} asked you something before this page was reloaded, and is waiting for the answer. Answer it here to go on.</p>
      <DpField
        :id="`answer-${ids}`"
        as="textarea"
        label="Your answer"
        :rows="2"
        :model-value="answerText"
        :error="overAnswer ? `The answer is more than ${format(MAX_TEXT)} characters.` : undefined"
        @update:model-value="emit('update:answerText', $event)"
      />
      <div class="cp-refine__row">
        <DpButton type="submit" variant="secondary" size="sm" :disabled="answerBlocked"><i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i>Send answer</DpButton>
      </div>
    </form>
    <form v-else-if="canRefine" ref="refine" class="cp-refine" data-cp="refine" novalidate @submit.prevent="emit('refine')">
      <DpField
        :id="`refine-${ids}`"
        as="textarea"
        :label="`Ask ${asked} to change something`"
        :rows="2"
        placeholder="For example: make the SMS shorter"
        :model-value="refineText"
        :error="overRefine ? `The request is more than ${format(MAX_TEXT)} characters.` : undefined"
        @update:model-value="emit('update:refineText', $event)"
      />
      <div class="cp-refine__row">
        <DpButton type="submit" variant="secondary" size="sm" :disabled="refineBlocked"><i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i>Send</DpButton>
        <p class="dp-help">Refinements run through the same tool loop and checks as the first draft.</p>
      </div>
    </form>
  </aside>
</template>
