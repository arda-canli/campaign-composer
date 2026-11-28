import { circle } from './circle'
import { clamp, mk, noop } from './dom'
import { flap } from './flap'
import { frame } from './job'
import { reduced } from './reduced'

export interface TabsController {
  select(index: number): void
}

export interface TabChangeDetail {
  index: number
  tab: HTMLElement
}

export interface DrawerController {
  open(): void
  close(): void
  el: HTMLDialogElement | null
}

export type ToastTone = 'info' | 'warning' | 'error' | 'mock' | 'ok'

export interface ToastOptions {
  tone?: ToastTone
  /** Bold lead-in. */
  title?: string
  /** Milliseconds; 0 keeps it until dismissed (default 5000). */
  timeout?: number
  /** The close button's accessible name (default "Dismiss"). */
  dismissLabel?: string
}

export interface ToastHandle {
  el: HTMLElement | null
  dismiss(): void
}

// A controller is remembered on its element, so wiring the same element twice (upgrade() over
// a subtree that was already upgraded) gives the same controller and one set of listeners.
const TABS = Symbol('dp.tabs')
const DRAWER = Symbol('dp.drawer')

/**
 * Wires an ARIA tablist: click and arrow keys (Left/Right/Home/End) select a tab, set
 * aria-selected and roving tabindex, and show the panel named by aria-controls (others get
 * hidden). Fires a 'dp:tabchange' CustomEvent on the tablist with {index, tab}.
 * @param tablist Element with role="tablist" holding role="tab" buttons.
 */
export function tabs(tablist: HTMLElement | null | undefined): TabsController {
  if (!tablist) return { select: noop }
  const host = tablist as HTMLElement & { [TABS]?: TabsController }
  const known = host[TABS]
  if (known) return known
  const tabEls = Array.from(tablist.querySelectorAll<HTMLElement>('[role="tab"]'))
  const panel = (tab: HTMLElement): HTMLElement | null => {
    const id = tab.getAttribute('aria-controls')
    return id ? document.getElementById(id) : null
  }
  const select = (index: number, focus: boolean): void => {
    if (!tabEls.length) return
    const i = clamp(index, 0, tabEls.length - 1)
    tabEls.forEach((tab, k) => {
      const on = k === i
      tab.setAttribute('aria-selected', on ? 'true' : 'false')
      tab.tabIndex = on ? 0 : -1
      const p = panel(tab)
      if (p) p.hidden = !on
    })
    const selected = tabEls[i]!
    if (focus) selected.focus()
    if (typeof CustomEvent === 'function') tablist.dispatchEvent(new CustomEvent<TabChangeDetail>('dp:tabchange', { detail: { index: i, tab: selected } }))
  }
  tabEls.forEach((tab, k) => {
    tab.addEventListener('click', () => select(k, false))
    tab.addEventListener('keydown', (e) => {
      const to = e.key === 'ArrowRight' ? k + 1 : e.key === 'ArrowLeft' ? k - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? tabEls.length - 1 : null
      if (to === null) return
      e.preventDefault()
      select((to + tabEls.length) % tabEls.length, true)
    })
  })
  let start = 0
  tabEls.forEach((tab, k) => {
    if (tab.getAttribute('aria-selected') === 'true') start = k
  })
  select(start, false)
  const controller: TabsController = { select: (i) => select(i, false) }
  host[TABS] = controller
  return controller
}

/**
 * Drawer controller for a <dialog class="dp-drawer">. open() uses showModal (focus trap, Esc,
 * inert page) and slides in smoothly; close() slides out, then closes and returns focus to
 * whatever opened it. Backdrop clicks and any [data-dp-close] inside close it.
 */
