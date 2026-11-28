import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { AppInfo } from '@/api'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { jsonResponse, problemResponse } from '@/test/helpers'
import { bodyOf, serve, type Handler } from '@/test/serve'
import SignIn from './SignIn.vue'

const NOW = new Date('2026-11-28T09:00:00Z')
const ELIF = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T21:00:00Z' }
const Page = { template: '<div />' }

let mounted: VueWrapper | undefined

beforeEach(() => {
  // The countdown moves only when a test says so; promises stay real.
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(NOW)
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

interface Opts {
  /** Backend answers beyond the defaults. POST /v1/session defaults to a successful sign-in. */
  handlers?: Record<string, Handler>
  /** Prepares the stores before the screen mounts (a session that is already known, an app answer). */
  before?: (stores: { session: ReturnType<typeof useSessionStore>; app: ReturnType<typeof useAppStore> }) => void
}

async function open(path = '/signin', opts: Opts = {}) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const stores = { session: useSessionStore(pinia), app: useAppStore(pinia) }
  opts.before?.(stores)
  const backend = serve({
    // Nobody is signed in unless a test says so.
    'GET /v1/session': () => problemResponse(401, { code: 'unauthenticated' }),
    'POST /v1/session': () => ELIF,
    ...opts.handlers,
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'landing', component: Page },
      { path: '/signin', name: 'signin', component: SignIn },
      { path: '/app', name: 'campaigns', component: Page },
      { path: '/app/c/:id/live', name: 'live', component: Page },
    ],
  })
  await router.push(path)
  await router.isReady()
  const w = mount({ template: '<RouterView />' }, { global: { plugins: [pinia, router] }, attachTo: document.body })
  mounted = w
  await flushPromises()
  return { w, router, backend, ...stores }
}

const username = (w: VueWrapper) => w.get<HTMLInputElement>('input[name="username"]')
const password = (w: VueWrapper) => w.get<HTMLInputElement>('input[name="password"]')
const submitButton = (w: VueWrapper) => w.get<HTMLButtonElement>('button[type="submit"]')

/** Types the credentials and submits the form the way Enter does. */
async function signInWith(w: VueWrapper, user = 'elif', pass = 'a-password') {
  await username(w).setValue(user)
  await password(w).setValue(pass)
  await w.get('form').trigger('submit')
  await flushPromises()
}

const alertText = (w: VueWrapper) => w.find('[role="alert"]').text()
const countdown = (w: VueWrapper) => w.find('[data-testid="countdown"]').text()
const tooMany = (retryAfter: string | null) => () =>
  problemResponse(429, { code: 'too_many_attempts', detail: 'too many attempts' }, retryAfter === null ? {} : { 'Retry-After': retryAfter })
const wrongPassword = () => problemResponse(401, { code: 'invalid_credentials', detail: 'the username or password is incorrect' })

describe('the form', () => {
  it('has a username field that starts empty and a password field that starts empty, each tied to its label', async () => {
    const { w } = await open()
    expect(username(w).element.value).toBe('')
    expect(password(w).element.value).toBe('')
    expect(username(w).attributes('autocomplete')).toBe('username')
    expect(password(w).attributes('autocomplete')).toBe('current-password')
    expect(password(w).attributes('type')).toBe('password')
    for (const input of [username(w), password(w)]) {
      const label = w.get(`label[for="${input.attributes('id')}"]`)
      expect(label.text()).toMatch(/username|password/i)
    }
    expect(w.get('h1').text()).toBe('Welcome back')
  })

  it('shows no state banner on a plain visit: the mock\'s States block is a showcase, not content', async () => {
    const { w } = await open()
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.find('.dp-banner').exists()).toBe(false)
    expect(w.text()).not.toContain('States')
  })

  it('reads the story in order: the brand, the pitch, the Turkish example brief, and its English gloss', async () => {
    const { w } = await open()
    const story = w.get('section[aria-labelledby]')
    expect(story.get('#' + story.attributes('aria-labelledby')).text()).toBe('The press is ready when you are.')
    const quote = story.get('blockquote')
    expect(quote.attributes('lang')).toBe('tr')
    expect(quote.text()).toContain('Son 30 günde sepetine ürün ekleyip')
    expect(quote.get('small').attributes('lang')).toBe('en')
    expect(story.get('a.dp-brand').attributes('href')).toBe('/')
  })

  it('shows the environment tag only when the app store already has it', async () => {
    const without = await open()
    expect(without.w.find('.dp-env').exists()).toBe(false)
    without.w.unmount()
    mounted = undefined

    const { w } = await open('/signin', { before: ({ app }) => (app.info = { environment: 'demo' } as AppInfo) })
    expect(w.get('.dp-env').text()).toContain('DEMO')
  })
})

