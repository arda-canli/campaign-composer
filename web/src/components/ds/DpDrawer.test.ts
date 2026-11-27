import { defineComponent, h, nextTick, ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useDialogStub } from '@/test/dialog'
import { useMounts } from '@/test/mounting'
import { useFrameClock } from '@/test/motionEnv'
import DpDrawer from './DpDrawer.vue'

const env = useFrameClock()
// Before useMounts(): hooks run in reverse, so the wrapper unmounts while the dialog stub is still there.
useDialogStub()
const mountDs = useMounts()

beforeEach(() => {
  vi.useFakeTimers()
})

// A parent with an opener button and v-model:open, the way a screen uses it: focus must go
// back to that button, so it has to be the thing the click focused.
const Host = defineComponent({
  setup() {
    const open = ref(false)
    return () =>
      h('div', [
        h('button', { id: 'opener', type: 'button', onClick: () => (open.value = true) }, 'Open the inspector'),
        h(
          DpDrawer,
          { open: open.value, 'onUpdate:open': (v: boolean) => (open.value = v), title: 'Message #0400', closeLabel: 'Close the inspector' },
          { default: () => h('p', { id: 'body' }, 'Body'), status: () => h('span', { class: 'dp-state dp-state--delivered' }, 'delivered') },
        ),
      ])
  },
})

const dialogOf = (w: ReturnType<typeof mountDs>) => w.get('dialog').element as HTMLDialogElement

describe('DpDrawer markup (FE2b row 1)', () => {
  it('is the gallery dialog: head with the title, status and a labelled icon close, body, foot', () => {
    const w = mountDs(DpDrawer, { props: { open: false, title: 'Message #0400', closeLabel: 'Close the inspector' }, slots: { default: '<p>Body</p>', status: '<span class="dp-state dp-state--delivered">delivered</span>' } })
    const dialog = w.get('dialog.dp-drawer')
    const title = w.get('.dp-drawer__head > .dp-drawer__title')
    expect(title.text()).toBe('Message #0400')
    expect(dialog.attributes('aria-labelledby')).toBe(title.attributes('id'))
    expect(w.get('.dp-drawer__head .dp-state').text()).toBe('delivered')
    const x = w.get('.dp-drawer__head button')
    expect(x.classes().join(' ')).toBe('dp-btn dp-btn--ghost dp-btn--icon dp-btn--sm')
    expect(x.attributes('aria-label')).toBe('Close the inspector')
    expect(x.attributes('data-dp-close')).toBeDefined()
    expect(x.get('i.dp-ico.dp-ico--x').attributes('aria-hidden')).toBe('true')
    expect(w.get('.dp-drawer__body').text()).toBe('Body')
    const foot = w.get('.dp-drawer__foot button')
    expect(foot.classes().join(' ')).toBe('dp-btn dp-btn--secondary')
    expect(foot.attributes('data-dp-close')).toBeDefined()
    expect(foot.text()).toBe('Close')
    expect(dialogOf(w).open).toBe(false)
  })

  it('takes its footer from the footer slot', () => {
    const w = mountDs(DpDrawer, { props: { open: false, title: 'x' }, slots: { footer: '<button id="mine" type="button">Mine</button>' } })
    expect(w.find('.dp-drawer__foot #mine').exists()).toBe(true)
    expect(w.findAll('.dp-drawer__foot [data-dp-close]')).toHaveLength(0)
  })
})

describe('DpDrawer open, close and focus (FE2b row 2)', () => {
  it('opens the dialog modally when open turns true, and slides in two frames later', async () => {
    const w = mountDs(DpDrawer, { props: { open: false, title: 'x' } })
    await w.setProps({ open: true })
    expect(dialogOf(w).open).toBe(true)
    await env.clock.frame()
    await env.clock.frame()
    expect(dialogOf(w).classList.contains('is-open')).toBe(true)
  })

  it('is open at once when mounted open', () => {
    const w = mountDs(DpDrawer, { props: { open: true, title: 'x' } })
    expect(dialogOf(w).open).toBe(true)
  })

  it('closes with the slide-out when open turns false', async () => {
    const w = mountDs(DpDrawer, { props: { open: true, title: 'x' } })
    await env.clock.frame()
    await env.clock.frame()
    await w.setProps({ open: false })
    expect(dialogOf(w).classList.contains('is-open')).toBe(false)
    expect(dialogOf(w).open).toBe(true)
    vi.advanceTimersByTime(240)
    expect(dialogOf(w).open).toBe(false)
  })

  it('emits update:open false when the person closes it (the close buttons and Escape)', async () => {
    const w = mountDs(DpDrawer, { props: { open: true, title: 'x' } })
    await w.get('.dp-drawer__head button').trigger('click')
    vi.advanceTimersByTime(240)
    expect(w.emitted('update:open')).toEqual([[false]])

    await w.setProps({ open: false }) // the parent follows the model
    await w.setProps({ open: true })
    dialogOf(w).dispatchEvent(new Event('cancel', { cancelable: true }))
    vi.advanceTimersByTime(240)
    expect(w.emitted('update:open')).toEqual([[false], [false]])
  })

  it('with v-model:open the opener opens it and focus returns to the opener when it closes', async () => {
    const w = mountDs(Host)
    const opener = w.get('#opener').element as HTMLElement
    opener.focus()
    await w.get('#opener').trigger('click')
    expect(dialogOf(w).open).toBe(true)
    ;(w.get('.dp-drawer__foot button').element as HTMLElement).focus()
    await w.get('.dp-drawer__foot button').trigger('click')
    vi.advanceTimersByTime(240)
    expect(dialogOf(w).open).toBe(false)
    expect(document.activeElement).toBe(opener)
    // The parent's state followed (a tick later, as the render happens), so the next click opens it again.
    await nextTick()
    await w.get('#opener').trigger('click')
    expect(dialogOf(w).open).toBe(true)
  })

  it('under reduced motion the close is not delayed', async () => {
    document.documentElement.setAttribute('data-dp-reduced', '')
    const w = mountDs(DpDrawer, { props: { open: true, title: 'x' } })
    await w.setProps({ open: false })
    vi.advanceTimersByTime(0)
    expect(dialogOf(w).open).toBe(false)
  })
})

describe('DpDrawer lifecycle (FE2b row 3)', () => {
  it('unmounting while open closes the dialog and emits nothing after unmount', async () => {
    const onUpdate = vi.fn() // a listener, not emitted(): it sees anything emitted, however late
    const w = mountDs(DpDrawer, { props: { open: true, title: 'x', 'onUpdate:open': onUpdate } })
    const dialog = dialogOf(w)
    w.unmount()
    vi.advanceTimersByTime(1000)
    expect(dialog.open).toBe(false)
    expect(onUpdate).not.toHaveBeenCalled()
  })
})
