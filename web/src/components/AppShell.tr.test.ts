import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory } from 'vue-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import App from '@/App.vue'
import { createAppRouter } from '@/router'
import { locale, setLocale } from '@/i18n'
import { useSessionStore } from '@/stores/session'
import { englishLeftovers } from '@/test/i18n'
import { jsonResponse, problemResponse, stubFetch } from '@/test/helpers'
import type { AppInfo } from '@/api'

const demoApp = (over: Partial<AppInfo> = {}): AppInfo => ({
  environment: 'demo',
  llm: { mode: 'demo', model: 'claude-opus-5-5' },
  user: { username: 'elif', display_name: 'Elif K.' },
  version: 'dev',
  pacing: { sms_per_sec: 100, email_per_sec: 100, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 90 },
  customers: 5000,
  ...over,
})

let mounted: VueWrapper | undefined
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.unstubAllGlobals()
})

async function shell(opts: { path?: string; app?: AppInfo | Response } = {}) {
  setLocale('tr')
  const pinia = createPinia()
  setActivePinia(pinia)
  const session = useSessionStore(pinia)
  session.user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }
  session.status = 'in'
  const answer = opts.app instanceof Response ? opts.app : jsonResponse(opts.app ?? demoApp())
  stubFetch((url) => {
    const path = String(url)
    if (path === '/v1/app') return answer.clone()
    if (path.startsWith('/v1/campaigns/')) return problemResponse(404, { code: 'not_found', detail: 'campaign not found' })
    if (path.startsWith('/v1/campaigns')) return jsonResponse({ campaigns: [], next: null })
    return new Response(null, { status: 204 })
  })
  const router = createAppRouter({ history: createMemoryHistory(), pinia })
  await router.push(opts.path ?? '/app')
  const wrapper = mount(App, { global: { plugins: [pinia, router] }, attachTo: document.body })
  mounted = wrapper
  await flushPromises()
  return { wrapper, router }
}

// The routed screen inside <main> is another task's; the shell's own text is the rail, the top bar and the banners.
const chrome = (w: VueWrapper) => [w.get('.dp-rail').text(), w.get('.dp-topbar').text(), w.find('.app-banner').exists() ? w.findAll('.app-banner').map((b) => b.text()).join(' ') : ''].join(' ')

describe('AppShell in Turkish', () => {
  it('names the navigation, the breadcrumbs and the skip link in Turkish', async () => {
    const { wrapper } = await shell({ path: '/app/c/0d3d2f1c-0000-4000-8000-000000000001/review' })
    expect(wrapper.get('a.dp-skip').text()).toBe('İçeriğe geç')
    expect(wrapper.get('aside.dp-rail').attributes('aria-label')).toBe('Uygulama')
    expect(wrapper.get('nav.dp-nav').attributes('aria-label')).toBe('Ana menü')
    expect(wrapper.get('nav.dp-crumbs').attributes('aria-label')).toBe('Sayfa yolu')
    expect(wrapper.findAll('a.dp-nav__item').map((a) => a.text())).toEqual(['Kampanyalar', 'Yeni kampanya', 'Sistem durumu'])
    expect(wrapper.findAll('.dp-crumbs li').map((c) => c.text())).toEqual(['Kampanyalar', 'Kampanya 0d3d2f1c', 'İncele'])
    expect(englishLeftovers(chrome(wrapper))).toEqual([])
  })

  it('says the environment, the mock LLM and the account in Turkish', async () => {
    const { wrapper } = await shell()
    expect(wrapper.get('.dp-env').text()).toContain('DEMO')
    expect(wrapper.get('.dp-env').text()).toContain('gerçek kimseye ulaşmaz')
    expect(wrapper.get('.dp-llm').text()).toBe('mock LLM')
    expect(wrapper.get('.dp-banner--mock').text()).toContain('Mock LLM')
    expect(wrapper.get('.dp-banner--mock').text()).toContain('doğrulama, gönderim ve takip ise gerçek')
    const avatar = wrapper.get('.dp-avatar')
    expect(avatar.attributes('aria-label')).toBe('Oturum açan: Elif K.')
    await avatar.trigger('click')
    expect(wrapper.get('[role="menu"]').attributes('aria-label')).toBe('Hesap')
    expect(wrapper.get('[role="menu"]').text()).toContain('Çıkış yap')
    expect(englishLeftovers(chrome(wrapper))).toEqual([])
  })

  it('says the UAT note in Turkish', async () => {
    const { wrapper } = await shell({ app: demoApp({ environment: 'uat' }) })
    expect(wrapper.get('.dp-env').text()).toContain('UAT')
    expect(englishLeftovers(wrapper.get('.dp-env').text())).toEqual([])
  })

  it('says it could not read the environment, with a Turkish retry button', async () => {
    const { wrapper } = await shell({ app: problemResponse(503, { code: 'unavailable', detail: 'down' }) })
    const alert = wrapper.get('[role="alert"]')
    expect(alert.text()).toContain('Ortam okunamadı')
    expect(alert.get('button').text()).toBe('Tekrar dene')
    expect(englishLeftovers(alert.text())).toEqual([])
  })

  it('has the switch in the top bar, before the account, and switching changes the same mounted shell', async () => {
    const { wrapper } = await shell()
    const bar = wrapper.get('.dp-topbar__meta')
    const buttons = bar.findAll('.app-locale button')
    expect(buttons.map((b) => b.text())).toEqual(['TR', 'EN'])
    expect(buttons[0]!.attributes('aria-pressed')).toBe('true')
    const kids = Array.from(bar.element.children)
    expect(kids.findIndex((k) => k.classList.contains('app-locale'))).toBeLessThan(kids.findIndex((k) => k.classList.contains('app-account')))

    await buttons[1]!.trigger('click')
    expect(locale()).toBe('en')
    expect(buttons[1]!.attributes('aria-pressed')).toBe('true')
    expect(wrapper.findAll('a.dp-nav__item').map((a) => a.text())).toEqual(['Campaigns', 'New campaign', 'Health'])
    expect(wrapper.get('a.dp-skip').text()).toBe('Skip to the content')
    expect(wrapper.get('.dp-env').text()).toContain('nothing reaches a real person')
    expect(wrapper.get('.dp-avatar').attributes('aria-label')).toBe('Signed in as Elif K.')
  })

  it('titles the page in the current language, and retitles it on a switch without navigating', async () => {
    const { router } = await shell()
    expect(router.currentRoute.value.name).toBe('campaigns')
    expect(document.title).toBe('Kampanyalar · Composer')
    setLocale('en')
    await flushPromises()
    expect(document.title).toBe('Campaigns · Composer')
    setLocale('tr')
    await flushPromises()
    expect(document.title).toBe('Kampanyalar · Composer')
  })
})
