<script setup lang="ts">
// The component gallery: every design-system component in each state the approved gallery mock
// shows, with a Replay button for each motion. A dev-only route (see router.ts); it is how a
// reviewer of the screens checks a component on its own.
// The production-build check (scripts/check-no-gallery.mjs) looks for this page's data-testid and route path.
import { computed, nextTick, onBeforeUnmount, ref, useTemplateRef } from 'vue'
import {
  DpBanner,
  DpButton,
  DpCircledZero,
  DpConstellation,
  DpConveyor,
  DpDieSet,
  DpDrawer,
  DpEmpty,
  DpField,
  DpFlap,
  DpMail,
  DpMeter,
  DpPhone,
  DpRoutingSlip,
  DpSegmented,
  DpSignature,
  DpSmsCounter,
  DpStamp,
  DpStatusPill,
  DpTable,
  DpTabs,
  DpTally,
  DpTape,
  DpVar,
  renderTemplate,
  segments,
  useToast,
  type TallyItem,
} from '@/components/ds'
import { counterGSM, reduced, type SlipRow } from '@/motion'
import { cancelFrame, frame, now } from '@/motion/job'
import { useStreamDemos } from './useStreamDemos'

const toast = useToast()
// Braces inside a template expression would be read as the end of it, so the token is built here.
const FIRST_NAME_TOKEN = '{{first_name}}'
const pad2 = (n: number) => (n < 10 ? `0${n}` : String(n))

// ---------------------------------------------------------------- reduced motion
const reducedPreview = ref(false)
function toggleReduced() {
  reducedPreview.value = !reducedPreview.value
  document.documentElement.toggleAttribute('data-dp-reduced', reducedPreview.value)
  if (reducedPreview.value) replayAll()
  toast.show(reducedPreview.value ? 'Reduced motion preview on: every demo shows its final state.' : 'Reduced motion preview off.', { tone: 'info', timeout: 3000 })
}
// The preview switch is on <html>, so it must not outlive this page.
onBeforeUnmount(() => {
  document.documentElement.removeAttribute('data-dp-reduced')
  cancelClock()
})

// ---------------------------------------------------------------- controls
const previewAs = ref('elif')
const NAMES = [
  { value: 'elif', label: 'Elif' },
  { value: 'mert', label: 'Mert' },
  { value: 'gul', label: 'Gülşahnur', lang: 'tr' },
]
const firstName = computed(() => NAMES.find((n) => n.value === previewAs.value)?.label ?? 'Elif')
const vars = computed(() => ({ first_name: firstName.value }))

const fieldName = ref('Sepet hatırlatma · %30')
const fieldSubject = ref('{{first_name}}, sepetin seni bekliyor: %30 indirim içeride')
const fieldBad = ref('Selam {{last_name}}, sepetindeki ürünler seni bekliyor!')
const fieldSelect = ref('elif')
const fieldAsk = ref('Make the SMS shorter')
const fieldVoice = ref("Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.")
const loading = ref(false)
function fakeWork() {
  loading.value = true
  setTimeout(() => (loading.value = false), 1500)
}

// ---------------------------------------------------------------- chips
const BASE = 4650
const FACTOR: Record<string, number> = { city: 0.46, cart: 0.74, purchase: 0.8112 }
const rules = ref([
  { key: 'city', label: 'city = İstanbul', lang: 'tr', removed: false },
  { key: 'cart', label: 'cart_add in last 30 days', removed: false },
  { key: 'purchase', label: 'no purchase in last 30 days', removed: false },
  { key: 'consent', label: 'consent: SMS / email', system: true },
])
const dieKey = ref(0)
const dieSet = useTemplateRef<InstanceType<typeof DpDieSet>>('dieSet')
const chipCount = useTemplateRef<InstanceType<typeof DpFlap>>('chipCount')
// The audience after the rules that are still in: each takes its share of the 4,650 who could be reached.
const audience = computed(() => Math.round(rules.value.reduce((n, r) => (r.removed ? n : n * (FACTOR[r.key] ?? 1)), BASE)))
const split = (n: number) => ({ sms: Math.min(n, Math.round((n * 1102) / 1284)), email: Math.min(n, Math.round((n * 968) / 1284)) })
const chipSplit = computed(() => split(audience.value))
function setRemoved(index: number, removed: boolean) {
  const rule = rules.value[index]
  if (rule) rule.removed = removed
}
function lockedToast() {
  toast.show('Consent is added by the system and checked again at send time. It cannot be removed.', { tone: 'info', title: 'Locked rule.' })
}
function replayChips() {
  rules.value.forEach((r) => (r.removed = false))
  dieKey.value++
  void nextTick(() => chipCount.value?.replay())
}

