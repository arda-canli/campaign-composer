import { describe, expect, it } from 'vitest'
import { useMounts } from '@/test/mounting'
import DpBanner from './DpBanner.vue'

const mountDs = useMounts()

describe('DpBanner (FE2b row 1)', () => {
  it.each([
    ['info', 'dp-banner', 'info'],
    ['warning', 'dp-banner dp-banner--warning', 'alert'],
    ['error', 'dp-banner dp-banner--error', 'alert'],
    ['mock', 'dp-banner dp-banner--mock', 'spark'],
    ['ok', 'dp-banner dp-banner--ok', 'check'],
  ] as const)('the %s tone has the gallery classes and its icon', (tone, classes, icon) => {
    const w = mountDs(DpBanner, { props: { tone, title: 'T' } })
    expect(w.classes().join(' ')).toBe(classes)
    const i = w.get('i.dp-ico')
    expect(i.classes()).toContain(`dp-ico--${icon}`)
    expect(i.attributes('aria-hidden')).toBe('true')
  })

  it('is the info tone by default', () => {
    expect(mountDs(DpBanner).classes()).toEqual(['dp-banner'])
  })

  it('has the body with a title and the text in the default slot', () => {
    const w = mountDs(DpBanner, { props: { title: 'SMS channel paused' }, slots: { default: 'The whole channel waits for Retry-After 1 s.' } })
    expect(w.get('.dp-banner__body > .dp-banner__title').text()).toBe('SMS channel paused')
    expect(w.get('.dp-banner__body > .dp-banner__text').text()).toBe('The whole channel waits for Retry-After 1 s.')
  })

  it('leaves out the title and the text when there are none', () => {
    const w = mountDs(DpBanner, { slots: { default: 'Only text' } })
    expect(w.find('.dp-banner__title').exists()).toBe(false)
    const t = mountDs(DpBanner, { props: { title: 'Only a title' } })
    expect(t.find('.dp-banner__text').exists()).toBe(false)
  })

  it('shows the actions slot in .dp-banner__actions, and no empty actions box otherwise', () => {
    const w = mountDs(DpBanner, { props: { tone: 'error', title: 'Invalid' }, slots: { actions: '<button class="dp-btn dp-btn--secondary dp-btn--sm" type="button">Edit copy</button>' } })
    expect(w.get('.dp-banner__actions button').text()).toBe('Edit copy')
    expect(mountDs(DpBanner, { props: { title: 'x' } }).find('.dp-banner__actions').exists()).toBe(false)
  })

  it('has no role by default, as in the gallery, and passes one through when the screen wants it announced', () => {
    expect(mountDs(DpBanner, { props: { tone: 'error' } }).attributes('role')).toBeUndefined()
    expect(mountDs(DpBanner, { props: { tone: 'error' }, attrs: { role: 'alert' } }).attributes('role')).toBe('alert')
  })
})
