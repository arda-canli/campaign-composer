import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { AppInfo } from '@/api'
import { locale, setLocale } from '@/i18n'
import { useAppStore } from '@/stores/app'
import { englishLeftovers } from '@/test/i18n'
import { problemResponse } from '@/test/helpers'
import { serve, type Handler } from '@/test/serve'
import SignIn from './SignIn.vue'

const Page = { template: '<div />' }
let mounted: VueWrapper | undefined

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-28T09:00:00Z'))
  setLocale('tr')
})
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

async function open(path = '/signin', handlers: Record<string, Handler> = {}, env?: AppInfo['environment']) {
  const pinia = createPinia()
  setActivePinia(pinia)
  if (env) useAppStore(pinia).info = { environment: env } as AppInfo
  serve({ 'GET /v1/session': () => problemResponse(401, { code: 'unauthenticated' }), ...handlers })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'landing', component: Page },
      { path: '/signin', name: 'signin', component: SignIn },
      { path: '/app', name: 'campaigns', component: Page },
    ],
  })
  await router.push(path)
  await router.isReady()
  const w = mount({ template: '<RouterView />' }, { global: { plugins: [pinia, router] }, attachTo: document.body })
  mounted = w
  await flushPromises()
  return w
}

async function submit(w: VueWrapper, user = 'elif', pass = 'x') {
  await w.get('input[name="username"]').setValue(user)
  await w.get('input[name="password"]').setValue(pass)
  await w.get('form').trigger('submit')
  await flushPromises()
}

// The example brief is Turkish data on purpose.
const leftovers = (w: VueWrapper) => englishLeftovers(w.text())

describe('SignIn in Turkish', () => {
  it('reads Turkish: the pitch, the form, the help and the note', async () => {
    const w = await open('/signin', {}, 'demo')
    expect(w.get('h1').text()).toBe('Tekrar hoş geldiniz')
    expect(w.get('h2').text()).toBe('Matbaa hazır, sıra sizde.')
    expect(w.findAll('label').map((l) => l.text())).toEqual(['Kullanıcı adı', 'Şifre'])
    expect(w.get('button[type="submit"]').text()).toBe('Giriş yap')
    expect(w.get('.dp-env').text()).toContain('gerçek kimseye ulaşmaz')
    expect(w.get('blockquote small').attributes('lang')).toBe('tr')
    expect(leftovers(w)).toEqual([])
  })

  it('asks for the missing field in Turkish', async () => {
    const w = await open()
    await w.get('form').trigger('submit')
    expect(w.text()).toContain('Kullanıcı adınızı girin')
    await w.get('input[name="username"]').setValue('elif')
    await w.get('form').trigger('submit')
    expect(w.text()).toContain('Şifrenizi girin')
    expect(leftovers(w)).toEqual([])
  })

  it('says a wrong password, an unreachable server and an ended session in Turkish', async () => {
    const wrong = await open('/signin', { 'POST /v1/session': () => problemResponse(401, { code: 'invalid_credentials' }) })
    await submit(wrong)
    expect(wrong.get('[role="alert"]').text()).toContain('Bilgiler eşleşmedi')
    expect(leftovers(wrong)).toEqual([])
    wrong.unmount()

    const down = await open('/signin', { 'POST /v1/session': () => problemResponse(503, { code: 'unavailable' }) })
    await submit(down)
    expect(down.get('[role="alert"]').text()).toContain('Giriş yapılamadı')
    expect(down.get('[role="alert"]').text()).toContain('Sunucuya ulaşılamadı')
    expect(leftovers(down)).toEqual([])
    down.unmount()

    const expired = await open('/signin?reason=expired')
    expect(expired.get('[role="status"]').text()).toContain('Oturumunuz sona erdi')
    expect(leftovers(expired)).toEqual([])
  })

  it('counts the throttle down in Turkish, in words for assistive tech and in seconds on screen', async () => {
    const w = await open('/signin', { 'POST /v1/session': () => problemResponse(429, { code: 'too_many_attempts' }, { 'Retry-After': '12' }) })
    await submit(w)
    const banner = w.get('[role="alert"]')
    expect(banner.text()).toContain('Çok fazla deneme')
    expect(banner.get('.dp-sr').text()).toBe('Tekrar denemeden önce yaklaşık 12 saniye bekleyin.')
    expect(w.get('[data-testid="countdown"]').text()).toBe('12 sn')
    expect(leftovers(w)).toEqual([])
  })

  it('has the switch in the corner, and switching changes the page without a reload', async () => {
    const w = await open()
    const buttons = w.findAll('.app-locale button')
    expect(buttons.map((b) => b.text())).toEqual(['TR', 'EN'])
    expect(w.get('.app-locale').classes()).toContain('app-locale--corner')
    await buttons[1]!.trigger('click')
    expect(locale()).toBe('en')
    expect(w.get('h1').text()).toBe('Welcome back')
    expect(w.get('blockquote small').attributes('lang')).toBe('en')
  })
})

describe('SignIn pre-filled demo account in Turkish', () => {
  it('says so in Turkish', async () => {
    const w = await open('/signin', { 'GET /v1/session/demo': () => ({ username: 'zeynep', password: 'p' }) })
    expect(w.get('[data-testid="demo-note"]').text()).toBe('Demo hesabı sizin için dolduruldu.')
    expect(englishLeftovers(w.get('[data-testid="demo-note"]').text())).toEqual([])
  })
})
