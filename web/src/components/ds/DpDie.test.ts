import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { settle } from '@/test/frameClock'
import { useMounts } from '@/test/mounting'
import DpDie from './DpDie.vue'
import DpDieSet from './DpDieSet.vue'

const env = useFrameClock()
const mountDs = useMounts()

// punch() on mount finishes in 0.2 s; unpunch() takes 0.09 + 0.16 s.
const PUNCH_IN = 400
const UNPUNCH = 300

function die(props: Record<string, unknown> = {}) {
  return mountDs(DpDie, { props: { index: 0, label: 'city = İstanbul', enter: 'none', ...props } })
}
const chip = (w: ReturnType<typeof die>) => w.get('.dp-chip')
const x = (w: ReturnType<typeof die>) => w.get('button.dp-chip__x')

describe('DpDie markup (FE2b row 1)', () => {
  it('is the gallery die: li.dp-die around a chip with its number, text and remove button', () => {
    const w = die({ index: 0, lang: 'tr' })
    expect(w.element.tagName).toBe('LI')
    expect(w.classes()).toEqual(['dp-die'])
    expect(chip(w).classes()).toEqual(['dp-chip'])
    expect(chip(w).attributes('style')).toContain('--dp-chip-r')
    const no = w.get('.dp-chip__no')
    expect(no.text()).toBe('1')
    expect(no.attributes('aria-hidden')).toBe('true')
    const text = w.get('.dp-chip__text')
    expect(text.text()).toBe('city = İstanbul')
    expect(text.attributes('lang')).toBe('tr')
    expect(x(w).attributes('type')).toBe('button')
    expect(x(w).attributes('aria-label')).toBe('Remove rule: city = İstanbul')
  })

  it('numbers from the index, or from the no it is given', () => {
    expect(die({ index: 2 }).get('.dp-chip__no').text()).toBe('3')
    expect(die({ index: 2, no: '2' }).get('.dp-chip__no').text()).toBe('2')
  })

  it('a system chip is cobalt and locked: SYS, a lock, no remove button, and it can take focus', () => {
    const w = die({ system: true, label: 'consent: SMS / email' })
    expect(chip(w).classes()).toEqual(['dp-chip', 'dp-chip--sys'])
    expect(w.get('.dp-chip__no').text()).toBe('SYS')
    expect(w.get('.dp-chip__lock').attributes('aria-hidden')).toBe('true')
    expect(w.find('.dp-chip__x').exists()).toBe(false)
    expect(chip(w).attributes('tabindex')).toBe('0')
    expect(chip(w).attributes('aria-label')).toContain('consent: SMS / email')
  })

  it('removable false shows the rule read-only: no remove button', () => {
    expect(die({ removable: false }).find('.dp-chip__x').exists()).toBe(false)
  })

  it('removed shows the chip as a flat cut-out that can be added back', () => {
    const w = die({ removed: true })
    expect(chip(w).classes()).toContain('is-out')
    expect(x(w).attributes('aria-label')).toBe('Add rule back: city = İstanbul')
  })

  it('the plain-language condition is the label, so two chips never share an accessible name by accident', () => {
    const a = die({ index: 0, label: 'cart_add in last 30 days' })
    const b = die({ index: 1, label: 'no purchase in last 30 days' })
    expect(x(a).attributes('aria-label')).not.toBe(x(b).attributes('aria-label'))
  })

  it('numbers the rules one, two, three wherever the system chip sits', () => {
    const w = mountDs(DpDieSet, { props: { chips: [{ key: 'sys', label: 'consent', system: true }, { key: 'a', label: 'a' }, { key: 'b', label: 'b' }], enter: 'none' } })
    expect(w.findAll('.dp-chip__no').map((n) => n.text())).toEqual(['SYS', '1', '2'])
  })

  it('a set of them is the gallery list with its label', () => {
    const w = mountDs(DpDieSet, {
      props: {
        label: 'Segment rule',
        chips: [
          { key: 'city', label: 'city = İstanbul', lang: 'tr' },
          { key: 'cart', label: 'cart_add in last 30 days' },
          { key: 'consent', label: 'consent: SMS / email', system: true },
        ],
        enter: 'none',
      },
    })
    expect(w.element.tagName).toBe('UL')
    expect(w.classes()).toEqual(['dp-dies'])
    expect(w.attributes('aria-label')).toBe('Segment rule')
    expect(w.findAll('li.dp-die')).toHaveLength(3)
    expect(w.findAll('.dp-chip__no').map((n) => n.text())).toEqual(['1', '2', 'SYS'])
  })
})