// ---------------------------------------------------------------- data
const tab = ref('sms')
const TABS = [
  { id: 'sms', label: 'SMS' },
  { id: 'email', label: 'Email' },
  { id: 'ab', label: 'A/B variant', tag: 'extra' },
]
const SAMPLE = [
  { name: 'Elif K.', where: 'Kadıköy', phone: '+90555*****67', email: 'e***@example.com', sms: true, mail: true, cart: '3 d ago' },
  { name: 'Mert A.', where: 'Beşiktaş', phone: '+90532*****14', email: 'm***@example.com', sms: true, mail: false, cart: '6 d ago' },
  { name: 'Zeynep T.', where: 'Üsküdar', phone: '+90541*****02', email: 'z***@example.com', sms: true, mail: true, cart: '11 d ago' },
  { name: 'Can D.', where: 'Şişli', phone: '+90505*****88', email: 'c***@example.com', sms: false, mail: true, cart: '19 d ago' },
  { name: 'Gülşahnur Y.', where: 'Bakırköy', phone: '+90544*****31', email: 'g***@example.com', sms: true, mail: true, cart: '27 d ago' },
]
const circlePlay = ref(true)
const tally: TallyItem[] = [
  { key: 'del', label: 'Delivered', value: 1079, tone: 'leaf' },
  { key: 'und', label: 'Undelivered', value: 14 },
  { key: 'fail', label: 'Failed', value: 9, tone: 'alarm', sub: 'invalid number' },
  { key: 'retry', label: 'Retried', value: 37, tone: 'sms', sub: '429 / 5xx' },
  { key: 'dup', label: 'Duplicates', value: 0, tone: 'leaf' },
]

// ---------------------------------------------------------------- feedback
const TOASTS = {
  info: ['Draft saved.', 'Saved'],
  warning: ['SMS channel paused for Retry-After 1 s.', '429'],
  error: ['crm is unavailable. The audience count will retry in 5 s.', 'crm down.'],
  mock: ['A scripted mock is drafting. No API key is set.', 'Mock LLM.'],
  ok: ['Approved by Elif K. · 2,070 messages queued.', 'Approved.'],
} as const
type ToastKind = keyof typeof TOASTS
const showToast = (kind: ToastKind) =>
  toast.show(TOASTS[kind][0], { tone: kind, title: TOASTS[kind][1], ...(kind === 'ok' ? { action: { label: 'Open', onClick: () => toast.show('The live view opens here.', { tone: 'info' }) } } : {}) })
const inspectorOpen = ref(false)

// ---------------------------------------------------------------- split-flaps
const flapAud = useTemplateRef<InstanceType<typeof DpFlap>>('flapAud')
const flapSms = useTemplateRef<InstanceType<typeof DpFlap>>('flapSms')
const flapSubj = useTemplateRef<InstanceType<typeof DpFlap>>('flapSubj')
const clock = ref('14:02:18')
let clockFrame = 0
function cancelClock() {
  if (clockFrame) cancelFrame(clockFrame)
  clockFrame = 0
}
// A string counts nowhere, so the clock is fed by a frame callback: twelve seconds in three.
function tickClock() {
  cancelClock()
  if (reduced()) {
    clock.value = '14:02:18'
    return
  }
  const start = now()
  const step = () => {
    const p = Math.min(1, (now() - start) / 3000)
    clock.value = `14:02:${pad2(6 + Math.floor(p * 12))}`
    clockFrame = p < 1 ? frame(step) : 0
  }
  clockFrame = frame(step)
}
function replayFlaps() {
  flapAud.value?.replay()
  flapSms.value?.replay()
  flapSubj.value?.replay()
  tickClock()
}

// ---------------------------------------------------------------- sign-off
const signKey = ref(0)
const signed = ref(true)
const sig = useTemplateRef<InstanceType<typeof DpSignature>>('sig')
const stampEl = useTemplateRef<InstanceType<typeof DpStamp>>('stampEl')
async function replaySign() {
  signed.value = false
  signKey.value++
  await nextTick()
  void sig.value?.play()
}
// The human moment: the signature finishes, then the stamp lands.
const onSigned = () => void stampEl.value?.play({ delay: 0.12 })

function replayCircle() {
  circlePlay.value = false
  void nextTick(() => (circlePlay.value = true))
}

// ---------------------------------------------------------------- stream-driven components
// In the app these follow real events (the section below plays a script at them). Each also keeps the
// mock's timed animation, for the landing and for here.
const { compose, live, composeNote, liveNote, playCompose, playLive, resetStreams } = useStreamDemos()
const REPLAY_STEPS: SlipRow[] = [
  { key: '1', tool: 'get_schema', label: 'Read the audience schema', state: 'done', ms: 300 },
  { key: '2', tool: 'count_audience', label: 'Count audience: 1,284', state: 'done', ms: 200 },
  { key: '3', tool: 'sample_customers', label: 'Sample 5 customers', state: 'done', ms: 200 },
  { key: '4', tool: 'propose_campaign', label: 'Propose campaign', state: 'done', ms: 6100, stamp: 'valid' },
]
const slipReplay = useTemplateRef<InstanceType<typeof DpRoutingSlip>>('slipReplay')
const tapeReplay = useTemplateRef<InstanceType<typeof DpTape>>('tapeReplay')
const conveyorReplay = useTemplateRef<InstanceType<typeof DpConveyor>>('conveyorReplay')
const constellationReplay = useTemplateRef<InstanceType<typeof DpConstellation>>('constellationReplay')
const replaySlip = () => void slipReplay.value?.play()
const replayTape = () => void tapeReplay.value?.play()
const replayConveyor = () => void conveyorReplay.value?.play()
const replayConstellation = () => constellationReplay.value?.replay()
const n = (v: number) => v.toLocaleString('en-US')

function replayAll() {
  replayFlaps()
  replayChips()
  void replaySign()
  replayCircle()
  replaySlip()
  replayTape()
  replayConveyor()
  replayConstellation()
}

