import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { drawer, tabs, toast, upgrade, type TabChangeDetail } from './ui'
import { expectParity } from '@/test/motionParity'
import { fragment, html, req } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

const key = (target: HTMLElement, k: string) => {
  const e = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true })
  target.dispatchEvent(e)
  return e
}

describe('tabs (row 10)', () => {
  const MARKUP = (selected = 0) => `
    <div role="tablist" aria-label="Message">
      <button role="tab" type="button" aria-selected="${selected === 0}" aria-controls="p-sms" tabindex="${selected === 0 ? 0 : -1}">SMS</button>
      <button role="tab" type="button" aria-selected="${selected === 1}" aria-controls="p-email" tabindex="${selected === 1 ? 0 : -1}">Email</button>
      <button role="tab" type="button" aria-selected="${selected === 2}" aria-controls="p-both" tabindex="${selected === 2 ? 0 : -1}">Both</button>
    </div>
    <div id="p-sms" role="tabpanel"></div><div id="p-email" role="tabpanel" hidden></div><div id="p-both" role="tabpanel" hidden></div>`

  function wired(markup = MARKUP()) {
    const host = html(markup)
    const list = host.querySelector<HTMLElement>('[role="tablist"]')!
    const controller = tabs(list)
    const all = [...list.querySelectorAll<HTMLElement>('[role="tab"]')]
    return {
      list,
      controller,
      all,
      selected: () => all.map((t) => t.getAttribute('aria-selected')),
      tabindex: () => all.map((t) => t.tabIndex),
      hidden: () => ['p-sms', 'p-email', 'p-both'].map((id) => document.getElementById(id)!.hidden),
    }
  }

  it('starts on the tab marked aria-selected and puts the rest in order: its panel shown, the others hidden, roving tabindex', () => {
    // The markup is deliberately not consistent: every panel visible, every tab in the tab order.
    const t = wired(
      MARKUP(1)
        .replace(/ hidden>/g, '>')
        .replace(/tabindex="-1"/g, 'tabindex="0"'),
    )
    expect(t.selected()).toEqual(['false', 'true', 'false'])
    expect(t.tabindex()).toEqual([-1, 0, -1])
    expect(t.hidden()).toEqual([true, false, true])
  })

  it('starts on the second tab when that is the one marked', () => {
    const t = wired(MARKUP(1))
    expect(t.selected()).toEqual(['false', 'true', 'false'])
    expect(t.hidden()).toEqual([true, false, true])
  })

  it('ArrowRight selects the next tab, moves focus to it, and rolls the tabindex', () => {
    const t = wired()
    t.all[0]!.focus()
    const e = key(t.all[0]!, 'ArrowRight')
    expect(e.defaultPrevented).toBe(true)
    expect(t.selected()).toEqual(['false', 'true', 'false'])
    expect(t.tabindex()).toEqual([-1, 0, -1])
    expect(t.hidden()).toEqual([true, false, true])
    expect(document.activeElement).toBe(t.all[1])
  })

  it('ArrowRight on the last tab wraps to the first, and ArrowLeft on the first wraps to the last', () => {
    const t = wired()
    key(t.all[0]!, 'ArrowLeft')
    expect(t.selected()).toEqual(['false', 'false', 'true'])
    expect(document.activeElement).toBe(t.all[2])
    key(t.all[2]!, 'ArrowRight')
    expect(t.selected()).toEqual(['true', 'false', 'false'])
    expect(document.activeElement).toBe(t.all[0])
  })

  it('ArrowLeft goes back one', () => {
    const t = wired()
    t.controller.select(2)
    key(t.all[2]!, 'ArrowLeft')
    expect(t.selected()).toEqual(['false', 'true', 'false'])
  })

  it('Home selects the first tab and End the last', () => {
    const t = wired()
    t.controller.select(1)
    key(t.all[1]!, 'End')
    expect(t.selected()).toEqual(['false', 'false', 'true'])
    expect(document.activeElement).toBe(t.all[2])
    key(t.all[2]!, 'Home')
    expect(t.selected()).toEqual(['true', 'false', 'false'])
    expect(document.activeElement).toBe(t.all[0])
  })

  it('leaves other keys alone: no change, and the default action is not prevented', () => {
    const t = wired()
    for (const k of ['Enter', ' ', 'a', 'ArrowDown', 'Tab']) expect(key(t.all[0]!, k).defaultPrevented).toBe(false)
    expect(t.selected()).toEqual(['true', 'false', 'false'])
  })

  it('a click selects the tab', () => {
    const t = wired()
    t.all[2]!.click()
    expect(t.selected()).toEqual(['false', 'false', 'true'])
    expect(t.hidden()).toEqual([true, true, false])
  })

  it('announces each selection as dp:tabchange on the tablist with {index, tab}', () => {
    const t = wired()
    const seen: TabChangeDetail[] = []
    t.list.addEventListener('dp:tabchange', (e) => seen.push((e as CustomEvent<TabChangeDetail>).detail))
    t.all[1]!.click()
    key(t.all[1]!, 'End')
    expect(seen).toEqual([
      { index: 1, tab: t.all[1] },
      { index: 2, tab: t.all[2] },
    ])
  })

  it('select(i) picks a tab from code, clamped to the tabs there are', () => {
    const t = wired()
    t.controller.select(1)
    expect(t.selected()).toEqual(['false', 'true', 'false'])
    t.controller.select(99)
    expect(t.selected()).toEqual(['false', 'false', 'true'])
    t.controller.select(-4)
    expect(t.selected()).toEqual(['true', 'false', 'false'])
  })

  it('wiring the same tablist twice gives the same controller and one set of listeners', () => {
    const t = wired()
    expect(tabs(t.list)).toBe(t.controller)
    const seen = vi.fn()
    t.list.addEventListener('dp:tabchange', seen)
    t.all[1]!.click()
    expect(seen).toHaveBeenCalledTimes(1)
  })

  it('copes with a tab that has no panel, an empty tablist and a missing element', () => {
    const t = wired(`<div role="tablist"><button role="tab" aria-selected="true">A</button><button role="tab" aria-controls="nope">B</button></div>`)
    t.all[1]!.click()
    expect(t.selected()).toEqual(['false', 'true'])
    expect(() => tabs(html('<div role="tablist"></div>').firstElementChild as HTMLElement)).not.toThrow()
    expect(() => tabs(null).select(2)).not.toThrow()
  })
})