export function drawer(dialog: HTMLDialogElement | null | undefined): DrawerController {
  if (!dialog) return { open: noop, close: noop, el: null }
  const host = dialog as HTMLDialogElement & { [DRAWER]?: DrawerController }
  const known = host[DRAWER]
  if (known) return known
  let opener: Element | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  const restore = (): void => {
    if (opener && document.contains(opener)) (opener as HTMLElement).focus?.()
    opener = null
  }
  const open = (): void => {
    if (dialog.open) return
    opener = document.activeElement
    clearTimeout(timer)
    if (typeof dialog.showModal === 'function') dialog.showModal()
    else dialog.setAttribute('open', '')
    frame(() => {
      frame(() => {
        dialog.classList.add('is-open')
      })
    })
  }
  const finishClose = (): void => {
    clearTimeout(timer)
    if (!dialog.open) return
    if (typeof dialog.close === 'function') dialog.close()
    else {
      dialog.removeAttribute('open')
      restore()
    }
  }
  const close = (): void => {
    if (!dialog.open) return
    dialog.classList.remove('is-open')
    // Let the slide-out finish; the timer is cleared when the close lands.
    timer = setTimeout(finishClose, reduced() ? 0 : 240)
  }
  dialog.addEventListener('click', (e) => {
    const target = e.target as Element | null
    if (target?.closest?.('[data-dp-close]')) {
      close()
      return
    }
    if (target !== dialog) return
    const r = dialog.getBoundingClientRect()
    if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) close()
  })
  dialog.addEventListener('cancel', (e) => {
    e.preventDefault()
    close()
  })
  dialog.addEventListener('close', () => {
    clearTimeout(timer)
    dialog.classList.remove('is-open')
    restore()
  })
  const controller: DrawerController = { open, close, el: dialog }
  host[DRAWER] = controller
  return controller
}

const TOAST_ICONS: Record<ToastTone, string> = { info: 'info', warning: 'alert', error: 'alert', mock: 'spark', ok: 'check' }

/** Shows a toast in a polite live region (bottom right; full width on phones). */
export function toast(message: string, opts: ToastOptions = {}): ToastHandle {
  if (typeof document === 'undefined') return { el: null, dismiss: noop }
  const tone = opts.tone || 'info'
  let region = document.querySelector<HTMLElement>('.dp-toasts')
  if (!region) {
    region = mk('div', 'dp-toasts')
    region.setAttribute('role', 'status')
    region.setAttribute('aria-live', 'polite')
    document.body.appendChild(region)
  }
  const el = mk('div', 'dp-toast dp-toast--' + tone)
  const ico = mk('i', 'dp-ico dp-ico--' + (TOAST_ICONS[tone] || 'info'))
  ico.setAttribute('aria-hidden', 'true')
  const body = mk('div', 'dp-toast__text')
  if (opts.title) {
    body.appendChild(mk('b', null, opts.title))
    body.appendChild(document.createTextNode(' '))
  }
  body.appendChild(document.createTextNode(message))
  const x = mk('button', 'dp-btn dp-btn--ghost dp-btn--icon dp-btn--sm dp-toast__close')
  x.type = 'button'
  x.setAttribute('aria-label', opts.dismissLabel ?? 'Dismiss')
  const xi = mk('i', 'dp-ico dp-ico--x dp-ico--sm')
  xi.setAttribute('aria-hidden', 'true')
  x.appendChild(xi)
  el.appendChild(ico)
  el.appendChild(body)
  el.appendChild(x)
  region.appendChild(el)
  const timeout = opts.timeout == null ? 5000 : +opts.timeout
  let gone = false
  let timer: ReturnType<typeof setTimeout> | undefined
  const dismiss = (): void => {
    if (gone) return
    gone = true
    clearTimeout(timer)
    el.classList.add('is-leaving')
    setTimeout(() => el.remove(), reduced() ? 0 : 220)
  }
  if (timeout > 0) timer = setTimeout(dismiss, timeout)
  x.addEventListener('click', dismiss)
  return { el, dismiss }
}

/**
 * Upgrades declarative markup in a subtree. The source ran this once on DOMContentLoaded;
 * here the caller decides when (a component's mount), and calls it again for content it inserts later.
 * [data-dp-flap] -> split-flap tiles from its text (data-pad respected);
 * [data-dp-circle] -> ring drawn; [role=tablist][data-dp-tabs] -> tabs.
 */
export function upgrade(scope?: ParentNode): void {
  const root = scope ?? (typeof document === 'undefined' ? null : document)
  if (!root || !root.querySelectorAll) return
  root.querySelectorAll<HTMLElement>('[data-dp-flap]').forEach((el) => {
    if (el.querySelector('.dp-flap__cells')) return
    const raw = (el.textContent || '').trim()
    const digits = raw.replace(/,/g, '')
    void flap(el, /^\d+$/.test(digits) ? +digits : raw, { cut: false })
  })
  root.querySelectorAll<HTMLElement>('[data-dp-circle]').forEach((el) => void circle(el, { instant: true }))
  root.querySelectorAll<HTMLElement>('[role="tablist"][data-dp-tabs]').forEach((el) => tabs(el))
}
