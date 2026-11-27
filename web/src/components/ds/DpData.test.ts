import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpMeter from './DpMeter.vue'
import DpTable from './DpTable.vue'
import DpTally from './DpTally.vue'

const env = useFrameClock()
const mountDs = useMounts()

describe('DpMeter (FE2b row 1)', () => {
  it('is the gallery meter: label, a bar filled by --p, and the value', () => {
    const w = mountDs(DpMeter, { props: { label: 'SMS', value: 1102, total: 1284, channel: 'sms' } })
    expect(w.classes()).toEqual(['dp-meter', 'dp-meter--sms'])
    const [label, bar, val] = [...w.element.children] as HTMLElement[]
    expect(label!.textContent).toBe('SMS')
    expect(bar!.className).toBe('dp-meter__bar')
    expect(bar!.querySelector('i')!.style.getPropertyValue('--p')).toBe('0.858')
    expect(val!.className).toBe('dp-meter__val')
    expect(val!.textContent).toBe('1,102')
  })

  it('has an email variant and a neutral one', () => {
    expect(mountDs(DpMeter, { props: { label: 'Email', value: 1, total: 2, channel: 'email' } }).classes()).toContain('dp-meter--email')
    expect(mountDs(DpMeter, { props: { label: 'x', value: 1, total: 2 } }).classes()).toEqual(['dp-meter'])
  })

  it('keeps the fill inside the bar and survives an empty total', () => {
    const fill = (value: number, total: number) =>
      (mountDs(DpMeter, { props: { label: 'x', value, total } }).get('.dp-meter__bar i').element as HTMLElement).style.getPropertyValue('--p')
    expect(fill(5, 4)).toBe('1')
    expect(fill(-3, 4)).toBe('0')
    expect(fill(3, 0)).toBe('0')
  })

  it('shows the text it is given instead of the count', () => {
    const w = mountDs(DpMeter, { props: { label: 'x', value: 1, total: 2, valueText: '50%' } })
    expect(w.get('.dp-meter__val').text()).toBe('50%')
  })
})

describe('DpTally (FE2b row 1)', () => {
  const ITEMS = [
    { key: 'del', label: 'Delivered', value: 1079, tone: 'leaf' as const },
    { key: 'und', label: 'Undelivered', value: 14 },
    { key: 'fail', label: 'Failed', value: 9, tone: 'alarm' as const, sub: 'invalid number' },
    { key: 'retry', label: 'Retried', value: 37, tone: 'sms' as const, sub: '429 / 5xx' },
  ]

  it('is the gallery tally: a dl with an item per number, a toned top edge, a label and a split-flap value', () => {
    const w = mountDs(DpTally, { props: { items: ITEMS, label: 'SMS outcome' } })
    expect(w.element.tagName).toBe('DL')
    expect(w.classes()).toEqual(['dp-tally'])
    expect(w.attributes('aria-label')).toBe('SMS outcome')
    const items = w.findAll('.dp-tally__item')
    expect(items.map((i) => i.classes().join(' '))).toEqual([
      'dp-tally__item dp-tally__item--leaf',
      'dp-tally__item',
      'dp-tally__item dp-tally__item--alarm',
      'dp-tally__item dp-tally__item--sms',
    ])
    expect(items[0]!.get('dt.dp-tally__label').text()).toBe('Delivered')
    expect(items[0]!.get('dd.dp-tally__value .dp-flap.dp-flap--plain .dp-sr').text()).toBe('1,079')
    expect(items[2]!.get('.dp-tally__sub').text()).toBe('invalid number')
    expect(items[1]!.find('.dp-tally__sub').exists()).toBe(false)
  })

  it('a value that changes is counted by the flap, and lands exactly', async () => {
    const w = mountDs(DpTally, { props: { items: ITEMS } })
    await w.setProps({ items: ITEMS.map((i) => (i.key === 'del' ? { ...i, value: 1100 } : i)) })
    await env.clock.drain(10)
    expect(w.findAll('.dp-tally__item')[0]!.get('.dp-sr').text()).toBe('1,100')
  })

  it('lets a screen draw its own value, for the circled zero', () => {
    const w = mountDs(DpTally, {
      props: { items: [{ key: 'dup', label: 'Duplicates', value: 0, tone: 'leaf' as const }] },
      slots: {
        value: ({ item }: { item: { value: number } }) => `custom ${item.value}`,
      },
    })
    expect(w.get('.dp-tally__value').text()).toBe('custom 0')
  })
})

describe('DpTable (FE2b row 1)', () => {
  const table = (props: Record<string, unknown> = {}) =>
    mountDs(DpTable, {
      props,
      slots: {
        head: '<tr><th scope="col">Customer</th><th scope="col" class="is-num">Last cart</th></tr>',
        default: '<tr><td>Elif K.</td><td class="is-num">3 d ago</td></tr><tr><td>Mert A.</td><td class="is-num">6 d ago</td></tr>',
      },
    })

  it('is the gallery wrap around the table, with the head and the rows in their slots', () => {
    const w = table({ caption: 'Sample · 5 of 1,284 · example data, masked' })
    expect(w.classes()).toEqual(['dp-table-wrap'])
    const t = w.get('table.dp-table')
    expect(t.get('caption').text()).toBe('Sample · 5 of 1,284 · example data, masked')
    expect(t.findAll('thead th').map((h) => h.attributes('scope'))).toEqual(['col', 'col'])
    expect(t.findAll('tbody tr')).toHaveLength(2)
    expect(t.get('tbody td.is-num').text()).toBe('3 d ago')
  })

  it('leaves out the caption when there is none, and can be compact', () => {
    const w = table({ compact: true })
    expect(w.find('caption').exists()).toBe(false)
    expect(w.get('table').classes()).toEqual(['dp-table', 'dp-table--compact'])
  })

  it('scrolls inside its wrap only: the wrap is the overflow container and the table never widens the page', () => {
    const css = readFileSync(resolve(__dirname, '../../styles/system.css'), 'utf8')
    const rule = /\.dp-table-wrap\s*\{([^}]*)\}/.exec(css)![1]!
    expect(rule).toContain('overflow-x: auto')
    expect(rule).toContain('max-width: 100%')
  })
})