describe('drawer (row 10)', () => {
  const MARKUP = `
    <button id="opener" type="button">Open</button>
    <dialog class="dp-drawer" id="d">
      <button id="x" type="button" data-dp-close>Close</button><p id="body">Body <b id="bold">text</b></p>
    </dialog>`

  /** jsdom has no showModal/close: these two do what the browser's do to `open` and to the close event. */
  function stubModal() {
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.setAttribute('open', '')
      },
    })
    Object.defineProperty(HTMLDialogElement.prototype, 'close', {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.removeAttribute('open')
        this.dispatchEvent(new Event('close'))
      },
    })
  }
  afterEach(() => {
    delete (HTMLDialogElement.prototype as { showModal?: unknown }).showModal
    delete (HTMLDialogElement.prototype as { close?: unknown }).close
  })

  beforeEach(() => {
    vi.useFakeTimers()
  })

  function setup(modal = true) {
    if (modal) stubModal()
    const host = html(MARKUP)
    const dialog = host.querySelector<HTMLDialogElement>('dialog')!
    const opener = host.querySelector<HTMLElement>('#opener')!
    opener.focus()
    const d = drawer(dialog)
    return { host, dialog, opener, d }
  }

  it('open() shows the dialog modally and slides it in a couple of frames later', async () => {
    const { dialog, d } = setup()
    d.open()
    expect(dialog.open).toBe(true)
    expect(dialog.classList.contains('is-open')).toBe(false)
    await env.clock.frame()
    expect(dialog.classList.contains('is-open')).toBe(false) // two frames, so the browser has painted the start state
    await env.clock.frame()
    expect(dialog.classList.contains('is-open')).toBe(true)
  })

  it('close() slides out first, then closes after 240 ms and gives focus back to what opened it', async () => {
    const { dialog, opener, d } = setup()
    d.open()
    await env.clock.frame()
    await env.clock.frame()
    ;(dialog.querySelector('#x') as HTMLElement).focus()
    d.close()
    expect(dialog.classList.contains('is-open')).toBe(false)
    expect(dialog.open).toBe(true) // still on screen, sliding out
    vi.advanceTimersByTime(239)
    expect(dialog.open).toBe(true)
    vi.advanceTimersByTime(1)
    expect(dialog.open).toBe(false)
    expect(document.activeElement).toBe(opener)
  })

  it('under reduced motion the close is not delayed (a 0 ms timer)', () => {
    setReduced()
    const { dialog, opener, d } = setup()
    d.open()
    d.close()
    expect(dialog.open).toBe(true)
    vi.advanceTimersByTime(0)
    expect(dialog.open).toBe(false)
    expect(document.activeElement).toBe(opener)
  })

  it('the [data-dp-close] button closes it', () => {
    const { dialog, d } = setup()
    d.open()
    expect(dialog.open).toBe(true)
    ;(dialog.querySelector('#x') as HTMLElement).click()
    expect(dialog.open).toBe(true) // sliding out
    vi.advanceTimersByTime(240)
    expect(dialog.open).toBe(false)
  })

  it('a click on the backdrop (the dialog itself, outside its box) closes it; a click inside does not', () => {
    const { dialog, d } = setup()
    dialog.getBoundingClientRect = () => ({ left: 100, top: 100, right: 300, bottom: 300, width: 200, height: 200, x: 100, y: 100, toJSON: () => ({}) })
    d.open()
    dialog.dispatchEvent(new MouseEvent('click', { clientX: 150, clientY: 150, bubbles: true }))
    vi.advanceTimersByTime(300)
    expect(dialog.open).toBe(true) // inside the box
    dialog.dispatchEvent(new MouseEvent('click', { clientX: 20, clientY: 150, bubbles: true }))
    vi.advanceTimersByTime(300)
    expect(dialog.open).toBe(false)
  })

  it('a click on the dialog\'s content does not close it', () => {
    const { dialog, d } = setup()
    dialog.getBoundingClientRect = () => ({ left: 100, top: 100, right: 300, bottom: 300, width: 200, height: 200, x: 100, y: 100, toJSON: () => ({}) })
    d.open()
    ;(dialog.querySelector('#bold') as HTMLElement).dispatchEvent(new MouseEvent('click', { clientX: 5, clientY: 5, bubbles: true }))
    vi.advanceTimersByTime(300)
    expect(dialog.open).toBe(true)
  })

  it('Escape (the cancel event) is taken over: the default close is prevented and the slide-out runs instead', () => {
    const { dialog, d } = setup()
    d.open()
    const cancel = new Event('cancel', { cancelable: true })
    dialog.dispatchEvent(cancel)
    expect(cancel.defaultPrevented).toBe(true)
    expect(dialog.open).toBe(true)
    vi.advanceTimersByTime(240)
    expect(dialog.open).toBe(false)
  })

  it('when something else closes the dialog, it still leaves cleanly: no is-open, focus restored', async () => {
    const { dialog, opener, d } = setup()
    d.open()
    await env.clock.frame()
    await env.clock.frame()
    expect(dialog.classList.contains('is-open')).toBe(true)
    ;(dialog.querySelector('#x') as HTMLElement).focus()
    dialog.close()
    expect(dialog.classList.contains('is-open')).toBe(false)
    expect(document.activeElement).toBe(opener)
  })

  it('does not take focus back to an opener that is gone', () => {
    const { dialog, opener, d } = setup()
    d.open()
    expect(dialog.open).toBe(true)
    opener.remove()
    d.close()
    expect(() => vi.advanceTimersByTime(240)).not.toThrow()
    expect(dialog.open).toBe(false)
    expect(document.activeElement).toBe(document.body)
  })

  it('open() on an open drawer and close() on a closed one do nothing', () => {
    const { dialog, d } = setup()
    d.close()
    vi.advanceTimersByTime(300)
    expect(dialog.open).toBe(false)
    d.open()
    d.open()
    expect(dialog.open).toBe(true)
  })

  it('without showModal it falls back to the open attribute, and still returns focus', () => {
    const { dialog, opener, d } = setup(false)
    d.open()
    expect(dialog.hasAttribute('open')).toBe(true)
    d.close()
    vi.advanceTimersByTime(240)
    expect(dialog.hasAttribute('open')).toBe(false)
    expect(document.activeElement).toBe(opener)
  })

  it('the same dialog gives the same controller, which exposes the dialog', () => {
    const { dialog, d } = setup()
    expect(drawer(dialog)).toBe(d)
    expect(d.el).toBe(dialog)
  })

  it('a missing dialog gives a controller that does nothing', () => {
    const d = drawer(null)
    expect(d.el).toBeNull()
    expect(() => {
      d.open()
      d.close()
    }).not.toThrow()
  })
})