// Row 1
describe('signing in', () => {
  it('sends the credentials once, makes the store "in", and opens the app home when there is no next', async () => {
    const { w, router, session, backend } = await open()
    await signInWith(w, 'elif', 'a-password')

    expect(backend.to('/v1/session', 'POST')).toHaveLength(1)
    expect(bodyOf(backend, 'POST /v1/session')).toEqual({ username: 'elif', password: 'a-password' })
    expect(session.status).toBe('in')
    expect(session.user).toEqual(ELIF)
    expect(router.currentRoute.value.fullPath).toBe('/app')
  })

  it('returns to the page the visitor came for', async () => {
    const { w, router } = await open('/signin?next=/app/c/9/live')
    await signInWith(w)
    expect(router.currentRoute.value.fullPath).toBe('/app/c/9/live')
  })

  it('replaces /signin in the history, so Back does not return to the form', async () => {
    const { w, router } = await open('/signin?next=/app/c/9/live')
    const push = vi.spyOn(router, 'push')
    const replace = vi.spyOn(router, 'replace')
    await signInWith(w)
    // A push would leave the form one Back away.
    expect(push).not.toHaveBeenCalled()
    expect(replace).toHaveBeenCalledWith('/app/c/9/live')
  })

  // Row 2, end to end: the table is in auth/next.test.ts.
  it.each(['//evil.com', '/\\evil.com', 'https://evil.com/app', '/signin?next=/app'])('never follows next=%s', async (next) => {
    const { w, router } = await open('/signin?next=' + encodeURIComponent(next))
    await signInWith(w)
    expect(router.currentRoute.value.fullPath).toBe('/app')
  })

  it('does not send a request for an empty field, and puts the cursor on the first empty one', async () => {
    const { w, backend } = await open()
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(backend.to('/v1/session', 'POST')).toHaveLength(0)
    expect(document.activeElement).toBe(username(w).element)
    expect(w.text()).toContain('Enter your username')

    await username(w).setValue('elif')
    expect(w.text()).not.toContain('Enter your username')
    await w.get('form').trigger('submit')
    expect(backend.to('/v1/session', 'POST')).toHaveLength(0)
    expect(document.activeElement).toBe(password(w).element)
    expect(w.text()).toContain('Enter your password')
  })
})

// Row 3
describe('wrong credentials (401)', () => {
  it('shows the "didn\'t match" alert, clears and focuses the password, keeps the username, and stays on the page', async () => {
    const { w, router, session } = await open('/signin?next=/app/c/9/live', { handlers: { 'POST /v1/session': wrongPassword } })
    await signInWith(w, 'elif', 'wrong')

    expect(alertText(w)).toContain("That didn't match")
    expect(w.get('[role="alert"]').text()).toContain('Check the username and password and try again.')
    expect(document.activeElement).toBe(password(w).element)
    expect(password(w).element.value).toBe('')
    expect(username(w).element.value).toBe('elif')
    expect(router.currentRoute.value.fullPath).toBe('/signin?next=/app/c/9/live')
    expect(session.status).not.toBe('in')
  })

  it('lets the visitor try again, and a good answer then opens the app and removes the banner', async () => {
    let attempt = 0
    const { w, router } = await open('/signin', { handlers: { 'POST /v1/session': () => (++attempt === 1 ? wrongPassword() : ELIF) } })
    await signInWith(w, 'elif', 'wrong')
    expect(w.find('[role="alert"]').exists()).toBe(true)
    await signInWith(w, 'elif', 'right')
    expect(router.currentRoute.value.fullPath).toBe('/app')
  })

  it('removes the banner as soon as the next attempt starts', async () => {
    let attempt = 0
    let release!: (r: Response) => void
    const slow = new Promise<Response>((resolve) => (release = resolve))
    const { w } = await open('/signin', { handlers: { 'POST /v1/session': () => (++attempt === 1 ? wrongPassword() : slow) } })
    await signInWith(w, 'elif', 'wrong')
    expect(w.find('[role="alert"]').exists()).toBe(true)
    await signInWith(w, 'elif', 'again')
    expect(w.find('[role="alert"]').exists()).toBe(false)
    release(jsonResponse(ELIF))
    await flushPromises()
  })

  it('does not treat its own 401 as a lost session (no redirect with reason=expired)', async () => {
    const { router, w } = await open('/signin', { handlers: { 'POST /v1/session': wrongPassword } })
    await signInWith(w)
    expect(router.currentRoute.value.query.reason).toBeUndefined()
  })
})