// ---------------------------------------------------------------- SMS counter and previews
const gsmTemplate = ref('Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.')
const gsmRendered = computed(() => renderTemplate(gsmTemplate.value, vars.value))
const unknownVars = computed(() => [
  ...new Set(
    segments(gsmTemplate.value)
      .filter((s) => s.kind === 'unknown')
      .map((s) => (s.kind === 'unknown' ? s.raw : '')),
  ),
])
const gsmError = computed(() => (unknownVars.value.length ? `${unknownVars.value.join(', ')} ${unknownVars.value.length > 1 ? 'are not known variables' : 'is not a known variable'}. Use {{first_name}}.` : undefined))
const worst = computed(() => counterGSM(renderTemplate(gsmTemplate.value, { first_name: 'Gülşahnur' })).chars)

const SMS_T = 'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.'
const MAIL_BODY = 'Merhaba {{first_name}},\n\nsepetine eklediğin ürünleri unutmadık. Bugün gece yarısına kadar SEPET30 koduyla %30 indirimli tamamlayabilirsin.\n\nKeyifli alışverişler!'
const MAIL_SUBJECT = '{{first_name}}, sepetin seni bekliyor: %30 indirim içeride'
const subjChars = computed(() => counterGSM(renderTemplate(MAIL_SUBJECT, vars.value)).chars)
const smsChars = computed(() => counterGSM(renderTemplate(SMS_T, vars.value)).chars)

const sections = [
  ['gal-controls', 'Controls'],
  ['gal-pills', 'Pills'],
  ['gal-chips', 'Chips'],
  ['gal-data', 'Data'],
  ['gal-feedback', 'Feedback'],
  ['gal-flap', 'Split-flap'],
  ['gal-stamp', 'Sign-off'],
  ['gal-circle', 'Circled zero'],
  ['gal-gsm', 'SMS counter'],
  ['gal-previews', 'Previews'],
  ['gal-stream', 'Streams'],
] as const
</script>

