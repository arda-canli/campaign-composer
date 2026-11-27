<script setup lang="ts">
// The story: one campaign in five scenes (docs/design/final/landing.html). It runs in one of three ways.
//  - pinned (props.cine): the stage is pinned while the page scrolls through a tall section, and the
//    scroll position drives it (story.ts): the scenes fade over one another, rule chips punch in,
//    checks pass, and the cues fire (the tapes print, the person signs, the send runs).
//  - stacked (narrow screens): the scenes sit one under another, and each plays once, on its own
//    clock, when it comes into view.
//  - settled (reduced motion): every scene is shown finished, nothing moves and nothing is scrubbed.
// The audience is a three.js cloud on the pinned stage's canvas (AudienceField), fetched when the
// audience scene is near. Where that cannot run, or in the other two ways, the 2D constellation in
// scene 2's box shows the same numbers.
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { EXAMPLE } from './example'
import AudienceField, { type FieldStatus } from './AudienceField.vue'
import { createScrollStory, type ScrollStory } from './scrollStory'
import { stopwatch, type Stopwatch } from './stopwatch'
import StoryAudience from './StoryAudience.vue'
import StoryCopy from './StoryCopy.vue'
import StorySend from './StorySend.vue'
import StorySign from './StorySign.vue'
import { EVENTS, layersAt, nextFired, stackFired, stateFrom, type EventId, type Layers } from './story'
import type { SceneInput } from './scene'

const props = defineProps<{ cine: boolean; settled: boolean }>()

const a = EXAMPLE.audience
const n = (v: number) => v.toLocaleString('en-US')

// ---------------------------------------------------------------- what has fired

const ALL: ReadonlySet<EventId> = new Set(EVENTS.map((e) => e.id))
const fired = shallowRef<ReadonlySet<EventId>>(props.settled ? ALL : new Set())
const state = computed(() => stateFrom(fired.value))

function setFired(next: ReadonlySet<EventId>): void {
  const cur = fired.value
  if (next.size === cur.size && [...next].every((id) => cur.has(id))) return
  fired.value = next
}

// ---------------------------------------------------------------- the stage

const story = useTemplateRef<HTMLElement>('story')
const s1 = useTemplateRef<HTMLElement>('s1')
const s2 = useTemplateRef<{ $el: HTMLElement }>('s2')
const s3 = useTemplateRef<{ $el: HTMLElement }>('s3')
const s4 = useTemplateRef<{ $el: HTMLElement }>('s4')
const s5 = useTemplateRef<{ $el: HTMLElement }>('s5')
const brief = useTemplateRef<HTMLElement>('brief')
const cue = useTemplateRef<HTMLElement>('cue')
const hazeA = useTemplateRef<HTMLElement>('hazeA')
const hazeB = useTemplateRef<HTMLElement>('hazeB')
const railFill = useTemplateRef<HTMLElement>('railFill')
const field = useTemplateRef<InstanceType<typeof AudienceField>>('field')

const sceneEls = (): Array<HTMLElement | null | undefined> => [s1.value, s2.value?.$el, s3.value?.$el, s4.value?.$el, s5.value?.$el]
const within = <T extends HTMLElement>(root: HTMLElement | null | undefined, selector: string): T | null => root?.querySelector<T>(selector) ?? null

const railIndex = ref(0)

// The scenes are the mock's GSAP tweens, written straight to the elements: a frame's worth of style
// writes, never a Vue render (the page would diff its whole story sixty times a second).
function applyLayers(L: Layers): void {
  sceneEls().forEach((el, i) => {
    const scene = L.scenes[i]
    if (!el || !scene) return
    el.style.opacity = String(scene.alpha)
    el.style.visibility = scene.alpha > 0 ? 'visible' : 'hidden'
    const cap = within(el, '.lp-cap')
    if (cap) cap.style.transform = `translate3d(0, ${scene.capY}px, 0)`
  })
  if (brief.value) brief.value.style.transform = `translate3d(0, ${L.brief.y}px, 0) scale(${L.brief.scale})`
  if (cue.value) {
    cue.value.style.opacity = String(L.cue)
    cue.value.style.visibility = L.cue > 0 ? 'visible' : 'hidden'
  }
  const panel = (el: HTMLElement | null | undefined, selector: string, p: Layers['panels']['sms']): void => {
    const node = within(el, selector)
    if (!node) return
    node.style.opacity = String(p.alpha)
    node.style.transform = `perspective(1400px) rotateX(${p.rotX}deg) rotateY(${p.rotY}deg) translate3d(0, ${p.y}px, ${p.z}px)`
  }
  panel(s3.value?.$el, '.lp-pnl--sms', L.panels.sms)
  panel(s3.value?.$el, '.lp-pnl--email', L.panels.email)
  const sheet = within(s4.value?.$el, '.lp-s4__sheet')
  if (sheet) sheet.style.transform = `perspective(1200px) translate3d(0, ${L.sheet.y}px, 0) rotateX(${L.sheet.rotX}deg)`
  const meter = within(s5.value?.$el, '.lp-s5__meter')
  if (meter) meter.style.transform = `translate3d(0, ${L.meter.y}px, 0)`
  if (hazeA.value) hazeA.value.style.transform = `translate3d(0, ${L.hazeA.yPercent}%, 0)`
  if (hazeB.value) hazeB.value.style.transform = `translate3d(${L.hazeB.xPercent}%, ${L.hazeB.yPercent}%, 0)`
  if (railFill.value) railFill.value.style.transform = `scaleX(${L.rail.fill.toFixed(4)})`
  railIndex.value = L.rail.index
}

