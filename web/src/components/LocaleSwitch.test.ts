import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { locale, setLocale } from '@/i18n'
import LocaleSwitch from './LocaleSwitch.vue'

describe('LocaleSwitch', () => {
  it('is a labelled group of two toggle buttons, TR then EN, each with its own language mark and title', () => {
    const w = mount(LocaleSwitch)
    const group = w.get('[role="group"]')
    expect(group.attributes('aria-label')).toBe('Language')
    const [tr, en] = w.findAll('button')
    expect(tr!.text()).toBe('TR')
    expect(en!.text()).toBe('EN')
    expect(tr!.find('[lang]').attributes('lang')).toBe('tr')
    expect(en!.find('[lang]').attributes('lang')).toBe('en')
    expect(tr!.attributes('title')).toBe('Türkçe')
    expect(en!.attributes('title')).toBe('English')
    expect(tr!.attributes('type')).toBe('button')
  })

  it('shows the pressed state of the current language and follows a click', async () => {
    const w = mount(LocaleSwitch)
    const [tr, en] = w.findAll('button')
    expect(tr!.attributes('aria-pressed')).toBe('false')
    expect(en!.attributes('aria-pressed')).toBe('true')
    await tr!.trigger('click')
    expect(locale()).toBe('tr')
    expect(tr!.attributes('aria-pressed')).toBe('true')
    expect(en!.attributes('aria-pressed')).toBe('false')
    expect(w.get('[role="group"]').attributes('aria-label')).toBe('Dil')
    await en!.trigger('click')
    expect(locale()).toBe('en')
  })

  it('follows a switch made elsewhere', async () => {
    const w = mount(LocaleSwitch)
    setLocale('tr')
    await w.vm.$nextTick()
    expect(w.findAll('button')[0]!.attributes('aria-pressed')).toBe('true')
  })
})