// Row 4
describe('too many attempts (429)', () => {
  it('counts down from Retry-After to 0 on the clock, keeps the button disabled until then, and then removes the banner', async () => {
    const { w, backend } = await open('/signin', { handlers: { 'POST /v1/session': tooMany('42') } })
    await signInWith(w)

    expect(w.get('.dp-banner--warning').text()).toContain('Too many attempts')
    expect(countdown(w)).toBe('42 s')
    expect(submitButton(w).element.disabled).toBe(true)

    await vi.advanceTimersByTimeAsync(1000)
    expect(countdown(w)).toBe('41 s')
    await vi.advanceTimersByTimeAsync(29_000)
    expect(countdown(w)).toBe('12 s')
    expect(submitButton(w).element.disabled).toBe(true)

    await vi.advanceTimersByTimeAsync(11_000)
    expect(countdown(w)).toBe('1 s')
    expect(submitButton(w).element.disabled).toBe(true)

    await vi.advanceTimersByTimeAsync(1000)
    expect(w.find('.dp-banner--warning').exists()).toBe(false)
    expect(w.find('[data-testid="countdown"]').exists()).toBe(false)
    expect(submitButton(w).element.disabled).toBe(false)
    expect(backend.to('/v1/session', 'POST')).toHaveLength(1)
  })

  it('never shows 0 s while part of a second is left', async () => {
    const { w } = await open('/signin', { handlers: { 'POST /v1/session': tooMany('3') } })
    await signInWith(w)
    await vi.advanceTimersByTimeAsync(2500)
    expect(countdown(w)).toBe('1 s')
    expect(submitButton(w).element.disabled).toBe(true)
    await vi.advanceTimersByTimeAsync(500)
    expect(w.find('[data-testid="countdown"]').exists()).toBe(false)
  })

  it('refuses a submit while the countdown runs (Enter in a field still submits the form)', async () => {
    const { w, backend } = await open('/signin', { handlers: { 'POST /v1/session': tooMany('5') } })
    await signInWith(w)
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(backend.to('/v1/session', 'POST')).toHaveLength(1)

    await vi.advanceTimersByTimeAsync(5000)
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(backend.to('/v1/session', 'POST')).toHaveLength(2)
  })

  it('follows the clock, not the number of ticks: a throttled timer that wakes late still shows the right time', async () => {
    const { w } = await open('/signin', { handlers: { 'POST /v1/session': tooMany('42') } })
    await signInWith(w)
    // One jump of 30 s, as a background tab's timers behave.
    vi.setSystemTime(new Date(NOW.getTime() + 30_000))
    await vi.advanceTimersByTimeAsync(1000)
    expect(Number.parseInt(countdown(w), 10)).toBeLessThanOrEqual(12)
  })

  it('announces the warning once, with the number of seconds in words, and keeps the ticking number out of the reading', async () => {
    const { w } = await open('/signin', { handlers: { 'POST /v1/session': tooMany('42') } })
    await signInWith(w)
    const banner = w.get('.dp-banner--warning')
    expect(banner.attributes('role')).toBe('alert')
    expect(banner.find('[aria-hidden="true"] [data-testid="countdown"]').exists()).toBe(true)
    expect(banner.text()).toContain('42 seconds')
  })

  it('falls back to a short wait when the server did not say how long', async () => {
    const { w } = await open('/signin', { handlers: { 'POST /v1/session': tooMany(null) } })
    await signInWith(w)
    expect(countdown(w)).toBe('30 s')
  })

  it('stops its timer when the screen goes away', async () => {
    const { w } = await open('/signin', { handlers: { 'POST /v1/session': tooMany('42') } })
    await signInWith(w)
    expect(vi.getTimerCount()).toBeGreaterThan(0)
    w.unmount()
    mounted = undefined
    expect(vi.getTimerCount()).toBe(0)
  })
})

