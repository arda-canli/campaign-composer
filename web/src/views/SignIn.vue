<script setup lang="ts">
// The sign-in screen (the approved mock app-signin.html): the demo account, a signed session
// cookie. It shows each failure in its own words: a wrong password, a throttle with a live
// countdown, a server that could not be reached (which says nothing about the password), and
// "your session ended" for a visitor sent here by a 401 in the middle of use.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { ApiError, getDemoCredentials } from '@/api'
import { safeNext } from '@/auth/next'
import BrandMark from '@/components/BrandMark.vue'
import DpBanner from '@/components/ds/DpBanner.vue'
import DpButton from '@/components/ds/DpButton.vue'
import DpField from '@/components/ds/DpField.vue'
import LocaleSwitch from '@/components/LocaleSwitch.vue'
import { shell } from '@/components/messages'
import { locale } from '@/i18n'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { m } from './signin/messages'
import './signin/signin.css'

/** What to wait when the server throttles us without saying for how long (it always does today). */
const FALLBACK_WAIT_SECONDS = 30

const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const app = useAppStore()

const username = ref('')
const password = ref('')
const pending = ref(false)
// Only one failure is shown at a time: the newest.
const failure = ref<'mismatch' | 'unreachable' | null>(null)
const missing = ref<'username' | 'password' | null>(null)

// The tag is shown only if the app store already knows the environment: /v1/app needs a session,
// so on this page it is usually empty, and then the tag is left out rather than guessed.
const environment = computed(() => app.environment)
const isUat = computed(() => environment.value === 'uat')
const envNote = computed(() => (isUat.value ? shell().envUat : shell().envDemo))

const target = computed(() => safeNext(route.query.next))
const expired = computed(() => route.query.reason === 'expired')

const usernameField = useTemplateRef<InstanceType<typeof DpField>>('usernameField')
const passwordField = useTemplateRef<InstanceType<typeof DpField>>('passwordField')
const submitButton = useTemplateRef<InstanceType<typeof DpButton>>('submitButton')
const demoFilled = ref(false)

function focusIn(field: typeof usernameField) {
  const input = (field.value?.$el as HTMLElement | undefined)?.querySelector('input')
  input?.focus()
}

// --- the throttle countdown ----------------------------------------------------------------------
// A deadline on the wall clock, not a count of ticks: a background tab throttles its timers, and a
// counter that only subtracts would then show a wait that is already over.
const secondsLeft = ref(0)
const waitedSeconds = ref(0)
let deadline = 0
let timer: ReturnType<typeof setTimeout> | undefined

const locked = computed(() => secondsLeft.value > 0)

function tick() {
  timer = undefined
  const left = deadline - Date.now()
  secondsLeft.value = left > 0 ? Math.ceil(left / 1000) : 0
  // Wake when the shown number changes, not every 1000 ms, so a late tick does not drift.
  if (left > 0) timer = setTimeout(tick, left - (secondsLeft.value - 1) * 1000)
}

function startCountdown(seconds: number) {
  clearTimeout(timer)
  waitedSeconds.value = seconds
  deadline = Date.now() + seconds * 1000
  tick()
}

onBeforeUnmount(() => clearTimeout(timer))

// --- already signed in ---------------------------------------------------------------------------
onMounted(async () => {
  // A known "out" costs no request; "unknown" (a first visit, or an unreachable server) asks once.
  if (session.status === 'unknown') await session.whoami()
  if (session.status === 'in') {
    await router.replace(target.value)
    return
  }
  await prefillDemo()
})

// The demo stack offers its account; anywhere else the answer is null and nothing changes. What the
// visitor typed while the answer was on its way wins: it is filled only into a form still empty.
async function prefillDemo() {
  const demo = await getDemoCredentials()
  if (!demo || username.value !== '' || password.value !== '') return
  username.value = demo.username
  password.value = demo.password
  demoFilled.value = true
  await nextTick()
  ;(submitButton.value?.$el as HTMLElement | undefined)?.focus()
}