describe('DpDie remove (FE2b row 2)', () => {
  it('emits remove(index) only after the punch has resolved, never before', async () => {
    const w = die({ index: 2 })
    await x(w).trigger('click')
    expect(w.emitted('remove')).toBeUndefined() // the chip is still dropping
    await env.clock.advance(100, 10)
    expect(w.emitted('remove')).toBeUndefined()
    await env.clock.advance(UNPUNCH, 10)
    expect(w.emitted('remove')).toEqual([[2]])
    expect(chip(w).classes()).toContain('is-out')
    expect(x(w).attributes('aria-label')).toBe('Add rule back: city = İstanbul')
  })

  it.each(['Delete', 'Backspace'])('%s on the focused chip removes it the same way', async (key) => {
    const w = die()
    ;(x(w).element as HTMLElement).focus()
    await x(w).trigger('keydown', { key })
    expect(w.emitted('remove')).toBeUndefined()
    await env.clock.advance(UNPUNCH, 10)
    expect(w.emitted('remove')).toEqual([[0]])
  })

  it('a held key is one removal: auto-repeat does not restart the drop that is already running', async () => {
    const w = die()
    await x(w).trigger('keydown', { key: 'Delete' })
    await env.clock.advance(150, 10)
    await x(w).trigger('keydown', { key: 'Delete', repeat: true })
    await env.clock.advance(150, 10) // 300 ms after the first press, 150 after the repeat
    expect(w.emitted('remove')).toEqual([[0]]) // a restarted drop would still be running
    await env.clock.advance(UNPUNCH * 2, 10)
    expect(w.emitted('remove')).toHaveLength(1)
  })

  it('other keys do nothing', async () => {
    const w = die()
    await x(w).trigger('keydown', { key: 'a' })
    await env.clock.advance(UNPUNCH, 10)
    expect(w.emitted('remove')).toBeUndefined()
  })

  it('a removed chip is punched back in by its button, and then says restore(index)', async () => {
    const w = die({ index: 1, removed: true })
    await x(w).trigger('click')
    expect(w.emitted('restore')).toBeUndefined()
    await env.clock.advance(PUNCH_IN, 10)
    expect(w.emitted('restore')).toEqual([[1]])
    expect(w.emitted('remove')).toBeUndefined()
    expect(chip(w).classes()).not.toContain('is-out')
    expect(x(w).attributes('aria-label')).toBe('Remove rule: city = İstanbul')
  })

  it('a system chip refuses: it shakes, says locked, and never emits remove', async () => {
    const w = die({ system: true, index: 3 })
    ;(chip(w).element as HTMLElement).focus()
    await chip(w).trigger('keydown', { key: 'Delete' })
    expect(w.emitted('locked')).toEqual([[3]])
    await env.clock.advance(UNPUNCH * 2, 10)
    expect(w.emitted('remove')).toBeUndefined()
    expect(chip(w).classes()).not.toContain('is-out')
    expect((chip(w).element as HTMLElement).style.transform).toBe('') // the shake ended flat
  })

  it('remove() is what Delete does, for a screen that has its own "remove" control: a chip leaves, a removed one stays', async () => {
    const w = die({ index: 5 })
    ;(w.vm as unknown as { remove: () => void }).remove()
    await env.clock.advance(UNPUNCH, 10)
    expect(w.emitted('remove')).toEqual([[5]])
    ;(w.vm as unknown as { remove: () => void }).remove() // already out: nothing to remove
    await env.clock.advance(UNPUNCH, 10)
    expect(w.emitted('remove')).toHaveLength(1)
    expect(w.emitted('restore')).toBeUndefined()
  })

  it('the set\'s remove(index) reaches that chip, and a system chip answers with locked', async () => {
    const w = mountDs(DpDieSet, { props: { chips: [{ key: 'a', label: 'a' }, { key: 'sys', label: 'consent', system: true }], enter: 'none' } })
    const set = w.vm as unknown as { remove: (i: number) => void }
    set.remove(0)
    await env.clock.advance(UNPUNCH, 10)
    expect(w.emitted('remove')).toEqual([[0]])
    set.remove(1)
    expect(w.emitted('locked')).toEqual([[1]])
    expect(() => set.remove(9)).not.toThrow()
  })

  it('removable false ignores Delete', async () => {
    const w = die({ removable: false })
    await chip(w).trigger('keydown', { key: 'Delete' })
    await env.clock.advance(UNPUNCH, 10)
    expect(w.emitted('remove')).toBeUndefined()
  })

  it('a removed prop set by the parent drops the chip flat, and clearing it punches the chip back in', async () => {
    const w = die()
    await w.setProps({ removed: true })
    await env.clock.advance(UNPUNCH, 10)
    expect(chip(w).classes()).toContain('is-out')
    expect(w.emitted('remove')).toBeUndefined() // the parent already knows
    await w.setProps({ removed: false })
    await env.clock.advance(PUNCH_IN, 10)
    expect(chip(w).classes()).not.toContain('is-out')
    expect(w.emitted('restore')).toBeUndefined()
  })

  it('the set re-emits remove, restore and locked with the position in the list', async () => {
    const w = mountDs(DpDieSet, {
      props: {
        chips: [
          { key: 'a', label: 'a' },
          { key: 'b', label: 'b' },
          { key: 'sys', label: 'consent', system: true },
        ],
        enter: 'none',
      },
    })
    await w.findAll('.dp-chip__x')[1]!.trigger('click')
    await env.clock.advance(UNPUNCH, 10)
    expect(w.emitted('remove')).toEqual([[1]])
    await w.findAll('.dp-chip__x')[1]!.trigger('click') // now removed: add it back
    await env.clock.advance(PUNCH_IN, 10)
    expect(w.emitted('restore')).toEqual([[1]])
    await w.findAll('.dp-chip')[2]!.trigger('keydown', { key: 'Delete' })
    expect(w.emitted('locked')).toEqual([[2]])
  })
})