// Row 5
describe('a failure that is not about the credentials', () => {
  it.each([
    ['the network is down', () => new TypeError('Failed to fetch')],
    ['the server answers 500', () => problemResponse(500, { code: 'internal', detail: 'boom' })],
    ['a proxy answers 502 with HTML', () => new Response('<html>Bad gateway</html>', { status: 502, headers: { 'Content-Type': 'text/html' } })],
  ])('shows a neutral banner when %s, not "didn\'t match"', async (_name, answer) => {
    const { w, router, session } = await open('/signin', {
      handlers: {
        'POST /v1/session': () => {
          const got = answer()
          if (got instanceof Error) throw got
          return got
        },
      },
    })
    await signInWith(w, 'elif', 'a-password')

    expect(alertText(w)).toContain('Could not reach the server. Try again.')
    expect(w.text()).not.toContain("That didn't match")
    expect(w.find('.dp-banner--warning').exists()).toBe(false)
    // Nothing was learned about the password, so it is kept for the retry.
    expect(password(w).element.value).toBe('a-password')
    expect(submitButton(w).element.disabled).toBe(false)
    expect(router.currentRoute.value.name).toBe('signin')
    expect(session.status).not.toBe('in')
  })
})

// Row 6
describe('"Your session ended"', () => {
  it('shows with reason=expired, as information (not an error)', async () => {
    const { w } = await open('/signin?next=/app/c/9/live&reason=expired')
    const banner = w.get('.dp-banner')
    expect(banner.text()).toContain('Your session ended')
    expect(banner.text()).toContain('Sessions last 12 hours')
    expect(banner.classes()).not.toContain('dp-banner--error')
    expect(banner.attributes('role')).toBe('status')
  })

  it('is absent without it, and for any other reason', async () => {
    expect((await open('/signin?next=/app')).w.text()).not.toContain('Your session ended')
    mounted?.unmount()
    expect((await open('/signin?reason=whatever')).w.text()).not.toContain('Your session ended')
  })

  it('does not stop a sign-in from landing on the page that was open when the session ended', async () => {
    const { w, router } = await open('/signin?next=/app/c/9/live&reason=expired')
    await signInWith(w)
    expect(router.currentRoute.value.fullPath).toBe('/app/c/9/live')
  })
})

// Row 7
describe('a visitor who is already signed in', () => {
  it('goes straight to the app home when the store says so, without asking the server', async () => {
    const { router, backend } = await open('/signin', { before: ({ session }) => ((session.user = ELIF), (session.status = 'in')) })
    expect(router.currentRoute.value.fullPath).toBe('/app')
    expect(backend.asked).toEqual([])
  })

  it('goes to next when the server says the cookie is still good', async () => {
    const { router, backend } = await open('/signin?next=/app/c/9/live', { handlers: { 'GET /v1/session': () => ELIF } })
    expect(backend.to('/v1/session', 'GET')).toHaveLength(1)
    expect(router.currentRoute.value.fullPath).toBe('/app/c/9/live')
  })

  it('does not follow an unsafe next on the way out either', async () => {
    const { router } = await open('/signin?next=' + encodeURIComponent('//evil.com'), { before: ({ session }) => ((session.user = ELIF), (session.status = 'in')) })
    expect(router.currentRoute.value.fullPath).toBe('/app')
  })

  it('shows the form when the server says nobody is signed in', async () => {
    const { w, router } = await open('/signin')
    expect(router.currentRoute.value.name).toBe('signin')
    expect(w.find('form').exists()).toBe(true)
  })

  it('shows the form, without an alarm, when the server cannot be asked', async () => {
    const { w, router } = await open('/signin', {
      handlers: {
        'GET /v1/session': () => {
          throw new TypeError('Failed to fetch')
        },
      },
    })
    expect(router.currentRoute.value.name).toBe('signin')
    expect(w.find('form').exists()).toBe(true)
    expect(w.find('[role="alert"]').exists()).toBe(false)
  })

  it('does not ask the server when the store already knows nobody is signed in (the 401 redirect case)', async () => {
    const { w, backend } = await open('/signin?reason=expired', { before: ({ session }) => session.clear() })
    // The only request is the one for the demo account; the session is not asked.
    expect(backend.asked).toEqual(['GET /v1/session/demo'])
    expect(w.find('form').exists()).toBe(true)
  })
})