describe('toast (row 10)', () => {
  /** The toast element: a missing one fails here, as an assertion. */
  const shown = (h: { el: HTMLElement | null }) => req(h.el, 'the toast')
  beforeEach(() => {
    vi.useFakeTimers()
  })

  it('shows it in one polite live region at the end of <body>, reused by the next toast', () => {
    toast('Saved')
    toast('Saved again')
    const regions = document.querySelectorAll('.dp-toasts')
    expect(regions).toHaveLength(1)
    const region = regions[0]!
    expect(region.getAttribute('role')).toBe('status')
    expect(region.getAttribute('aria-live')).toBe('polite')
    expect(region.parentElement).toBe(document.body)
    expect(region.querySelectorAll('.dp-toast')).toHaveLength(2)
  })

  it('builds the toast: tone class, icon, a bold title then the message, a Dismiss button', () => {
    const el = shown(toast('2,070 messages queued.', { tone: 'ok', title: 'Approved.' }))
    expect(el.className).toBe('dp-toast dp-toast--ok')
    expect(el.querySelector('i.dp-ico.dp-ico--check')!.getAttribute('aria-hidden')).toBe('true')
    expect(el.querySelector('.dp-toast__text b')!.textContent).toBe('Approved.')
    expect(el.querySelector('.dp-toast__text')!.textContent).toBe('Approved. 2,070 messages queued.')
    const close = el.querySelector<HTMLButtonElement>('button.dp-toast__close')!
    expect(close.getAttribute('aria-label')).toBe('Dismiss')
    expect(close.type).toBe('button')
    expect(close.querySelector('i.dp-ico.dp-ico--x.dp-ico--sm')).not.toBeNull()
    expect(shown(toast('plain')).querySelector('b')).toBeNull()
  })

  it.each([
    [undefined, 'info', 'info'],
    ['info', 'info', 'info'],
    ['warning', 'warning', 'alert'],
    ['error', 'error', 'alert'],
    ['mock', 'mock', 'spark'],
    ['ok', 'ok', 'check'],
  ] as const)('tone %s has the class dp-toast--%s and the %s icon', (tone, cls, icon) => {
    const el = shown(toast('x', { tone }))
    expect(el.classList.contains(`dp-toast--${cls}`)).toBe(true)
    expect(el.querySelector('.dp-ico')!.className).toBe(`dp-ico dp-ico--${icon}`)
  })

  it('writes the message as text, never as markup', () => {
    const el = shown(toast('<img src=x onerror="alert(1)">', { title: '<u>t</u>' }))
    expect(el.querySelector('img')).toBeNull()
    expect(el.querySelector('u')).toBeNull()
    expect(el.textContent).toContain('<img src=x onerror="alert(1)">')
  })

  it('dismisses itself after 5 s: it leaves (is-leaving), then is removed 220 ms later', () => {
    const el = shown(toast('x'))
    vi.advanceTimersByTime(4999)
    expect(el.classList.contains('is-leaving')).toBe(false)
    vi.advanceTimersByTime(1)
    expect(el.classList.contains('is-leaving')).toBe(true)
    expect(el.isConnected).toBe(true)
    vi.advanceTimersByTime(219)
    expect(el.isConnected).toBe(true)
    vi.advanceTimersByTime(1)
    expect(el.isConnected).toBe(false)
  })

  it('takes its timeout from the options, and 0 keeps it until dismissed', () => {
    const quick = shown(toast('x', { timeout: 1000 }))
    const kept = shown(toast('y', { timeout: 0 }))
    vi.advanceTimersByTime(1000)
    expect(quick.classList.contains('is-leaving')).toBe(true)
    vi.advanceTimersByTime(60_000)
    expect(kept.classList.contains('is-leaving')).toBe(false)
    expect(kept.isConnected).toBe(true)
  })

  it('the Dismiss button and dismiss() remove it, once, without waiting for the timeout', () => {
    const a = shown(toast('x'))
    a.querySelector<HTMLElement>('.dp-toast__close')!.click()
    expect(a.classList.contains('is-leaving')).toBe(true)
    vi.advanceTimersByTime(220)
    expect(a.isConnected).toBe(false)

    const b = toast('y')
    const bEl = shown(b)
    b.dismiss()
    b.dismiss()
    vi.advanceTimersByTime(220)
    expect(bEl.isConnected).toBe(false)
    expect(document.querySelectorAll('.dp-toast')).toHaveLength(0)
    vi.advanceTimersByTime(10_000) // the cancelled auto-dismiss does not fire later
  })

  it('under reduced motion it is removed at once after leaving (a 0 ms timer)', () => {
    setReduced()
    const handle = toast('x', { timeout: 0 })
    const el = shown(handle)
    handle.dismiss()
    expect(el.classList.contains('is-leaving')).toBe(true)
    vi.advanceTimersByTime(0)
    expect(el.isConnected).toBe(false)
  })
})

