import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useMounts } from '@/test/mounting'
import { useFrameClock } from '@/test/motionEnv'
import DpToastHost from './DpToastHost.vue'
import { useToast } from './useToast'

useFrameClock()
const mountDs = useMounts()

beforeEach(() => {
  vi.useFakeTimers()
})

describe('DpToastHost (FE2b rows 1 and 2)', () => {
  it('is one polite live region that exists before the first toast, so the first one is announced', () => {
    const w = mountDs(DpToastHost)
    expect(w.classes()).toEqual(['dp-toasts'])
    expect(w.attributes('role')).toBe('status')
    expect(w.attributes('aria-live')).toBe('polite')
    expect(w.element.children).toHaveLength(0)
  })

  it('toasts land inside the host, not in a second region', () => {
    const w = mountDs(DpToastHost)
    useToast().show('Draft saved.', { tone: 'ok', title: 'Saved.' })
    expect(document.querySelectorAll('.dp-toasts')).toHaveLength(1)
    const toast = w.get('.dp-toast')
    expect(toast.classes()).toEqual(['dp-toast', 'dp-toast--ok'])
    expect(toast.get('.dp-toast__text').text()).toBe('Saved. Draft saved.')
  })

  it('keeps its toasts when the host re-renders', async () => {
    const w = mountDs(DpToastHost)
    useToast().show('Stays', { timeout: 0 })
    w.vm.$forceUpdate()
    await nextTick()
    expect(w.findAll('.dp-toast')).toHaveLength(1)
  })
})

describe('useToast (FE2b row 2)', () => {
  it('show(text, {tone}) shows the toast and returns its handle', () => {
    mountDs(DpToastHost)
    const handle = useToast().show('crm is unavailable.', { tone: 'error' })
    expect(handle.el?.classList.contains('dp-toast--error')).toBe(true)
    expect(document.querySelectorAll('.dp-toast')).toHaveLength(1)
  })

  it('dismisses after the timeout: it leaves, then is removed', () => {
    mountDs(DpToastHost)
    const { el } = useToast().show('x', { timeout: 1000 })
    vi.advanceTimersByTime(1000)
    expect(el?.classList.contains('is-leaving')).toBe(true)
    vi.advanceTimersByTime(220)
    expect(el?.isConnected).toBe(false)
    expect(document.querySelectorAll('.dp-toast')).toHaveLength(0)
  })

  it('dismiss() and the Dismiss button remove it without waiting', () => {
    mountDs(DpToastHost)
    const toast = useToast()
    const a = toast.show('a', { timeout: 0 })
    a.dismiss()
    vi.advanceTimersByTime(220)
    expect(a.el?.isConnected).toBe(false)
    const b = toast.show('b', { timeout: 0 })
    b.el?.querySelector<HTMLElement>('.dp-toast__close')?.click()
    vi.advanceTimersByTime(220)
    expect(b.el?.isConnected).toBe(false)
  })

  it('an action is a button in the toast; clicking it runs the handler and dismisses the toast', () => {
    mountDs(DpToastHost)
    const onClick = vi.fn()
    const { el } = useToast().show('Campaign approved.', { tone: 'ok', timeout: 0, action: { label: 'Undo', onClick } })
    const button = el?.querySelector<HTMLButtonElement>('button.dp-toast__action')
    expect(button?.textContent).toBe('Undo')
    expect(button?.type).toBe('button')
    expect(button?.classList.contains('dp-btn')).toBe(true)
    // Before the dismiss button, so the keyboard meets the action first.
    expect(button?.nextElementSibling?.classList.contains('dp-toast__close')).toBe(true)
    button?.click()
    expect(onClick).toHaveBeenCalledTimes(1)
    expect(el?.classList.contains('is-leaving')).toBe(true)
  })

  it('a toast without an action has no action button', () => {
    mountDs(DpToastHost)
    const { el } = useToast().show('x')
    expect(el?.querySelector('.dp-toast__action')).toBeNull()
  })

  it('writes the text as text, never as markup', () => {
    mountDs(DpToastHost)
    const { el } = useToast().show('<img src=x onerror=alert(1)>', { action: { label: '<b>Undo</b>', onClick: () => {} } })
    expect(el?.querySelector('img')).toBeNull()
    expect(el?.querySelector('.dp-toast__action b')).toBeNull()
  })

  it('under reduced motion it is removed at once after leaving', () => {
    document.documentElement.setAttribute('data-dp-reduced', '')
    mountDs(DpToastHost)
    const handle = useToast().show('x', { timeout: 0 })
    handle.dismiss()
    vi.advanceTimersByTime(0)
    expect(handle.el?.isConnected).toBe(false)
  })
})