<template>
  <div class="gal" data-testid="dev-gallery">
    <header class="gal-hero">
      <div>
        <p class="dp-eyebrow">Dev only · design system</p>
        <h1 class="dp-pagehead__title" style="margin-top: 6px">Components</h1>
        <p class="gal-note" style="max-width: 62ch">
          Every component of the Daylight Press system in each state of the approved gallery, with a Replay for every motion. This page is registered in development only; the production build has no route and no code for it.
        </p>
        <nav class="gal-toc" aria-label="Sections">
          <a v-for="[id, name] in sections" :key="id" :href="`#${id}`">{{ name }}</a>
        </nav>
      </div>
      <div class="gal-hero__ctl">
        <DpButton id="gal-reduce" variant="secondary" size="sm" :aria-pressed="reducedPreview ? 'true' : 'false'" @click="toggleReduced">Preview reduced motion</DpButton>
        <DpButton variant="primary" size="sm" @click="replayAll"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Play every demo</DpButton>
      </div>
    </header>

    <!-- CONTROLS -->
    <section id="gal-controls" class="gal-sec" aria-labelledby="h-controls">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpButton · DpSegmented · DpField</p><h2 id="h-controls">Controls</h2><p>One primary action per screen, in Signal. A disabled control that must explain itself stays focusable and shows its tip.</p></header>
      <div class="gal-cols">
        <div class="dp-card dp-stack">
          <span class="dp-card__title">Buttons</span>
          <div class="dp-row">
            <DpButton variant="primary">Approve and send<i class="dp-ico dp-ico--arrow" aria-hidden="true"></i></DpButton>
            <DpButton variant="secondary">Save draft</DpButton>
            <DpButton variant="danger">Cancel campaign</DpButton>
            <DpButton variant="ghost">Discard</DpButton>
          </div>
          <div class="dp-row">
            <DpButton variant="primary" size="lg">Draft it</DpButton>
            <DpButton variant="secondary" size="sm"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton>
            <DpButton variant="secondary" icon aria-label="Close"><i class="dp-ico dp-ico--x" aria-hidden="true"></i></DpButton>
            <DpButton variant="secondary" size="sm" disabled tip="later"><i class="dp-ico dp-ico--pause dp-ico--sm" aria-hidden="true"></i>Pause</DpButton>
            <DpButton variant="danger" size="sm" disabled tip="later"><i class="dp-ico dp-ico--stop dp-ico--sm" aria-hidden="true"></i>Cancel</DpButton>
          </div>
          <div class="dp-row">
            <DpButton variant="primary" loading>Drafting</DpButton>
            <DpButton variant="secondary" :loading="loading" @click="fakeWork">{{ loading ? 'Working' : 'Press to see it work' }}</DpButton>
            <DpButton variant="secondary" disabled>Disabled</DpButton>
            <DpButton variant="secondary" :to="{ name: 'campaigns' }">A link</DpButton>
          </div>
          <span class="dp-card__title" style="margin-top: 6px">Segmented</span>
          <DpSegmented v-model="previewAs" :options="NAMES" label="Preview as" />
        </div>
        <div class="dp-card dp-stack">
          <span class="dp-card__title">Fields</span>
          <DpField v-model="fieldName" label="Campaign name" lang="tr" />
          <DpField v-model="fieldSubject" label="Email subject" lang="tr"><template #counter>48 / 80</template></DpField>
          <DpField v-model="fieldBad" label="SMS text" lang="tr" error="{{last_name}} is not a known variable. Use {{first_name}}." />
          <DpField v-model="fieldSelect" label="Preview as" as="select">
            <option value="elif">Elif K. · Kadıköy</option>
            <option value="mert">Mert A. · Beşiktaş</option>
            <option value="gul">Gülşahnur Y. · Bakırköy (longest name)</option>
          </DpField>
          <DpField v-model="fieldAsk" label="Ask Claude to change something" as="textarea" :rows="2" help="Refinements go through the same checks as the first draft." />
        </div>
      </div>
      <div class="dp-stage" style="margin-top: 20px; padding: clamp(16px, 3vw, 32px)">
        <DpField v-model="fieldVoice" label="Brief, the marketer's own words" as="textarea" voice :rows="3" lang="tr" help="Remind İstanbul shoppers who added to cart in the last 30 days but didn't buy: 30% off. Friendly but short." />
      </div>
    </section>

    <!-- PILLS -->
    <section id="gal-pills" class="gal-sec" aria-labelledby="h-pills">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpStatusPill</p><h2 id="h-pills">Pills</h2><p>Campaign status is a round pill in body type; message state is a square one in mono. They never share a look, even for the words they share.</p></header>
      <div class="gal-cols">
        <div class="dp-card dp-stack">
          <span class="dp-card__title">Campaign status</span>
          <div class="dp-row"><DpStatusPill v-for="s in ['draft', 'approving', 'sending', 'completed', 'failed', 'scheduled']" :key="s" :status="s" /><DpStatusPill status="paused" /></div>
        </div>
        <div class="dp-card dp-stack">
          <span class="dp-card__title">Message state</span>
          <div class="dp-row"><DpStatusPill v-for="s in ['queued', 'sending', 'accepted', 'delivered', 'undelivered', 'failed', 'skipped']" :key="s" :status="s" kind="message" /><DpStatusPill status="bounced" kind="message" /></div>
          <p class="gal-note">Skipped means consent was withdrawn after approval (A2). The last pill of each row is a word the map does not know: neutral, and it still says what it is.</p>
        </div>
      </div>
    </section>

    <!-- CHIPS -->
    <section id="gal-chips" class="gal-sec" aria-labelledby="h-chips">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpDieSet · DpDie · DpVar</p><h2 id="h-chips">Die-cut chips and variables</h2><p>Removing a rule punches its chip back flat into the die, then re-counts. The consent chip belongs to the system and shakes instead. Delete or Backspace on a focused chip removes it.</p></header>
      <div class="dp-card gal-demo">
        <div class="gal-bar">
          <h3>Segment rule</h3>
          <div class="gal-push">
            <DpButton id="gal-try-sys" variant="ghost" size="sm" @click="dieSet?.remove(3)">Try removing consent</DpButton>
            <DpButton variant="secondary" size="sm" data-replay="punch" @click="replayChips"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton>
          </div>
        </div>
        <div class="gal-dies">
          <DpDieSet :key="dieKey" ref="dieSet" :chips="rules" label="Segment rule" @remove="setRemoved($event, true)" @restore="setRemoved($event, false)" @locked="lockedToast" />
          <div class="gal-count">
            <span id="gal-chip-count"><DpFlap ref="chipCount" :value="audience" size="lg" :pad="4" :duration="0.5" /></span>
            <span>of 5,000 customers · SMS <b>{{ chipSplit.sms.toLocaleString('en-US') }}</b> · email <b>{{ chipSplit.email.toLocaleString('en-US') }}</b></span>
          </div>
        </div>
      </div>
      <div class="gal-cols" style="margin-top: 20px">
        <div class="dp-card dp-stack">
          <span class="dp-card__title">Variables</span>
          <p lang="tr">Selam <DpVar name="first_name" />, sepetindeki ürünler seni bekliyor!</p>
          <p lang="tr">Selam <DpVar name="last_name" />, sepetindeki ürünler seni bekliyor!</p>
          <p class="dp-error"><span>Unknown variable. Allowed: <span class="dp-mono">{{ FIRST_NAME_TOKEN }}</span>.</span></p>
        </div>
      </div>
    </section>

    <!-- DATA -->
    <section id="gal-data" class="gal-sec" aria-labelledby="h-data">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpTable · DpTabs · DpMeter · DpTally</p><h2 id="h-data">Data</h2><p>Tables with masked PII, tabs, meters and the outcome tally. The table scrolls inside its own wrap, never the page.</p></header>
      <DpTable caption="Sample · 5 of 1,284 · example data, masked">
        <template #head>
          <tr><th scope="col">Customer</th><th scope="col">District</th><th scope="col">Phone</th><th scope="col">Email</th><th scope="col">SMS</th><th scope="col">Email</th><th scope="col" class="is-num">Last cart</th></tr>
        </template>
        <tr v-for="c in SAMPLE" :key="c.name">
          <td :lang="c.name.startsWith('Gül') ? 'tr' : undefined">{{ c.name }}</td>
          <td lang="tr">{{ c.where }}</td>
          <td class="dp-mask">{{ c.phone }}</td>
          <td class="dp-mask">{{ c.email }}</td>
          <td><span class="dp-check" :class="{ 'dp-check--pending': !c.sms }" role="img" :aria-label="c.sms ? 'yes' : 'no'"></span></td>
          <td><span class="dp-check" :class="{ 'dp-check--pending': !c.mail }" role="img" :aria-label="c.mail ? 'yes' : 'no'"></span></td>
          <td class="is-num">{{ c.cart }}</td>
        </tr>
      </DpTable>
      <div class="gal-cols" style="margin-top: 20px">
        <div class="dp-card">
          <DpTabs v-model="tab" :tabs="TABS" label="Message">
            <template #panel-sms><p lang="tr">Selam <DpVar name="first_name" />, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.</p></template>
            <template #panel-email><p lang="tr"><b><DpVar name="first_name" />, sepetin seni bekliyor: %30 indirim içeride</b></p></template>
            <template #panel-ab><p class="gal-note">Variant B splits the audience 50 / 50. Marked extra (B2).</p></template>
          </DpTabs>
        </div>
        <div class="dp-card dp-stack">
          <span class="dp-card__title">Meters</span>
          <DpMeter label="SMS" :value="1102" :total="1284" channel="sms" />
          <DpMeter label="Email" :value="968" :total="1284" channel="email" />
        </div>
      </div>
      <div class="dp-card dp-stack" style="margin-top: 20px">
        <span class="dp-card__title">Tallies · SMS</span>
        <DpTally :items="tally" label="SMS outcome">
          <template #value="{ item }">
            <DpCircledZero v-if="item.key === 'dup'" :value="item.value" :play="circlePlay" size="md" />
            <DpFlap v-else :value="item.value" plain :duration="0" />
          </template>
        </DpTally>
      </div>
    </section>

    <!-- FEEDBACK -->
    <section id="gal-feedback" class="gal-sec" aria-labelledby="h-feedback">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpBanner · useToast · DpDrawer · DpEmpty</p><h2 id="h-feedback">Banners, toasts, drawer, empty state</h2><p>Banners sit in the page; toasts float in the shell's host; the drawer is a native <code>&lt;dialog&gt;</code>, so focus, Escape and the backdrop come for free.</p></header>
      <div class="dp-stack">
        <DpBanner title="Rule checked">Allow-listed fields only, compiled to parameterised SQL. Claude's rule never runs as SQL.</DpBanner>
        <DpBanner tone="warning" title="SMS channel paused">429 Too Many Requests. The whole channel waits for Retry-After 1 s, then resumes where it stopped.</DpBanner>
        <DpBanner tone="error" title="Proposal still invalid after 2 repairs" role="alert">
          The SMS is 171 characters for Gülşahnur (limit 160). Edit the copy yourself, or ask Claude again.
          <template #actions>
            <DpButton size="sm">Edit copy</DpButton>
            <DpButton variant="primary" size="sm">Ask again</DpButton>
          </template>
        </DpBanner>
        <DpBanner tone="mock" title="Mock LLM">No ANTHROPIC_API_KEY is set, so a scripted mock drafts the proposals. Validation, sending and tracking are real.</DpBanner>
        <DpBanner tone="ok" title="Repaired">First draft SMS was 171 characters for the longest name. The validator sent it back; Claude repaired it to 116 for Elif and 121 for Gülşahnur.</DpBanner>
      </div>
      <div class="gal-cols" style="margin-top: 20px">
        <div class="dp-card dp-stack">
          <span class="dp-card__title">Toasts · useToast().show(text, {tone, action})</span>
          <div class="dp-row">
            <DpButton v-for="k in (['info', 'warning', 'error', 'mock', 'ok'] as ToastKind[])" :key="k" size="sm" :data-toast="k" @click="showToast(k)">{{ k === 'mock' ? 'Mock LLM' : k[0]!.toUpperCase() + k.slice(1) }}</DpButton>
          </div>
          <span class="dp-card__title" style="margin-top: 8px">Drawer · message inspector</span>
          <div class="dp-row">
            <DpButton id="gal-open-insp" @click="inspectorOpen = true"><i class="dp-ico dp-ico--external" aria-hidden="true"></i>Open the inspector</DpButton>
            <span class="gal-note">Focus goes back to this button when it closes.</span>
          </div>
          <span class="dp-card__title" style="margin-top: 8px">Working</span>
          <p class="dp-row" style="--dp-gap: 10px"><span class="dp-spinner" aria-hidden="true"><i></i><i></i><i></i></span><span>Claude is reading the audience schema</span></p>
        </div>
        <DpEmpty title="No campaigns yet" body="Write one sentence about who should hear from you and why. Claude drafts the audience, the SMS and the email; you decide what goes out.">
          <template #action><DpButton variant="primary" :to="{ name: 'new' }"><i class="dp-ico dp-ico--plus" aria-hidden="true"></i>New campaign</DpButton></template>
        </DpEmpty>
      </div>
      <DpDrawer v-model:open="inspectorOpen" title="Message #0400" close-label="Close the inspector">
        <template #status><DpStatusPill status="delivered" kind="message" /></template>
        <div class="dp-receipt">
          <div class="dp-receipt__paper">
            <span class="dp-receipt__row dp-receipt__head">Message #0400 · SMS · example</span>
            <span class="dp-receipt__row dp-receipt__kv"><span>recipient</span><span>Elif K. · +90555*****67</span></span>
            <span class="dp-receipt__row dp-receipt__kv"><span>consent at send</span><span class="dp-receipt__ok">sms ✓ 14:02:07.118</span></span>
            <span class="dp-receipt__row dp-receipt__lab">Timeline</span>
            <span class="dp-receipt__row dp-receipt__kv"><span>queued</span><span>14:02:07.120</span></span>
            <span class="dp-receipt__row dp-receipt__kv dp-receipt__err"><span>provider</span><span>503</span></span>
            <span class="dp-receipt__row dp-receipt__kv"><span>accepted</span><span>202 · sms_01JD…</span></span>
            <span class="dp-receipt__row dp-receipt__kv dp-receipt__ok"><span>delivered</span><span>callback evt_…</span></span>
            <span class="dp-receipt__row dp-receipt__cut" aria-hidden="true">cut</span>
          </div>
        </div>
      </DpDrawer>
    </section>

    <!-- FLAP -->
    <section id="gal-flap" class="gal-sec" aria-labelledby="h-flap">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpFlap</p><h2 id="h-flap">Split-flap</h2><p>Every number that changes. A number counts from its old value in steps; a clock string is a hard cut per change.</p></header>
      <div class="dp-card gal-demo">
        <div class="gal-bar"><h3>Counters</h3><div class="gal-push"><DpButton variant="secondary" size="sm" data-replay="flap" @click="replayFlaps"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton></div></div>
        <div class="gal-flaps">
          <div><span class="gal-label">Audience · xl</span><span id="gal-flap-aud"><DpFlap ref="flapAud" :value="1284" size="xl" :pad="4" :duration="1.4" /></span></div>
          <div><span class="gal-label">Send clock · string · ink md</span><span id="gal-flap-clock"><DpFlap :value="clock" size="md" ink /></span></div>
          <div><span class="gal-label">SMS for Elif · md</span><span class="gal-count"><DpFlap ref="flapSms" :value="116" size="md" :pad="3" :duration="0.9" /><span>/ 160</span></span></div>
          <div><span class="gal-label">Subject for Elif · md</span><span class="gal-count"><DpFlap ref="flapSubj" :value="48" size="md" :pad="2" :duration="0.7" /><span>/ 80</span></span></div>
        </div>
      </div>
    </section>

    <!-- SIGN-OFF -->
    <section id="gal-stamp" class="gal-sec" aria-labelledby="h-stamp">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpSignature · DpStamp</p><h2 id="h-stamp">Sign-off, signature and stamp</h2><p>The human moment. The signature draws smoothly; the stamp lands big, settles, and the sheet takes the hit.</p></header>
      <div class="gal-demo gal-stamp-wrap">
        <div class="gal-bar"><h3>Approve</h3><div class="gal-push"><DpButton variant="secondary" size="sm" data-replay="stamp" @click="replaySign"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton></div></div>
        <article class="dp-signoff" aria-label="Proof sign-off">
          <header class="dp-signoff__head"><span>Proof sign-off · <span lang="tr">Sepet hatırlatma</span></span><span>example data</span></header>
          <dl class="dp-signoff__rows">
            <div class="dp-signoff__row"><dt>Audience</dt><dd>1,284 people<small>Rule checked, compiled to parameterised SQL</small></dd><span class="dp-check" role="img" aria-label="checked"></span></div>
            <div class="dp-signoff__row"><dt>SMS</dt><dd>1,102 recipients · 116 / 160<small>Worst case 121 (Gülşahnur) · UCS-2 · 2 parts</small></dd><span class="dp-check" role="img" aria-label="checked"></span></div>
            <div class="dp-signoff__row"><dt>Consent</dt><dd>Re-checked right before each send</dd><span class="dp-check" role="img" aria-label="checked"></span></div>
          </dl>
          <div class="dp-signoff__foot">
            <div class="dp-signoff__sign">
              <div class="dp-signoff__line"><DpSignature :key="signKey" ref="sig" @played="onSigned" /></div>
              <p class="dp-signoff__name">Elif K. · CRM marketing · 14:02</p>
            </div>
            <div class="dp-signoff__slot" data-label="stamp">
              <DpStamp :key="signKey" ref="stampEl" text="Approved" detail="Elif K. · 14:02" label="Approved by Elif K. at 14:02" :stamped="signed" />
            </div>
          </div>
        </article>
      </div>
    </section>

    <!-- CIRCLE -->
    <section id="gal-circle" class="gal-sec" aria-labelledby="h-circle">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpCircledZero</p><h2 id="h-circle">Circled zero</h2><p>The one number reviewers look for: a loose hand-drawn ring around Duplicates 0, drawn only around a zero and only when the run is over. Any other number is shown in the alarm colour, never circled.</p></header>
      <div class="dp-card gal-demo">
        <div class="gal-bar"><h3>Duplicates</h3><div class="gal-push"><DpButton variant="secondary" size="sm" data-replay="circle" @click="replayCircle"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton></div></div>
        <p class="gal-dup"><span class="gal-label">Duplicates, all channels</span><DpCircledZero :value="0" :play="circlePlay" size="xl" /><span class="gal-note">Same message to the same person, ever. Never moves.</span></p>
        <p class="gal-dup"><span class="gal-label">If it were not zero</span><DpCircledZero :value="2" :play="circlePlay" size="md" /></p>
      </div>
    </section>

    <!-- SMS COUNTER -->
    <section id="gal-gsm" class="gal-sec" aria-labelledby="h-gsm">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpSmsCounter · motion.counterGSM</p><h2 id="h-gsm">SMS counter</h2><p>A real counter, not a mock. Characters are code points after NFC. One non-GSM character (ç ğ ı İ ş Ş) turns the whole SMS into UCS-2. Unknown variables are flagged as you type. The server counts the same way; both are tested against one golden file.</p></header>
      <div class="gal-cols">
        <div class="dp-card dp-stack">
          <DpField id="gal-gsm-in" v-model="gsmTemplate" label="SMS template" as="textarea" :rows="4" lang="tr" :error="gsmError" help="Try {{last_name}}, or replace ı and ç with i and c to see GSM-7." />
          <DpSegmented v-model="previewAs" :options="NAMES" label="Preview as" />
        </div>
        <div class="dp-card dp-stack">
          <span class="dp-card__title">Rendered <span class="gal-note">for {{ firstName }}</span></span>
          <p class="gal-gsm-preview" lang="tr">{{ gsmRendered || 'Empty' }}</p>
          <DpSmsCounter :text="gsmRendered" />
          <p class="gal-note">Worst case in this audience (Gülşahnur): {{ worst }} / 160{{ worst > 160 ? ', over the limit.' : '.' }}</p>
        </div>
      </div>
    </section>

    <!-- PREVIEWS -->
    <section id="gal-previews" class="gal-sec" aria-labelledby="h-previews">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpPhone · DpMail</p><h2 id="h-previews">Phone and email previews</h2><p>What the recipient sees, rendered for one sample customer. Both lean back on the daylight stage and flatten under reduced motion.</p></header>
      <div class="dp-row" style="margin-bottom: 14px">
        <span class="gal-label">Preview as</span>
        <DpSegmented id="gal-prev-as" v-model="previewAs" :options="NAMES" label="Preview as" />
        <span class="gal-note">SMS <DpFlap :value="smsChars" size="xs" :pad="3" /> / 160 · subject <DpFlap :value="subjChars" size="xs" :pad="2" /> / 80</span>
      </div>
      <div class="dp-stage">
        <div class="gal-previews">
          <DpPhone :text="SMS_T" :vars="vars" lang="tr" />
          <DpMail :subject="MAIL_SUBJECT" :body="MAIL_BODY" :vars="vars" from="DEMOSHOP" from-address="kampanya@example.com" to="e***@example.com" foot="List-Unsubscribe · one click · example data" lang="tr" />
        </div>
      </div>
    </section>

    <!-- STREAMS -->
    <section id="gal-stream" class="gal-sec" aria-labelledby="h-stream">
      <header class="gal-sec__head"><p class="dp-eyebrow">DpRoutingSlip · DpTape · DpConveyor · DpConstellation</p><h2 id="h-stream">Stream-driven components</h2><p>The four that move with a run. In the app they show what the server has said and nothing more: a step is done when its done event arrives, the tape prints what Claude has written so far, a belt never gets ahead of the last snapshot. Here a scripted player stands in for the server, on the same frame clock the tests drive.</p></header>
      <div class="gal-bar" style="margin-bottom: 16px">
        <DpButton variant="primary" size="sm" data-play="compose" @click="playCompose"><i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i>Play the compose run</DpButton>
        <DpButton variant="primary" size="sm" data-play="live" @click="playLive"><i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i>Play the live send</DpButton>
        <DpButton variant="ghost" size="sm" data-reset="streams" @click="resetStreams">Reset</DpButton>
      </div>

      <div class="dp-card dp-cq gal-demo">
        <div class="gal-bar"><h3>A compose run</h3><span class="gal-note" data-testid="compose-note">{{ composeNote }}</span></div>
        <div class="gal-stream-top">
          <DpRoutingSlip data-stream="slip" :steps="compose.rows" :aside="`${compose.rows.length} of max 8 calls`" />
          <DpConstellation data-stream="constellation" :total="compose.audience.total" :sms="compose.audience.sms" :email="compose.audience.email" :both="compose.audience.both" :population="5000" />
        </div>
        <DpBanner v-if="compose.repairs > 0" tone="ok" title="Repaired">The first SMS was 197 characters for the longest name. The validator sent it back, and Claude wrote the field again: the tape tore off and printed the new one.</DpBanner>
        <div class="gal-tapes">
          <DpTape data-stream="tape-sms" :text="compose.smsBody.text" :final="compose.smsBody.final" head="SMS · draft 1" channel="sms" :vars="vars" lang="tr" />
          <DpTape data-stream="tape-email-subject" :text="compose.emailSubject.text" :final="compose.emailSubject.final" head="Email · draft 1" label="Subject" channel="email" :vars="vars" lang="tr" />
          <DpTape data-stream="tape-email-body" :text="compose.emailBody.text" :final="compose.emailBody.final" head="Email · draft 1" label="Body" channel="email" :vars="vars" lang="tr" />
        </div>
      </div>

      <div class="dp-card dp-cq gal-demo" style="margin-top: 20px">
        <div class="gal-bar"><h3>A live send</h3><span class="gal-note" data-testid="live-note">{{ liveNote }}</span></div>
        <p class="gal-note">The server last said: SMS <b data-testid="real-sms">{{ n(live.sms.sent) }}</b> of 1,102 · email <b data-testid="real-email">{{ n(live.email.sent) }}</b> of 968. The belts fill the time between snapshots at the speed the last two implied, and never get ahead of these numbers.</p>
        <div class="gal-belts">
          <DpConveyor data-stream="conveyor-sms" channel="sms" :total="1102" :sent="live.sms.sent" :paused="live.sms.paused" pause-text="PAUSED · Retry-After 1s" :done="live.sms.done" caption="worker → sms-service" />
          <DpConveyor data-stream="conveyor-email" channel="email" :total="968" :sent="live.email.sent" :paused="live.email.paused" :done="live.email.done" caption="worker → email-service" />
        </div>
      </div>

      <div class="dp-card dp-cq gal-demo" style="margin-top: 20px">
        <div class="gal-bar"><h3>Replay</h3><span class="gal-note">The mock's timed animations, for the landing and for this page. Every component keeps one.</span></div>
        <div class="gal-stream-top">
          <div class="dp-stack">
            <DpRoutingSlip ref="slipReplay" data-stream="slip-replay" mode="replay" :steps="REPLAY_STEPS" aside="4 of max 8 calls" :options="{ timeScale: 0.3 }" />
            <div><DpButton variant="secondary" size="sm" data-replay="slip" @click="replaySlip"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton></div>
          </div>
          <div class="dp-stack">
            <DpTape ref="tapeReplay" data-stream="tape-replay" mode="replay" :text="SMS_T" :vars="vars" head="SMS · tape 01 · TR" channel="sms" lang="tr" :line-duration="0.15" />
            <div><DpButton variant="secondary" size="sm" data-replay="tape" @click="replayTape"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton></div>
          </div>
        </div>
        <DpConveyor ref="conveyorReplay" data-stream="conveyor-replay" mode="replay" channel="sms" :total="400" :sent="0" :pause-at="2" :pause-for="1" caption="queue → sms-service" />
        <div><DpButton variant="secondary" size="sm" data-replay="conveyor" @click="replayConveyor"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton></div>
        <DpConstellation ref="constellationReplay" data-stream="constellation-replay" :total="1284" :sms="1102" :email="968" :both="786" :population="5000" />
        <div><DpButton variant="secondary" size="sm" data-replay="constellation" @click="replayConstellation"><i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>Replay</DpButton></div>
      </div>
    </section>
  </div>