describe('upgrade (row 10)', () => {
  it('turns [data-dp-flap] text into split-flap tiles, keeping the number and honouring data-pad', () => {
    const host = html('<span class="a" data-dp-flap data-pad="4">1,102</span><span class="b" data-dp-flap>14:02:11</span>')
    upgrade(host)
    const a = host.querySelector<HTMLElement>('.a')!
    expect(req(a.querySelector('.dp-flap__cells'), 'the tiles').textContent).toBe('1,102')
    expect(a.getAttribute('data-value')).toBe('1102')
    expect(req(a.querySelector('.dp-sr'), 'the screen-reader copy').textContent).toBe('1,102')
    const b = host.querySelector<HTMLElement>('.b')!
    expect(req(b.querySelector('.dp-flap__cells'), 'the tiles').textContent).toBe('14:02:11')
    expect(b.getAttribute('data-value')).toBe('14:02:11')
  })

  it('leaves a counter that is already upgraded alone', () => {
    const host = html('<span data-dp-flap>12</span>')
    upgrade(host)
    const cells = req(host.querySelector('.dp-flap__cells'), 'the tiles')
    upgrade(host)
    expect(host.querySelector('.dp-flap__cells')).toBe(cells)
  })

  it('draws [data-dp-circle] rings complete', () => {
    const host = html('<span class="z" data-dp-circle>0</span>')
    upgrade(host)
    const z = host.querySelector<HTMLElement>('.z')!
    expect(z.classList.contains('dp-circle')).toBe(true)
    expect(req(z.querySelector('path'), 'the ring path').getAttribute('d')).toBe('M74 9C56 -1 14 4 7 27C0 51 46 60 78 49C97 42 99 19 66 8')
  })

  it('wires [role=tablist][data-dp-tabs]', () => {
    const host = html('<div role="tablist" data-dp-tabs><button role="tab" aria-selected="true">A</button><button role="tab">B</button></div>')
    upgrade(host)
    const [a, b] = [...host.querySelectorAll<HTMLElement>('[role="tab"]')]
    b!.click()
    expect([a!.getAttribute('aria-selected'), b!.getAttribute('aria-selected')]).toEqual(['false', 'true'])
  })

  it('works on the subtree it is given, and on the document by default', () => {
    const inside = html('<span class="m" data-dp-flap>5</span>')
    const outside = html('<span class="m" data-dp-flap>6</span>')
    upgrade(inside)
    expect(inside.querySelector('.dp-flap__cells')).not.toBeNull()
    expect(outside.querySelector('.dp-flap__cells')).toBeNull()
    upgrade()
    expect(outside.querySelector('.dp-flap__cells')).not.toBeNull()
  })
})

