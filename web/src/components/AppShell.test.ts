import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory } from 'vue-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import App from '@/App.vue'
import { useToast } from '@/components/ds'
import { createAppRouter } from '@/router'
import { useSessionStore } from '@/stores/session'
import { system } from '@/test/fixtures'
import { callsTo, jsonResponse, problemResponse, stubFetch } from '@/test/helpers'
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

async function mountApp(opts: { path?: string; app?: AppInfo | Response; displayName?: string } = {}) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const session = useSessionStore(pinia)
  session.user = { username: 'elif', display_name: opts.displayName ?? 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }
  session.status = 'in'

  const appAnswer = opts.app instanceof Response ? opts.app : jsonResponse(opts.app ?? demoApp())
  // The routed screen (Campaigns, at /app) loads its own data inside the shell, so it gets plausible answers too.
  const fetchMock = stubFetch((url) => {
    const path = String(url)
    if (path === '/v1/app') return appAnswer.clone()
    if (path === '/v1/campaigns' || path.startsWith('/v1/campaigns?')) return jsonResponse({ campaigns: [], next: null })
    // One campaign is not the list: the review, approve and live screens read it, and a list in its place is not
    // a campaign. The shell is under test here, so those screens meet a campaign that is not there.
    if (path.startsWith('/v1/campaigns/')) return problemResponse(404, { code: 'not_found', detail: 'campaign not found' })
    if (path === '/v1/system') return jsonResponse(system())
    return new Response(null, { status: 204 })
  })

  const router = createAppRouter({ history: createMemoryHistory(), pinia })
  await router.push(opts.path ?? '/app')
  const wrapper = mount(App, { global: { plugins: [pinia, router] }, attachTo: document.body })
  await flushPromises()
  return { wrapper, router, session, fetchMock }
}

let mounted: VueWrapper | undefined
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.unstubAllGlobals()
})

async function shell(opts: Parameters<typeof mountApp>[0] = {}) {
  const got = await mountApp(opts)
  mounted = got.wrapper
  return got
}