// --- submit --------------------------------------------------------------------------------------
async function submit() {
  // The guard is set before the first await, so a second Enter or click cannot start a second request.
  if (pending.value || locked.value) return
  missing.value = username.value === '' ? 'username' : password.value === '' ? 'password' : null
  if (missing.value) {
    // An empty form is not an attempt: the server counts attempts toward its throttle.
    await nextTick()
    focusIn(missing.value === 'username' ? usernameField : passwordField)
    return
  }
  pending.value = true
  failure.value = null
  try {
    await session.signIn(username.value, password.value)
  } catch (e) {
    await explain(e)
    return
  } finally {
    pending.value = false
  }
  await router.replace(target.value)
}

async function explain(e: unknown) {
  if (e instanceof ApiError && e.status === 429) {
    startCountdown(e.retryAfter ?? FALLBACK_WAIT_SECONDS)
    return
  }
  if (e instanceof ApiError && e.status === 401) {
    failure.value = 'mismatch'
    password.value = ''
    // Wait for the field to re-render empty, then put the cursor where the fix is.
    await nextTick()
    focusIn(passwordField)
    return
  }
  // No answer, a 5xx or something unreadable: nothing is known about the credentials, so they are kept.
  failure.value = 'unreachable'
}
</script>

<template>
  <div class="dp-grain" aria-hidden="true"></div>
  <LocaleSwitch class="app-locale--corner" />
  <main class="si-wrap">
    <section class="si-story dp-stage" aria-labelledby="si-title">
      <div>
        <RouterLink class="dp-brand" :to="{ name: 'landing' }"><BrandMark /><span class="dp-brand__word">Composer</span></RouterLink>
        <p class="dp-eyebrow" style="margin-top: 28px">{{ m().eyebrow }}</p>
        <h2 id="si-title" class="dp-display">{{ m().title }}</h2>
      </div>
      <blockquote class="si-quote dp-voice-text" lang="tr">
        “Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder.”
        <small :lang="locale()">{{ m().gloss }}</small>
      </blockquote>
      <div class="si-facts">
        <span v-if="environment" class="dp-env" :class="{ 'dp-env--uat': isUat }"><b>{{ environment.toUpperCase() }}</b><span>{{ envNote }}</span></span>
        <span class="dp-tag">{{ m().exampleTag }}</span>
      </div>
    </section>

    <section class="si-side">
      <div class="dp-card si-card">
        <p class="dp-eyebrow">{{ m().signIn }}</p>
        <h1>{{ m().welcome }}</h1>

        <div v-if="expired || failure || locked" class="si-banners">
          <DpBanner v-if="expired" role="status" :title="m().expiredTitle">{{ m().expiredText }}</DpBanner>
          <DpBanner v-if="failure === 'mismatch'" tone="error" role="alert" :title="m().mismatchTitle">{{ m().mismatchText }}</DpBanner>
          <DpBanner v-if="failure === 'unreachable'" tone="error" role="alert" :title="m().unreachableTitle">{{ m().unreachableText }}</DpBanner>
          <!-- Announced once, with the length of the wait in words; the number that ticks is hidden from
               assistive tech, which would otherwise read every second. -->
          <DpBanner v-if="locked" tone="warning" role="alert" :title="m().throttledTitle">
            <span class="dp-sr">{{ m().waitSpoken(waitedSeconds) }}</span>
            <span aria-hidden="true">{{ m().waitShown }} <b data-testid="countdown">{{ m().seconds(secondsLeft) }}</b> {{ m().waitShownAfter }}</span>
          </DpBanner>
        </div>

        <form novalidate @submit.prevent="submit">
          <DpField
            ref="usernameField"
            v-model="username"
            :label="m().username"
            name="username"
            autocomplete="username"
            autocapitalize="none"
            spellcheck="false"
            required
            :error="missing === 'username' && username === '' ? m().needUsername : undefined"
          />
          <DpField
            ref="passwordField"
            v-model="password"
            :label="m().password"
            name="password"
            type="password"
            autocomplete="current-password"
            required
            :error="missing === 'password' && password === '' ? m().needPassword : undefined"
            :help="m().help"
          />
          <DpButton ref="submitButton" type="submit" variant="primary" block :loading="pending" :disabled="locked">{{ m().signIn }}<i class="dp-ico dp-ico--arrow" aria-hidden="true"></i></DpButton>
        </form>
        <p v-if="demoFilled" class="si-note" role="status" data-testid="demo-note">{{ m().demoFilled }}</p>
        <p class="si-note">{{ m().note }}</p>
      </div>
    </section>
  </main>
</template>