</template>

<style scoped>
/* Layout of this page only; every component brings its own look from system.css. */
.gal { display: grid; gap: 8px; max-width: 1240px; }
.gal-hero { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 16px; padding-bottom: 8px; }
.gal-hero__ctl { display: flex; flex-wrap: wrap; gap: 8px; }
.gal-toc { margin-top: 16px; display: flex; flex-wrap: wrap; gap: 6px; }
.gal-toc a { display: inline-flex; padding: 4px 10px; border-radius: 999px; text-decoration: none; background: rgba(255, 255, 255, 0.7); box-shadow: inset 0 0 0 1px var(--dp-line); color: var(--dp-ink-2); font-size: 13px; }
.gal-toc a:hover { color: var(--dp-ink); background: #ffffff; }
.gal-sec { padding: clamp(28px, 4vw, 44px) 0; border-top: 1px solid var(--dp-line); scroll-margin-top: 16px; }
.gal-sec__head { display: grid; gap: 8px; max-width: 68ch; margin-bottom: 22px; }
.gal-sec__head h2 { font-size: clamp(24px, 2.6vw, 32px); font-stretch: 80%; letter-spacing: -0.015em; line-height: 1.05; }
.gal-sec__head p { color: var(--dp-ink-2); font-size: 15px; }
.gal-cols { display: grid; gap: 20px; grid-template-columns: repeat(auto-fit, minmax(min(100%, 340px), 1fr)); align-items: start; }
.gal-demo { display: grid; gap: 16px; min-width: 0; }
.gal-bar { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; }
.gal-bar h3 { font-size: 17px; }
.gal-push { margin-left: auto; display: flex; flex-wrap: wrap; gap: 8px; }
.gal-label { font-size: 12.5px; color: var(--dp-ink-3); }
.gal-note { font-size: 13px; color: var(--dp-ink-2); }
.gal-dies { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 14px 28px; }
.gal-count { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 12px; }
.gal-count > span:not(.dp-flap) { font-size: 13.5px; color: var(--dp-ink-2); }
.gal-flaps { display: grid; gap: 22px 32px; grid-template-columns: repeat(auto-fit, minmax(min(100%, 300px), 1fr)); align-items: end; }
.gal-flaps > div { display: grid; gap: 6px; min-width: 0; }
.gal-stamp-wrap { max-width: 640px; }
.gal-dup { display: flex; align-items: baseline; gap: 16px; flex-wrap: wrap; }
.gal-gsm-preview { padding: 14px 16px; border-radius: 12px; background: #ffffff; box-shadow: inset 0 0 0 1px var(--dp-line-card); font-size: 15px; line-height: 1.55; overflow-wrap: anywhere; min-height: 72px; }
.gal-previews { padding: clamp(18px, 4vw, 44px); display: flex; flex-wrap: wrap; gap: 32px; align-items: flex-start; justify-content: center; }
.gal-previews :deep(.dp-mail) { flex: 1 1 340px; max-width: 520px; }
.gal-stream-top { display: grid; gap: 20px; grid-template-columns: repeat(auto-fit, minmax(min(100%, 360px), 1fr)); align-items: start; }
.gal-tapes { display: flex; flex-wrap: wrap; align-items: flex-start; gap: 28px 40px; }
.gal-belts { display: grid; gap: 14px; }
</style>