function clearLayers(): void {
  for (const el of sceneEls()) within(el, '.lp-cap')?.style.removeProperty('transform')
  for (const el of [...sceneEls(), brief.value, cue.value, hazeA.value, hazeB.value, railFill.value]) if (el) el.style.cssText = ''
  for (const [root, selector] of [[s3.value?.$el, '.lp-pnl--sms'], [s3.value?.$el, '.lp-pnl--email'], [s4.value?.$el, '.lp-s4__sheet'], [s5.value?.$el, '.lp-s5__meter']] as const) {
    const node = within(root, selector)
    if (node) node.style.cssText = ''
  }
}

// ---------------------------------------------------------------- the three.js field

// The audience scene comes on stage at S = 0.78; the cloud is fetched a little before.
const LOAD_FIELD_AT = 0.3
// The ring around the audience goes with scene 4.
const RING_OFF_AT = 3.9
const loadField = ref(false)
const fieldStatus = ref<FieldStatus>('idle')
let ring = 0
let atS = 0

function onField(status: FieldStatus): void {
  fieldStatus.value = status
}
const show2d = computed(() => !props.cine || fieldStatus.value === 'fallback')

function feed(input: Partial<SceneInput>): void {
  field.value?.setInput(input)
}
function onSign(r: number, flash: number): void {
  ring = r
  feed({ ring: atS >= RING_OFF_AT ? 0 : r, flash })
}
function onSend(sms: number, email: number): void {
  feed({ sent: { sms, email } })
}

// ---------------------------------------------------------------- the pinned engine

let driver: ScrollStory | null = null

function onFrame(S: number): void {
  atS = S
  setFired(nextFired(fired.value, S))
  applyLayers(layersAt(S))
  if (S >= LOAD_FIELD_AT) loadField.value = true
  const st = stateFrom(fired.value)
  feed({ S, lit: st.chipsLit ? st.audience : 0, coloured: st.split, ring: S >= RING_OFF_AT ? 0 : ring })
}

const GO = [0.2, 1.62, 2.72, 3.62, 4.2]
function goTo(S: number): void {
  driver?.goTo(S)
}
function watchIt(e: Event): void {
  // Pinned, the link scrolls the film to the audience scene; stacked, it is an ordinary anchor to it.
  if (driver) {
    e.preventDefault()
    driver.goTo(0.92)
  }
}

// ---------------------------------------------------------------- the stacked engine

let stackIO: IntersectionObserver | null = null
const stackClocks: Stopwatch[] = []
const entered: Partial<Record<2 | 3 | 4 | 5, number>> = {}

function setupStack(): void {
  fired.value = new Set()
  if (typeof IntersectionObserver !== 'function') {
    fired.value = ALL
    return
  }
  const targets = new Map<Element, 2 | 3 | 4 | 5>()
  for (const [scene, selector] of [[2, '.lp-s2 .lp-dies'], [3, '.lp-s3 .lp-panels'], [4, '.lp-s4 .dp-signoff'], [5, '.lp-s5 .lp-belts']] as const) {
    const el = story.value?.querySelector(selector)
    if (el) targets.set(el, scene)
  }
  // A scene plays when its own part has come well into the screen, once, on its own clock.
  stackIO = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        const scene = targets.get(entry.target)
        if (!entry.isIntersecting || !scene) continue
        stackIO?.unobserve(entry.target)
        const clock = stopwatch(3.6, (t) => {
          entered[scene] = t
          setFired(stackFired(entered))
        })
        stackClocks.push(clock)
        clock.start()
      }
    },
    { rootMargin: '0px 0px -22% 0px' },
  )
  for (const el of targets.keys()) stackIO.observe(el)
}

// ---------------------------------------------------------------- setup and teardown

function teardown(): void {
  driver?.dispose()
  driver = null
  stackIO?.disconnect()
  stackIO = null
  for (const clock of stackClocks.splice(0)) clock.stop()
  for (const key of Object.keys(entered)) delete entered[Number(key) as 2]
  clearLayers()
  loadField.value = false
  ring = 0
}

function configure(): void {
  teardown()
  if (props.settled) {
    fired.value = ALL
  } else if (props.cine) {
    fired.value = new Set()
    if (story.value) driver = createScrollStory({ story: story.value, onFrame })
  } else {
    setupStack()
  }
}

