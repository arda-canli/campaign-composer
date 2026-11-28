import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { englishLeftovers } from '@/test/i18n'
import { testRouter } from '@/test/router'
import NotFound from './NotFound.vue'

beforeEach(() => setLocale('tr'))

describe('NotFound', () => {
  it('is Turkish, and English on a switch', async () => {
    const router = testRouter()
    await router.isReady()
    const w = mount(NotFound, { global: { plugins: [router] } })
    expect(w.get('h1').text()).toBe('Bu adreste bir şey yok')
    expect(w.get('a').text()).toBe('Kampanyalara git')
    expect(englishLeftovers(w.text())).toEqual([])
    setLocale('en')
    await w.vm.$nextTick()
    expect(w.get('h1').text()).toBe('Nothing at this address')
    expect(w.get('a').text()).toBe('Go to campaigns')
  })
})