describe('ui: the same markup and behaviour as the approved source (row 10)', () => {
  it('toasts: every tone, with and without a title, markup in the message kept as text', async () => {
    const t = await expectParity(
      () => fragment('<div></div>'),
      (api, _root, log) => {
        document.querySelectorAll('.dp-toasts').forEach((r) => r.remove())
        for (const tone of [undefined, 'info', 'warning', 'error', 'mock', 'ok'] as const) api.toast('Msg <b>x</b> & more', { tone, title: tone ? `T-${tone}` : undefined, timeout: 0 })
        log(req(document.querySelector('.dp-toasts'), 'the region').outerHTML)
        document.querySelectorAll('.dp-toasts').forEach((r) => r.remove())
      },
      { frames: 1 },
    )
    expect(t.log[0]).toContain('dp-toast--mock')
  })

  it('tabs: the keyboard walk and a click', async () => {
    const markup = `<div role="tablist"><button role="tab" aria-selected="false" aria-controls="p1">A</button><button role="tab" aria-controls="p2">B</button><button role="tab" aria-controls="p3">C</button></div>
      <div id="p1"></div><div id="p2"></div><div id="p3"></div>`
    const t = await expectParity(
      () => fragment(markup),
      (api, root, log) => {
        const list = root.querySelector<HTMLElement>('[role="tablist"]')!
        api.tabs(list)
        log(root.innerHTML)
        const seen: string[] = []
        list.addEventListener('dp:tabchange', (e) => seen.push(String((e as CustomEvent<{ index: number }>).detail.index)))
        const tabEls = [...list.querySelectorAll<HTMLElement>('[role="tab"]')]
        let at = 0
        for (const k of ['ArrowRight', 'ArrowRight', 'ArrowRight', 'ArrowLeft', 'End', 'Home', 'x']) {
          tabEls[at]!.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }))
          at = tabEls.findIndex((tb) => tb.getAttribute('aria-selected') === 'true')
          log(`${k} -> ${at} ${root.innerHTML}`)
        }
        tabEls[2]!.click()
        api.tabs(list).select(1)
        log(`click/select ${seen.join(',')} ${root.innerHTML}`)
      },
      { frames: 1 },
    )
    expect(t.log).toHaveLength(9)
  })

  it('upgrade: flaps, circles and tablists in a subtree', async () => {
    await expectParity(
      () => fragment('<span data-dp-flap data-pad="4">968</span><span data-dp-flap>14:02:11</span><b data-dp-flap>1,284</b><span data-dp-circle>0</span><div role="tablist" data-dp-tabs><button role="tab">A</button><button role="tab" aria-selected="true">B</button></div>'),
      (api, root, log) => {
        api.upgrade(root)
        log(root.innerHTML)
      },
      { frames: 1 },
    )
  })
})
