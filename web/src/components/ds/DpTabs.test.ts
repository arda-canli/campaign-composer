import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { useMounts } from '@/test/mounting'
import DpTabs from './DpTabs.vue'

const mountDs = useMounts()

const TABS = [
  { id: 'sms', label: 'SMS' },
  { id: 'email', label: 'Email' },
  { id: 'ab', label: 'A/B variant', tag: 'extra' },
]

function tabs(modelValue = 'sms') {
  return mountDs(DpTabs, {
    props: { modelValue, tabs: TABS, label: 'Message' },
    slots: { 'panel-sms': '<p>SMS copy</p>', 'panel-email': '<p>Email copy</p>', 'panel-ab': '<p>Variant B</p>' },
  })
}
const tabEls = (w: ReturnType<typeof tabs>) => w.findAll('[role="tab"]')
const panels = (w: ReturnType<typeof tabs>) => w.findAll('[role="tabpanel"]')

describe('DpTabs markup (FE2b row 1)', () => {
  it('is the gallery tablist with a tab and a panel per tab, wired by id', () => {
    const w = tabs()
    const list = w.get('.dp-tabs')
    expect(list.attributes('role')).toBe('tablist')
    expect(list.attributes('aria-label')).toBe('Message')
    expect(tabEls(w).map((t) => [t.text(), t.classes().join(' '), t.attributes('type'), t.attributes('aria-selected')])).toEqual([
      ['SMS', 'dp-tab', 'button', 'true'],
      ['Email', 'dp-tab', 'button', 'false'],
      ['A/B variant extra', 'dp-tab', 'button', 'false'],
    ])
    expect(tabEls(w)[2]!.get('.dp-tag').text()).toBe('extra')
    tabEls(w).forEach((t, i) => {
      const p = panels(w)[i]!
      expect(p.classes()).toEqual(['dp-tabpanel'])
      expect(t.attributes('aria-controls')).toBe(p.attributes('id'))
      expect(p.attributes('aria-labelledby')).toBe(t.attributes('id'))
    })
  })

  it('shows only the selected panel, and only the selected tab is a tab stop', () => {
    const w = tabs('email')
    expect(panels(w).map((p) => p.attributes('hidden') !== undefined)).toEqual([true, false, true])
    expect(panels(w)[1]!.text()).toBe('Email copy')
    expect(tabEls(w).map((t) => t.attributes('tabindex'))).toEqual(['-1', '0', '-1'])
  })

  it('hides the other panels from the markup itself, so it holds before the tablist is wired or off the document', () => {
    // Not attached: motion.tabs cannot find the panels by id, so only the rendered hidden can do it.
    const w = mount(DpTabs, { props: { modelValue: 'email', tabs: TABS, label: 'Message' }, slots: { 'panel-sms': 'a', 'panel-email': 'b', 'panel-ab': 'c' } })
    expect(w.findAll('[role="tabpanel"]').map((p) => p.attributes('hidden') !== undefined)).toEqual([true, false, true])
    w.unmount()
  })

  it('starts on the first tab when the value is not one of them', () => {
    const w = tabs('nope')
    expect(tabEls(w).map((t) => t.attributes('aria-selected'))).toEqual(['true', 'false', 'false'])
  })
})

describe('DpTabs interaction (FE2b row 2)', () => {
  it('a click selects the tab, shows its panel and emits both the model update and change', async () => {
    const w = tabs()
    await tabEls(w)[1]!.trigger('click')
    expect(tabEls(w).map((t) => t.attributes('aria-selected'))).toEqual(['false', 'true', 'false'])
    expect(panels(w).map((p) => p.attributes('hidden') !== undefined)).toEqual([true, false, true])
    expect(w.emitted('update:modelValue')).toEqual([['email']])
    expect(w.emitted('change')).toEqual([[{ id: 'email', index: 1 }]])
  })

  it.each([
    ['ArrowRight', 'sms', 'email', 1],
    ['ArrowLeft', 'sms', 'ab', 2], // wraps
    ['Home', 'ab', 'sms', 0],
    ['End', 'sms', 'ab', 2],
  ])('%s on %s selects %s and focuses it', async (key, from, to, index) => {
    const w = tabs(from)
    const start = tabEls(w)[TABS.findIndex((t) => t.id === from)]!
    ;(start.element as HTMLElement).focus()
    await start.trigger('keydown', { key })
    expect(w.emitted('update:modelValue')).toEqual([[to]])
    expect(w.emitted('change')).toEqual([[{ id: to, index }]])
    expect(document.activeElement).toBe(tabEls(w)[index]!.element)
  })

  it('follows the model: a new modelValue selects that tab without emitting', async () => {
    const w = tabs()
    await w.setProps({ modelValue: 'ab' })
    expect(tabEls(w).map((t) => t.attributes('aria-selected'))).toEqual(['false', 'false', 'true'])
    expect(panels(w).map((p) => p.attributes('hidden') !== undefined)).toEqual([true, true, false])
    expect(w.emitted('update:modelValue')).toBeUndefined()
    expect(w.emitted('change')).toBeUndefined()
  })

  it('does not emit anything just for being mounted', () => {
    const w = tabs('email')
    expect(w.emitted('update:modelValue')).toBeUndefined()
    expect(w.emitted('change')).toBeUndefined()
  })

  it('works without a v-model: it keeps its own selection', async () => {
    const w = mountDs(DpTabs, { props: { tabs: TABS, label: 'Message' }, slots: { 'panel-sms': 'a', 'panel-email': 'b' } })
    await tabEls(w)[1]!.trigger('click')
    expect(tabEls(w).map((t) => t.attributes('aria-selected'))).toEqual(['false', 'true', 'false'])
  })

  it('wires a new set of tabs when the list changes', async () => {
    const w = tabs()
    await w.setProps({ tabs: [{ id: 'sms', label: 'SMS' }, { id: 'push', label: 'Push' }] })
    expect(tabEls(w).map((t) => t.text())).toEqual(['SMS', 'Push'])
    await tabEls(w)[1]!.trigger('click')
    expect(w.emitted('update:modelValue')).toEqual([['push']])
  })
})
