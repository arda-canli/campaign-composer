import { describe, expect, it } from 'vitest'
import { useMounts } from '@/test/mounting'
import DpSegmented from './DpSegmented.vue'

const mountDs = useMounts()

const OPTIONS = [
  { value: 'elif', label: 'Elif' },
  { value: 'mert', label: 'Mert' },
  { value: 'gul', label: 'Gülşahnur', lang: 'tr' },
]

function seg(modelValue = 'elif', extra: Record<string, unknown> = {}) {
  return mountDs(DpSegmented, { props: { modelValue, options: OPTIONS, label: 'Preview as', ...extra } })
}
const buttons = (w: ReturnType<typeof seg>) => w.findAll('button')

describe('DpSegmented markup (FE2b row 1)', () => {
  it('is the gallery group: role group, aria-label, one button per option with aria-pressed', () => {
    const w = seg('mert')
    expect(w.classes()).toEqual(['dp-segmented'])
    expect(w.attributes('role')).toBe('group')
    expect(w.attributes('aria-label')).toBe('Preview as')
    expect(buttons(w).map((b) => [b.text(), b.attributes('aria-pressed'), b.attributes('type')])).toEqual([
      ['Elif', 'false', 'button'],
      ['Mert', 'true', 'button'],
      ['Gülşahnur', 'false', 'button'],
    ])
    expect(buttons(w)[2]!.attributes('lang')).toBe('tr')
  })

  it('is one tab stop: the pressed button, or the first when nothing is pressed', () => {
    expect(buttons(seg('mert')).map((b) => b.attributes('tabindex'))).toEqual(['-1', '0', '-1'])
    expect(buttons(seg('nobody')).map((b) => b.attributes('tabindex'))).toEqual(['0', '-1', '-1'])
  })
})

describe('DpSegmented interaction (FE2b row 2)', () => {
  it('a click picks that option', async () => {
    const w = seg()
    await buttons(w)[2]!.trigger('click')
    expect(w.emitted('update:modelValue')).toEqual([['gul']])
  })

  it('picking the pressed option again changes nothing', async () => {
    const w = seg()
    await buttons(w)[0]!.trigger('click')
    expect(w.emitted('update:modelValue')).toBeUndefined()
  })

  it('shows the pressed state of a new modelValue', async () => {
    const w = seg()
    await w.setProps({ modelValue: 'gul' })
    expect(buttons(w).map((b) => b.attributes('aria-pressed'))).toEqual(['false', 'false', 'true'])
  })

  it.each([
    ['ArrowRight', 'elif', 'mert'],
    ['ArrowDown', 'elif', 'mert'],
    ['ArrowLeft', 'mert', 'elif'],
    ['ArrowUp', 'mert', 'elif'],
    ['ArrowRight', 'gul', 'elif'], // wraps
    ['ArrowLeft', 'elif', 'gul'], // wraps
    ['Home', 'gul', 'elif'],
    ['End', 'elif', 'gul'],
  ])('%s on the %s button picks %s and moves focus to it', async (key, from, to) => {
    const w = seg(from)
    const list = buttons(w)
    const start = list[OPTIONS.findIndex((o) => o.value === from)]!
    ;(start.element as HTMLElement).focus()
    await start.trigger('keydown', { key })
    expect(w.emitted('update:modelValue')).toEqual([[to]])
    expect(document.activeElement).toBe(list[OPTIONS.findIndex((o) => o.value === to)]!.element)
  })

  it('leaves other keys alone', async () => {
    const w = seg()
    await buttons(w)[0]!.trigger('keydown', { key: 'a' })
    expect(w.emitted('update:modelValue')).toBeUndefined()
  })
})
