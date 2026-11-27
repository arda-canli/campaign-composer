import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpFlap from './DpFlap.vue'

const env = useFrameClock()
const mountDs = useMounts()

const cells = (w: ReturnType<typeof mountDs>) => w.get('.dp-flap__cells').text()
const sr = (w: ReturnType<typeof mountDs>) => w.get('.dp-sr').text()

describe('DpFlap markup (FE2b row 1)', () => {
  it('is the gallery flap: .dp-flap with a size, one tile per digit, grouped, plus the screen-reader copy', () => {
    const w = mountDs(DpFlap, { props: { value: 1284, size: 'xl', pad: 4 } })
    expect(w.classes()).toEqual(['dp-flap', 'dp-flap--xl'])
    expect(w.attributes('data-pad')).toBe('4')
    expect(w.attributes('data-value')).toBe('1284')
    const cellsEl = w.get('.dp-flap__cells')
    expect(cellsEl.attributes('aria-hidden')).toBe('true')
    expect(cellsEl.findAll('b.dp-flap__d').map((b) => b.text())).toEqual(['1', '2', '8', '4'])
    expect(cellsEl.findAll('i.dp-flap__sep').map((i) => i.text())).toEqual([','])
    expect(sr(w)).toBe('1,284')
  })

  it('pads and groups: 968 with pad 4 is 0,968; group off drops the comma', () => {
    expect(cells(mountDs(DpFlap, { props: { value: 968, pad: 4 } }))).toBe('0,968')
    expect(cells(mountDs(DpFlap, { props: { value: 12345, group: false } }))).toBe('12345')
  })

  it.each([
    [{ ink: true }, 'dp-flap--ink'],
    [{ plain: true }, 'dp-flap--plain'],
    [{ tone: 'alarm' }, 'dp-flap--alarm'],
    [{ tone: 'leaf' }, 'dp-flap--leaf'],
    [{ tone: 'signal' }, 'dp-flap--signal'],
    [{ size: 'md' }, 'dp-flap--md'],
  ])('%j adds %s', (props, cls) => {
    expect(mountDs(DpFlap, { props: { value: 1, ...props } }).classes()).toContain(cls)
  })

  it('shows a string as one tile per letter or digit (a clock), without number formatting', () => {
    const w = mountDs(DpFlap, { props: { value: '14:02:18', size: 'md', ink: true } })
    expect(cells(w)).toBe('14:02:18')
    expect(w.get('.dp-flap__cells').findAll('i.dp-flap__sep').map((i) => i.text())).toEqual([':', ':'])
    expect(w.attributes('data-value')).toBe('14:02:18')
  })

  it('is a span, so it can sit in a sentence', () => {
    expect(mountDs(DpFlap, { props: { value: 0 } }).element.tagName).toBe('SPAN')
  })
})

describe('DpFlap motion (FE2b row 3)', () => {
  it('counts from the old value to the new one on a prop change, in steps, and lands exactly', async () => {
    const w = mountDs(DpFlap, { props: { value: 100, duration: 0.5 } })
    expect(cells(w)).toBe('100')
    await w.setProps({ value: 200 })
    const seen: number[] = []
    for (let i = 0; i < 80; i++) {
      await env.clock.frame(10)
      seen.push(Number(cells(w).replace(/,/g, '')))
    }
    expect(seen.every((n) => n >= 100 && n <= 200)).toBe(true)
    expect(seen.some((n) => n > 100 && n < 200)).toBe(true) // it passed through values in between
    expect(seen).toEqual([...seen].sort((a, b) => a - b)) // never backwards
    expect(cells(w)).toBe('200')
    expect(w.attributes('data-value')).toBe('200')
    expect(sr(w)).toBe('200')
    expect(env.clock.pending).toBe(0)
  })

  it('counts down as well, grouped and padded all the way', async () => {
    const w = mountDs(DpFlap, { props: { value: 1284, pad: 4, duration: 0.3 } })
    await w.setProps({ value: 968 })
    await env.clock.drain(10)
    expect(cells(w)).toBe('0,968')
    expect(sr(w)).toBe('0,968')
  })

  it('keeps the screen-reader text equal to what the tiles show, from the first frame to the last', async () => {
    const w = mountDs(DpFlap, { props: { value: 10, duration: 0.4 } })
    await w.setProps({ value: 90 })
    for (let i = 0; i < 60; i++) {
      await env.clock.frame(10)
      expect(sr(w)).toBe(cells(w))
    }
    expect(sr(w)).toBe('90')
  })

  it('duration 0 cuts straight to the new value (for counters fed every frame)', async () => {
    const w = mountDs(DpFlap, { props: { value: 5, duration: 0 } })
    await w.setProps({ value: 6 })
    expect(cells(w)).toBe('6')
    expect(env.clock.pending).toBe(0)
  })

  it('a string value is a hard cut whatever the duration', async () => {
    const w = mountDs(DpFlap, { props: { value: '14:02:11', duration: 1 } })
    await w.setProps({ value: '14:02:12' })
    expect(cells(w)).toBe('14:02:12')
    expect(env.clock.pending).toBe(0)
  })

  it('a second change mid-count continues from where the tiles are and lands on the latest value', async () => {
    const w = mountDs(DpFlap, { props: { value: 0, duration: 1 } })
    await w.setProps({ value: 1000 })
    await env.clock.advance(400, 10)
    const midway = Number(cells(w).replace(/,/g, ''))
    expect(midway).toBeGreaterThan(0)
    await w.setProps({ value: 50 })
    await env.clock.drain(10)
    expect(cells(w)).toBe('50')
    expect(w.attributes('data-value')).toBe('50')
  })

  it('replay() cuts to the start value and counts up to the current one', async () => {
    const w = mountDs(DpFlap, { props: { value: 1284, duration: 0.5 } })
    const vm = w.vm as unknown as { replay: (from?: number) => void }
    vm.replay()
    await nextTick()
    expect(cells(w)).toBe('0')
    await env.clock.advance(200, 10)
    const mid = Number(cells(w).replace(/,/g, ''))
    expect(mid).toBeGreaterThan(0)
    expect(mid).toBeLessThan(1284)
    await env.clock.drain(10)
    expect(cells(w)).toBe('1,284')
  })

  it('unmounting mid-count cancels it: no frame left, nothing changes afterwards, no errors', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const w = mountDs(DpFlap, { props: { value: 0, duration: 1 } })
    await w.setProps({ value: 1000 })
    await env.clock.advance(300, 10)
    const el = w.element as HTMLElement
    const frozen = el.textContent
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    expect(env.clock.pending).toBe(0)
    await env.clock.advance(2000, 10)
    expect(el.textContent).toBe(frozen)
    expect(error).not.toHaveBeenCalled()
    expect(warn).not.toHaveBeenCalled()
  })

  it('under reduced motion a change shows the final value at once', async () => {
    setReduced()
    const w = mountDs(DpFlap, { props: { value: 100, duration: 1 } })
    await w.setProps({ value: 5000 })
    expect(cells(w)).toBe('5,000')
    expect(sr(w)).toBe('5,000')
    expect(env.clock.pending).toBe(0)
  })

  it('a change of pad or grouping repaints the same value at once', async () => {
    const w = mountDs(DpFlap, { props: { value: 968, pad: 0 } })
    await w.setProps({ pad: 4 })
    expect(cells(w)).toBe('0,968')
    await w.setProps({ group: false })
    expect(cells(w)).toBe('0968')
  })
})