onMounted(configure)
watch(() => [props.cine, props.settled] as const, configure, { flush: 'post' })
onBeforeUnmount(teardown)

const sceneNames = ['Brief', 'Audience', 'Copy', 'Approve', 'Send']
</script>

<template>
  <section id="story" ref="story" class="lp-story" :class="{ 'lp--3d': cine && fieldStatus !== 'fallback', 'lp--field': cine && fieldStatus === 'ready', 'lp--settled': settled }" aria-label="How Composer runs one campaign, in five scenes">
    <div class="lp-stage">
      <div ref="hazeB" class="lp-haze lp-haze--b" aria-hidden="true"></div>
      <div ref="hazeA" class="lp-haze lp-haze--a" aria-hidden="true"></div>
      <AudienceField v-if="cine && !settled" ref="field" :load="loadField" @status="onField" />

      <!-- 01 BRIEF -->
      <article id="s1" ref="s1" class="lp-scene lp-s1" data-scene="1" aria-labelledby="h-s1">
        <div class="lp-plane" aria-hidden="true"></div>
        <div class="lp-cap lp-s1__copy">
          <p class="dp-eyebrow">Composer · SMS and email campaigns</p>
          <h1 id="h-s1" class="dp-display lp-hero">You write one sentence. Composer drafts the campaign.</h1>
          <p class="lp-lede">Brief it the way you'd brief a colleague. Claude proposes the audience and writes the SMS and the email inside their limits. You sign the proof. Then every message leaves at a steady pace, exactly once.</p>
          <div class="lp-ctas">
            <RouterLink class="dp-btn dp-btn--primary dp-btn--lg" :to="{ name: 'campaigns' }">Open the app<i class="dp-ico dp-ico--arrow" aria-hidden="true"></i></RouterLink>
            <a class="dp-btn dp-btn--secondary dp-btn--lg" href="#s2" @click="watchIt">Watch it run</a>
          </div>
        </div>
        <figure ref="brief" class="lp-brief dp-panel">
          <figcaption class="lp-brief__cap"><span><b>Brief</b> · {{ EXAMPLE.marketer.name }}, {{ EXAMPLE.marketer.role }}</span><span class="dp-mono">{{ EXAMPLE.brief.at }}</span></figcaption>
          <blockquote class="lp-brief__text dp-voice-text" lang="tr">{{ EXAMPLE.brief.text }}<span class="lp-caret" aria-hidden="true"></span></blockquote>
          <p class="lp-brief__gloss">Remind İstanbul shoppers who added to cart in the last 30 days but didn't buy: 30% off. Friendly but short.</p>
          <p class="lp-brief__foot"><span>{{ EXAMPLE.brief.chars }} characters · one sentence</span><span class="lp-brief__to">to Claude<i class="dp-ico dp-ico--arrow dp-ico--sm" aria-hidden="true"></i></span></p>
        </figure>
        <p ref="cue" class="lp-cue" aria-hidden="true">Scroll to run it</p>
      </article>

      <StoryAudience ref="s2" :state="state" :show2d="show2d" :settled="settled" />
      <StoryCopy ref="s3" :state="state" :settled="settled" />
      <StorySign ref="s4" :armed="state.sign" :settled="settled" @progress="onSign" />
      <StorySend ref="s5" :armed="state.send" :settled="settled" @progress="onSend" />

      <nav class="lp-rail" aria-label="Story scenes">
        <div class="lp-rail__track" aria-hidden="true"><span ref="railFill" class="lp-rail__fill"></span></div>
        <ol>
          <li v-for="(name, i) in sceneNames" :key="name"><button type="button" :aria-current="railIndex === i ? 'step' : undefined" @click="goTo(GO[i]!)"><span>0{{ i + 1 }}</span>{{ name }}</button></li>
        </ol>
      </nav>
    </div>

    <!-- Pinned, only the scene on stage is visible to a screen reader; this is the whole story as text. -->
    <ol v-if="cine" class="dp-sr" aria-label="The story, in text">
      <li>Brief: a marketer writes one sentence, {{ EXAMPLE.brief.chars }} characters.</li>
      <li>Audience: Claude turns it into a rule that Go checks. It reaches {{ n(a.people) }} of {{ n(EXAMPLE.population) }} customers: {{ n(a.both) }} by SMS and email, {{ n(a.smsOnly) }} by SMS only, {{ n(a.emailOnly) }} by email only.</li>
      <li>Copy: an SMS of {{ EXAMPLE.copy.smsChars }} characters (at most {{ EXAMPLE.copy.smsWorst }} for the longest name) and an email subject of {{ EXAMPLE.copy.subjectChars }}, counted after personalisation.</li>
      <li>Approve: a person signs the proof; nothing is queued before that. {{ n(EXAMPLE.messages) }} messages are queued.</li>
      <li>Send: at most {{ EXAMPLE.rate }} messages a second per channel. The SMS provider answers 429 once and the channel waits it out. {{ EXAMPLE.tally.duplicates }} duplicates.</li>
    </ol>
  </section>
</template>