// Row 8
describe('a double submit', () => {
  it('sends one request while the first is in flight, and the button shows it is working', async () => {
    let release!: (r: Response) => void
    const slow = new Promise<Response>((resolve) => (release = resolve))
    const { w, router, backend } = await open('/signin', { handlers: { 'POST /v1/session': () => slow } })

    await username(w).setValue('elif')
    await password(w).setValue('a-password')
    await w.get('form').trigger('submit')
    await w.get('form').trigger('submit')
    await submitButton(w).trigger('click')
    await flushPromises()

    expect(backend.to('/v1/session', 'POST')).toHaveLength(1)
    expect(submitButton(w).element.disabled).toBe(true)
    expect(submitButton(w).attributes('aria-busy')).toBe('true')

    release(jsonResponse(ELIF))
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/app')
    expect(backend.to('/v1/session', 'POST')).toHaveLength(1)
  })

  it('works again after a failure', async () => {
    const { w, backend } = await open('/signin', { handlers: { 'POST /v1/session': wrongPassword } })
    await signInWith(w, 'elif', 'one')
    await signInWith(w, 'elif', 'two')
    expect(backend.to('/v1/session', 'POST')).toHaveLength(2)
  })
})

describe('the pre-filled demo account', () => {
  const demo = { username: 'zeynep', password: 'demo-pass' }
  const notFound = () => new Response('404 page not found', { status: 404 })

  it('fills both empty fields, says so, and puts the focus on the sign-in button', async () => {
    const { w } = await open('/signin', { handlers: { 'GET /v1/session/demo': () => demo } })
    expect(username(w).element.value).toBe('zeynep')
    expect(password(w).element.value).toBe('demo-pass')
    expect(w.get('[data-testid="demo-note"]').text()).toBe('The demo account is filled in for you.')
    expect(document.activeElement).toBe(submitButton(w).element)
  })

  it('asks once, and signing in with the filled fields posts them', async () => {
    const { w, backend } = await open('/signin', { handlers: { 'GET /v1/session/demo': () => demo } })
    expect(backend.to('/v1/session/demo')).toHaveLength(1)
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(bodyOf(backend, 'POST /v1/session')).toEqual(demo)
  })

  it('leaves the form empty and shows no note on a 404', async () => {
    const { w } = await open('/signin', { handlers: { 'GET /v1/session/demo': notFound } })
    expect(username(w).element.value).toBe('')
    expect(password(w).element.value).toBe('')
    expect(w.find('[data-testid="demo-note"]').exists()).toBe(false)
  })

  it('leaves the form empty when the call fails outright', async () => {
    const { w } = await open('/signin', { handlers: { 'GET /v1/session/demo': () => { throw new Error('offline') } } })
    expect(username(w).element.value).toBe('')
    expect(w.find('[data-testid="demo-note"]').exists()).toBe(false)
  })

  it('does not overwrite what was typed before the answer arrived (either field)', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    const { w } = await open('/signin', {
      handlers: { 'GET /v1/session/demo': async () => { await gate; return demo } },
    })
    await username(w).setValue('mert')
    release()
    await flushPromises()
    expect(username(w).element.value).toBe('mert')
    expect(password(w).element.value).toBe('')
    expect(w.find('[data-testid="demo-note"]').exists()).toBe(false)
  })

  it('does not ask a visitor who is already signed in', async () => {
    const { backend } = await open('/signin', {
      handlers: { 'GET /v1/session/demo': () => demo, 'GET /v1/session': () => ELIF },
    })
    expect(backend.to('/v1/session/demo')).toHaveLength(0)
  })
})