describe('AppShell (row 6)', () => {
  it('keeps the structure, classes and landmarks of the approved mock', async () => {
    const { wrapper } = await shell()
    expect(wrapper.find('.dp-app > .dp-shell > aside.dp-rail').attributes('aria-label')).toBe('App')
    expect(wrapper.find('.dp-shell > header.dp-topbar').exists()).toBe(true)
    expect(wrapper.find('.dp-shell > main.dp-main#main').exists()).toBe(true)
    expect(wrapper.find('.dp-rail .dp-brand').text()).toContain('Composer')
    expect(wrapper.find('nav.dp-nav').attributes('aria-label')).toBe('Main')
    expect(wrapper.find('nav.dp-crumbs').attributes('aria-label')).toBe('Breadcrumb')
    expect(wrapper.find('a.dp-skip').attributes('href')).toBe('#main')
    expect(wrapper.find('.dp-grain').attributes('aria-hidden')).toBe('true')
  })

  it('shows the DEMO environment badge from /v1/app and loads it once', async () => {
    const { wrapper, fetchMock } = await shell()
    const env = wrapper.get('.dp-env')
    expect(env.text()).toContain('DEMO')
    expect(env.text()).toContain('nothing reaches a real person')
    expect(env.classes()).not.toContain('dp-env--uat')
    expect(callsTo(fetchMock, 'GET', '/v1/app')).toBe(1)
  })

  it('shows the UAT badge, with its own variant, for the uat environment', async () => {
    const { wrapper } = await shell({ app: demoApp({ environment: 'uat' }) })
    const env = wrapper.get('.dp-env')
    expect(env.classes()).toContain('dp-env--uat')
    expect(env.text()).toContain('UAT')
    expect(env.text()).not.toContain('DEMO')
  })

  it('shows the mock LLM badge and the mock banner only when the LLM mode is demo', async () => {
    const { wrapper } = await shell()
    const llm = wrapper.get('.dp-llm')
    expect(llm.classes()).toContain('dp-llm--mock')
    expect(llm.text()).toBe('mock LLM')
    const banner = wrapper.get('.dp-banner--mock')
    expect(banner.text()).toContain('Mock LLM')
    expect(banner.text()).toContain('scripted stand-in drafts proposals; validation, sending and tracking are real')
  })

  it('shows the model name and no banner when Claude is real', async () => {
    const { wrapper } = await shell({ app: demoApp({ llm: { mode: 'anthropic', model: 'claude-opus-5-5' } }) })
    const llm = wrapper.get('.dp-llm')
    expect(llm.classes()).not.toContain('dp-llm--mock')
    expect(llm.text()).toBe('claude-opus-5-5')
    expect(wrapper.find('.dp-banner--mock').exists()).toBe(false)
  })

  it('puts the mock banner under the top bar, before the page', async () => {
    const { wrapper } = await shell()
    const main = wrapper.get('main.dp-main')
    expect(main.element.firstElementChild?.classList.contains('dp-banner--mock')).toBe(true)
    expect(wrapper.find('header.dp-topbar .dp-banner--mock').exists()).toBe(false)
  })

  it('shows no environment or LLM badge until /v1/app has answered, and an alert if it cannot', async () => {
    const { wrapper } = await shell({ app: new Response('{}', { status: 503, headers: { 'Content-Type': 'application/problem+json' } }) })
    expect(wrapper.find('.dp-env').exists()).toBe(false)
    expect(wrapper.find('.dp-llm').exists()).toBe(false)
    const alert = wrapper.get('.dp-banner--error[role="alert"]')
    expect(alert.text()).toContain('environment')
  })

  it('shows the initials of the display name on the avatar, named for assistive tech', async () => {
    const { wrapper } = await shell()
    const avatar = wrapper.get('.dp-avatar')
    expect(avatar.text()).toBe('EK')
    expect(avatar.attributes('aria-label')).toBe('Signed in as Elif K.')
  })

  it('lists Campaigns, New campaign and System with the right targets', async () => {
    const { wrapper } = await shell()
    const items = wrapper.findAll('.dp-nav__item')
    expect(items.map((a) => a.text())).toEqual(['Campaigns', 'New campaign', 'System'])
    expect(items.map((a) => a.attributes('href'))).toEqual(['/app', '/app/new', '/app/system'])
    expect(items[1]?.classes()).toContain('dp-nav__item--new')
  })

  it.each([
    ['/app', 'Campaigns'],
    ['/app/new', 'New campaign'],
    ['/app/system', 'System'],
    // The create flow keeps "New campaign" lit, as in the mocks; a campaign's life after that keeps "Campaigns".
    ['/app/c/123/review', 'New campaign'],
    ['/app/c/123/approve', 'New campaign'],
    ['/app/c/123/live', 'Campaigns'],
    ['/app/c/123/report', 'Campaigns'],
  ])('marks exactly one nav item current on %s: %s', async (path, current) => {
    const { wrapper } = await shell({ path })
    const marked = wrapper.findAll('.dp-nav__item').filter((a) => a.attributes('aria-current') !== undefined)
    expect(marked.map((a) => a.text())).toEqual([current])
    expect(marked[0]?.attributes('aria-current')).toBe('page')
  })

  it('moves aria-current when the route changes', async () => {
    const { wrapper, router } = await shell({ path: '/app' })
    await router.push('/app/system')
    await flushPromises()
    const marked = wrapper.findAll('.dp-nav__item').filter((a) => a.attributes('aria-current') !== undefined)
    expect(marked.map((a) => a.text())).toEqual(['System'])
  })

  it('renders breadcrumbs for the route, the last one current', async () => {
    const { wrapper } = await shell({ path: '/app/c/0d3d2f1c-0000-4000-8000-000000000001/review' })
    const crumbs = wrapper.findAll('.dp-crumbs li')
    expect(crumbs.map((c) => c.text())).toEqual(['Campaigns', 'Campaign 0d3d2f1c', 'Review'])
    expect(crumbs[0]?.find('a').attributes('href')).toBe('/app')
    expect(crumbs[2]?.find('[aria-current="page"]').exists()).toBe(true)
  })

  it('renders the routed placeholder, which says which task builds it', async () => {
    // The furthest screen still to be built: each task that replaces a placeholder moves this one on.
    const { wrapper } = await shell({ path: '/app/c/0d3d2f1c-0000-4000-8000-000000000001/report' })
    expect(wrapper.get('[data-testid="placeholder-task"]').text()).toBe('Built in FE7')
  })

  it('offers sign-out from the avatar menu: it ends the session and goes to /signin', async () => {
    const { wrapper, router, session, fetchMock } = await shell({ path: '/app/system' })
    expect(wrapper.find('[role="menu"]').exists()).toBe(false)

    const button = wrapper.get('button.dp-avatar')
    expect(button.attributes('aria-haspopup')).toBe('menu')
    expect(button.attributes('aria-expanded')).toBe('false')
    await button.trigger('click')
    expect(button.attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('[role="menu"]').text()).toContain('Elif K.')

    await wrapper.get('[role="menuitem"]').trigger('click')
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('signin'))

    expect(callsTo(fetchMock, 'DELETE', '/v1/session')).toBe(1)
    expect(session.user).toBeNull()
  })

  it('has the one toast host (FE2b), so any screen\'s toast lands in a live region that already exists', async () => {
    const { wrapper } = await shell()
    const hosts = wrapper.findAll('.dp-toasts')
    expect(hosts).toHaveLength(1)
    expect(hosts[0]?.attributes('role')).toBe('status')
    expect(hosts[0]?.attributes('aria-live')).toBe('polite')
    useToast().show('Draft saved.', { timeout: 0 })
    expect(document.querySelectorAll('.dp-toasts')).toHaveLength(1)
    expect(hosts[0]?.find('.dp-toast').exists()).toBe(true)
  })

  it('closes the avatar menu on Escape', async () => {
    const { wrapper } = await shell()
    await wrapper.get('button.dp-avatar').trigger('click')
    expect(wrapper.find('[role="menu"]').exists()).toBe(true)
    await wrapper.get('[role="menu"]').trigger('keydown', { key: 'Escape' })
    expect(wrapper.find('[role="menu"]').exists()).toBe(false)
  })
})
