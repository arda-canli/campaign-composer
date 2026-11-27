import { flushPromises } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { describe, expect, it, vi } from 'vitest'
import { useMounts } from '@/test/mounting'
import DpButton from './DpButton.vue'

const mountDs = useMounts()

const blank = { render: () => null }
function router() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: blank },
      { path: '/app/new', name: 'new', component: blank },
    ],
  })
}

describe('DpButton markup (FE2b row 1)', () => {
  it.each([
    ['primary', 'dp-btn dp-btn--primary'],
    ['secondary', 'dp-btn dp-btn--secondary'],
    ['ghost', 'dp-btn dp-btn--ghost'],
    ['danger', 'dp-btn dp-btn--danger'],
  ] as const)('the %s variant is a <button type="button"> with the gallery classes', (variant, classes) => {
    const w = mountDs(DpButton, { props: { variant }, slots: { default: 'Save draft' } })
    expect(w.element.tagName).toBe('BUTTON')
    expect(w.attributes('type')).toBe('button')
    expect(w.classes().join(' ')).toBe(classes)
    expect(w.text()).toBe('Save draft')
  })

  it('is secondary by default, as the gallery uses it for the common action', () => {
    expect(mountDs(DpButton).classes()).toContain('dp-btn--secondary')
  })

  it('maps size, icon and block to the gallery modifiers; the default size adds none', () => {
    expect(mountDs(DpButton, { props: { size: 'lg' } }).classes()).toContain('dp-btn--lg')
    expect(mountDs(DpButton, { props: { size: 'sm' } }).classes()).toContain('dp-btn--sm')
    expect(mountDs(DpButton).classes().some((c) => /dp-btn--(sm|lg|md)/.test(c))).toBe(false)
    const icon = mountDs(DpButton, { props: { icon: true, size: 'sm' }, attrs: { 'aria-label': 'Close' } })
    expect(icon.classes()).toEqual(expect.arrayContaining(['dp-btn--icon', 'dp-btn--sm']))
    expect(icon.attributes('aria-label')).toBe('Close')
    expect(mountDs(DpButton, { props: { block: true } }).classes()).toContain('dp-btn--block')
  })

  it('can be a submit button', () => {
    expect(mountDs(DpButton, { props: { type: 'submit' } }).attributes('type')).toBe('submit')
  })

  it('renders an icon the caller puts in the slot, after the label', () => {
    const w = mountDs(DpButton, { props: { variant: 'primary' }, slots: { default: 'Approve and send<i class="dp-ico dp-ico--arrow" aria-hidden="true"></i>' } })
    expect(w.find('i.dp-ico.dp-ico--arrow').attributes('aria-hidden')).toBe('true')
  })
})

describe('DpButton states (FE2b rows 1 and 2)', () => {
  // A listener prop, not emitted(): test-utils also records the native DOM click, so emitted('click')
  // would hold one even if the component swallowed it.
  it('click emits click', async () => {
    const onClick = vi.fn()
    const w = mountDs(DpButton, { props: { onClick } })
    await w.trigger('click')
    expect(onClick).toHaveBeenCalledTimes(1)
    expect(onClick.mock.calls[0]![0]).toBeInstanceOf(MouseEvent)
  })

  it('loading shows the gallery spinner, is aria-busy and disabled, and swallows clicks', async () => {
    const onClick = vi.fn()
    const w = mountDs(DpButton, { props: { loading: true, variant: 'primary', onClick }, slots: { default: 'Draft it' } })
    const spinner = w.find('.dp-spinner')
    expect(spinner.exists()).toBe(true)
    expect(spinner.attributes('aria-hidden')).toBe('true')
    expect(spinner.findAll('i')).toHaveLength(3)
    expect(w.attributes('disabled')).toBeDefined()
    expect(w.attributes('aria-busy')).toBe('true')
    expect(w.text()).toBe('Draft it')
    w.element.dispatchEvent(new MouseEvent('click', { bubbles: true })) // trigger() skips a disabled element
    expect(onClick).not.toHaveBeenCalled()
  })

  it('without loading there is no spinner and no aria-busy', () => {
    const w = mountDs(DpButton)
    expect(w.find('.dp-spinner').exists()).toBe(false)
    expect(w.attributes('aria-busy')).toBeUndefined()
    expect(w.attributes('disabled')).toBeUndefined()
  })

  it('the loading state ends when the prop does: enabled again and clickable', async () => {
    const onClick = vi.fn()
    const w = mountDs(DpButton, { props: { loading: true, onClick } })
    await w.setProps({ loading: false })
    expect(w.attributes('disabled')).toBeUndefined()
    await w.trigger('click')
    expect(onClick).toHaveBeenCalledTimes(1)
  })

  it('disabled is the native attribute and swallows clicks', async () => {
    const onClick = vi.fn()
    const w = mountDs(DpButton, { props: { disabled: true, onClick } })
    expect(w.attributes('disabled')).toBeDefined()
    w.element.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    expect(onClick).not.toHaveBeenCalled()
  })

  it('disabled with a tip stays focusable: aria-disabled and data-dp-tip instead of the attribute', async () => {
    const onClick = vi.fn()
    const w = mountDs(DpButton, { props: { disabled: true, tip: 'later', onClick } })
    expect(w.attributes('disabled')).toBeUndefined()
    expect(w.attributes('aria-disabled')).toBe('true')
    expect(w.attributes('data-dp-tip')).toBe('later')
    await w.trigger('click')
    expect(onClick).not.toHaveBeenCalled()
  })

  it('a tip alone does nothing: it only explains a disabled button', () => {
    const w = mountDs(DpButton, { props: { tip: 'later' } })
    expect(w.attributes('data-dp-tip')).toBeUndefined()
    expect(w.attributes('aria-disabled')).toBeUndefined()
  })
})

describe('DpButton as a router link (FE2b rows 1 and 2)', () => {
  it('renders an <a> with the same classes and the resolved href', async () => {
    const r = router()
    await r.push('/')
    const w = mountDs(DpButton, { props: { to: { name: 'new' }, variant: 'primary' }, slots: { default: 'New campaign' }, global: { plugins: [r] } })
    expect(w.element.tagName).toBe('A')
    expect(w.attributes('href')).toBe('/app/new')
    expect(w.classes().join(' ')).toBe('dp-btn dp-btn--primary')
    expect(w.attributes('type')).toBeUndefined()
  })

  it('a click navigates and also emits click', async () => {
    const r = router()
    await r.push('/')
    const onClick = vi.fn()
    const w = mountDs(DpButton, { props: { to: '/app/new', onClick }, global: { plugins: [r] } })
    await w.trigger('click')
    await flushPromises()
    expect(r.currentRoute.value.fullPath).toBe('/app/new')
    expect(onClick).toHaveBeenCalledTimes(1)
  })

  it('loading or disabled makes the link inert: no href, aria-disabled, no navigation, no click', async () => {
    const r = router()
    await r.push('/')
    const onClick = vi.fn()
    const w = mountDs(DpButton, { props: { to: '/app/new', loading: true, onClick }, global: { plugins: [r] } })
    expect(w.element.tagName).toBe('A')
    expect(w.attributes('href')).toBeUndefined()
    expect(w.attributes('aria-disabled')).toBe('true')
    expect(w.attributes('aria-busy')).toBe('true')
    expect(w.find('.dp-spinner').exists()).toBe(true)
    await w.trigger('click')
    await flushPromises()
    expect(r.currentRoute.value.fullPath).toBe('/')
    expect(onClick).not.toHaveBeenCalled()
  })
})