describe('DpDie motion lifecycle (FE2b row 3)', () => {
  it('punches in on mount: flat for its delay, then out of its die', async () => {
    const w = mountDs(DpDie, { props: { index: 0, label: 'a', delay: 0.2 } })
    expect(chip(w).classes()).toContain('is-out')
    await env.clock.advance(150, 10)
    expect(chip(w).classes()).toContain('is-out')
    await env.clock.advance(PUNCH_IN, 10)
    expect(chip(w).classes()).not.toContain('is-out')
    expect(chip(w).classes()).not.toContain('is-punching')
    expect(w.emitted('remove')).toBeUndefined()
  })

  it('the set staggers the first chips one after the other', async () => {
    const w = mountDs(DpDieSet, { props: { chips: [{ key: 'a', label: 'a' }, { key: 'b', label: 'b' }, { key: 'c', label: 'c' }] } })
    const out = () => w.findAll('.dp-chip').map((c) => c.classes().includes('is-out'))
    expect(out()).toEqual([true, true, true])
    await env.clock.advance(1500, 10)
    expect(out()).toEqual([false, false, false])
  })

  it('a chip added later punches in at once instead of waiting in line', async () => {
    const w = mountDs(DpDieSet, { props: { chips: [{ key: 'a', label: 'a' }] } })
    await env.clock.advance(1000, 10)
    await w.setProps({ chips: [{ key: 'a', label: 'a' }, { key: 'b', label: 'b' }] })
    await nextTick()
    await env.clock.advance(PUNCH_IN, 10)
    expect(w.findAll('.dp-chip').map((c) => c.classes().includes('is-out'))).toEqual([false, false])
  })

  it('unmounting mid-removal cancels it: no remove after unmount, no frame left, no errors', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const onRemove = vi.fn() // a listener, not emitted(): it sees anything emitted, however late
    const w = die({ onRemove })
    await x(w).trigger('click')
    await env.clock.advance(100, 10)
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    expect(env.clock.pending).toBe(0)
    await env.clock.advance(1000, 10)
    await settle()
    expect(onRemove).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
  })

  it('unmounting mid-punch-in leaves no frame running', async () => {
    const w = mountDs(DpDie, { props: { index: 0, label: 'a', delay: 0.1 } })
    await env.clock.advance(150, 10)
    w.unmount()
    expect(env.clock.pending).toBe(0)
  })

  it('under reduced motion removal is final at once, with no frames', async () => {
    setReduced()
    const w = die({ index: 4 })
    await x(w).trigger('click')
    await settle()
    expect(chip(w).classes()).toContain('is-out')
    expect(w.emitted('remove')).toEqual([[4]])
    expect(env.clock.pending).toBe(0)
  })

  it('under reduced motion a new chip is in its die at once, and a system chip simply refuses', async () => {
    setReduced()
    const w = mountDs(DpDie, { props: { index: 0, label: 'a', delay: 0.5 } })
    await settle()
    expect(chip(w).classes()).not.toContain('is-out')
    expect(env.clock.pending).toBe(0)
    const s = die({ system: true })
    await chip(s).trigger('keydown', { key: 'Delete' })
    await settle()
    expect(s.emitted('locked')).toHaveLength(1)
    expect(s.emitted('remove')).toBeUndefined()
    expect(env.clock.pending).toBe(0)
  })
})
