<script setup lang="ts">
// The app shell of the approved mock (.dp-shell: rail, top bar, main). Every
// product screen renders inside it. The classes and ARIA come from system.css
// and the mock; this component only fills them with live data.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import BrandMark from '@/components/BrandMark.vue'
import DpToastHost from '@/components/ds/DpToastHost.vue'
import LocaleSwitch from '@/components/LocaleSwitch.vue'
import { shell as m } from '@/components/messages'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { crumbsFor } from '@/utils/crumbs'
import { initials } from '@/utils/initials'

const route = useRoute()
const router = useRouter()
const app = useAppStore()
const session = useSessionStore()

onMounted(() => {
  void app.load()
  document.addEventListener('pointerdown', closeOnOutsidePointer)
})
onBeforeUnmount(() => document.removeEventListener('pointerdown', closeOnOutsidePointer))

// The create flow keeps "New campaign" lit, as in the mocks; see router.ts meta.section.
const nav = computed(
  () =>
    [
      { name: 'campaigns', label: m().nav.campaigns, icon: 'list', section: 'campaigns', extra: '' },
      { name: 'new', label: m().nav.new, icon: 'plus', section: 'new', extra: 'dp-nav__item--new' },
      { name: 'system', label: m().nav.system, icon: 'system', section: 'system', extra: '' },
    ] as const,
)

const crumbs = computed(() => crumbsFor(String(route.name ?? ''), route.params))

const isUat = computed(() => app.environment === 'uat')
const envNote = computed(() => (isUat.value ? m().envUat : m().envDemo))
const mockLlm = computed(() => app.llm?.mode === 'demo')

const displayName = computed(() => session.user?.display_name ?? '')
const letters = computed(() => initials(displayName.value))

// --- account menu -------------------------------------------------------------
const accountEl = useTemplateRef<HTMLElement>('account')
const avatarEl = useTemplateRef<HTMLButtonElement>('avatar')
const menuOpen = ref(false)

async function toggleMenu() {
  menuOpen.value = !menuOpen.value
  if (menuOpen.value) {
    await nextTick()
    accountEl.value?.querySelector<HTMLElement>('[role="menuitem"]')?.focus()
  }
}

function closeMenu(returnFocus: boolean) {
  menuOpen.value = false
  if (returnFocus) avatarEl.value?.focus()
}

function closeOnOutsidePointer(event: PointerEvent) {
  if (menuOpen.value && !accountEl.value?.contains(event.target as Node)) menuOpen.value = false
}

async function signOut() {
  menuOpen.value = false
  try {
    await session.signOut()
  } catch {
    // The server could not be reached, so the cookie may outlive this page. The
    // page has forgotten the user either way, and leaving is still right.
  }
  app.reset()
  await router.replace({ name: 'signin' })
}
</script>

<template>
  <div class="dp-grain" aria-hidden="true"></div>
  <a class="dp-skip" href="#main">{{ m().skip }}</a>

  <div class="dp-app">
    <div class="dp-shell">
      <aside class="dp-rail" :aria-label="m().rail">
        <RouterLink v-slot="{ href, navigate }" :to="{ name: 'campaigns' }" custom>
          <a class="dp-brand" :href="href" @click="navigate">
            <BrandMark /><span class="dp-brand__word">Composer</span>
          </a>
        </RouterLink>
        <nav class="dp-nav" :aria-label="m().main">
          <RouterLink v-for="item in nav" :key="item.name" v-slot="{ href, navigate }" :to="{ name: item.name }" custom>
            <a
              class="dp-nav__item"
              :class="item.extra"
              :href="href"
              :aria-current="route.meta.section === item.section ? 'page' : undefined"
              @click="navigate"
            >
              <i class="dp-ico" :class="`dp-ico--${item.icon}`" aria-hidden="true"></i
              ><span class="dp-nav__label">{{ item.label }}</span>
            </a>
          </RouterLink>
        </nav>
        <p class="dp-rail__foot">Composer{{ app.info ? ` ${app.info.version}` : '' }}</p>
      </aside>

      <header class="dp-topbar">
        <div class="dp-topbar__lead">
          <nav class="dp-crumbs" :aria-label="m().breadcrumb">
            <ol>
              <li v-for="crumb in crumbs" :key="crumb.label">
                <RouterLink v-if="crumb.to" :to="crumb.to">{{ crumb.label }}</RouterLink>
                <span v-else :aria-current="crumb.current ? 'page' : undefined">{{ crumb.label }}</span>
              </li>
            </ol>
          </nav>
        </div>
        <div class="dp-topbar__meta">
          <!-- F6: the environment is always visible once known. Nothing is shown before then rather than a guess. -->
          <span v-if="app.environment" class="dp-env" :class="{ 'dp-env--uat': isUat }">
            <b>{{ isUat ? 'UAT' : 'DEMO' }}</b><span>{{ envNote }}</span>
          </span>
          <span v-if="app.llm" class="dp-llm" :class="{ 'dp-llm--mock': mockLlm }">
            <i class="dp-ico dp-ico--spark" aria-hidden="true"></i>{{ mockLlm ? m().mockLlm : app.llm.model }}
          </span>
          <LocaleSwitch />
          <div ref="account" class="app-account">
            <button
              ref="avatar"
              type="button"
              class="dp-avatar app-avatar-btn"
              aria-haspopup="menu"
              :aria-expanded="menuOpen ? 'true' : 'false'"
              :aria-label="m().signedInAs(displayName)"
              :title="displayName"
              @click="toggleMenu"
            >
              {{ letters }}
            </button>
            <div v-if="menuOpen" class="app-menu" role="menu" :aria-label="m().account" @keydown.esc="closeMenu(true)">
              <span class="app-menu__who">{{ m().signedInLabel }} <b>{{ displayName }}</b></span>
              <button type="button" class="app-menu__item" role="menuitem" @click="signOut">
                <i class="dp-ico dp-ico--lock dp-ico--sm" aria-hidden="true"></i>{{ m().signOut }}
              </button>
            </div>
          </div>
        </div>
      </header>

      <main id="main" class="dp-main">
        <!-- D-010: the mock LLM must be impossible to miss, so it sits above every screen. -->
        <div v-if="mockLlm" class="dp-banner dp-banner--mock app-banner">
          <i class="dp-ico dp-ico--spark" aria-hidden="true"></i>
          <div class="dp-banner__body">
            <span class="dp-banner__title">{{ m().mockBannerTitle }}</span>
            <span class="dp-banner__text">{{ m().mockBannerText }}</span>
          </div>
        </div>
        <div v-if="app.error" class="dp-banner dp-banner--error app-banner" role="alert">
          <i class="dp-ico dp-ico--alert" aria-hidden="true"></i>
          <div class="dp-banner__body">
            <span class="dp-banner__title">{{ m().envErrorTitle }}</span>
            <span class="dp-banner__text">{{ m().envErrorText }}</span>
          </div>
          <div class="dp-banner__actions">
            <button type="button" class="dp-btn dp-btn--secondary dp-btn--sm" @click="app.load()">
              <i class="dp-ico dp-ico--replay dp-ico--sm" aria-hidden="true"></i>{{ m().retry }}
            </button>
          </div>
        </div>
        <RouterView />
      </main>
    </div>
  </div>
  <!-- The one place toasts appear (useToast): mounted here so the live region exists before the first one. -->
  <DpToastHost />
</template>
