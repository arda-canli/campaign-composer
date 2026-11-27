// The human moment of the approval (signature, stamp) and the circled zero: all three draw or
// land when told to, and all three must be cancelled when their screen goes away.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { settle } from '@/test/frameClock'
import { useMounts } from '@/test/mounting'
import DpCircledZero from './DpCircledZero.vue'
import DpSignature from './DpSignature.vue'
import DpStamp from './DpStamp.vue'

const env = useFrameClock()
const mountDs = useMounts()

// jsdom measures no path. A fixed length gives the draw something to count along.
beforeEach(() => {
  Object.defineProperty(SVGElement.prototype, 'getTotalLength', { configurable: true, value: () => 300 })
})
afterEach(() => {
  delete (SVGElement.prototype as { getTotalLength?: unknown }).getTotalLength
})

type Played = { play: (...a: unknown[]) => Promise<boolean> }
const play = (w: ReturnType<typeof mountDs>, ...args: unknown[]) => (w.vm as unknown as Played).play(...args)
const pathOf = (w: ReturnType<typeof mountDs>) => w.get('svg.dp-sig path').element as SVGPathElement
const offset = (w: ReturnType<typeof mountDs>) => pathOf(w).style.strokeDashoffset

describe('DpSignature (FE2b rows 1 and 3)', () => {
  it('is the gallery signature: an svg.dp-sig with one path, decorative unless it has a name', () => {
    const w = mountDs(DpSignature)
    expect(w.element.tagName.toLowerCase()).toBe('svg')
    expect(w.classes()).toEqual(['dp-sig'])
    expect(w.attributes('viewBox')).toBe('0 0 240 92')
    expect(w.attributes('aria-hidden')).toBe('true')
    expect(w.findAll('path')).toHaveLength(1)
    expect(pathOf(w).getAttribute('d')).toMatch(/^M30 34 /)
    const named = mountDs(DpSignature, { props: { name: 'Elif K.' } })
    expect(named.attributes('role')).toBe('img')
    expect(named.attributes('aria-label')).toBe('Signature of Elif K.')
    expect(named.attributes('aria-hidden')).toBeUndefined()
  })

  it('is fully drawn at rest', () => {
    const w = mountDs(DpSignature)
    expect(pathOf(w).style.strokeDasharray).toBe('')
    expect(offset(w)).toBe('')
  })

  it('play() hides it and redraws it like a pen, then leaves it fully drawn and resolves true', async () => {
    const w = mountDs(DpSignature)
    const done = play(w, { duration: 0.5 })
    expect(offset(w)).toBe('300')
    const seen: number[] = []
    for (let i = 0; i < 70; i++) {
      await env.clock.frame(10)
      if (offset(w) !== '') seen.push(Number(offset(w)))
    }
    expect(seen.some((n) => n > 0 && n < 300)).toBe(true)
    expect(seen).toEqual([...seen].sort((a, b) => b - a)) // the stroke only grows
    expect(await done).toBe(true)
    expect(offset(w)).toBe('')
    expect(pathOf(w).style.strokeDasharray).toBe('')
    expect(w.emitted('played')).toEqual([[]])
  })

  it('autoplay draws it when mounted', async () => {
    const w = mountDs(DpSignature, { props: { autoplay: true } })
    expect(offset(w)).toBe('300')
    await env.clock.drain(10)
    expect(offset(w)).toBe('')
    expect(w.emitted('played')).toHaveLength(1)
  })

  it('without autoplay nothing draws until play() is called', async () => {
    mountDs(DpSignature)
    await env.clock.advance(500, 10)
    expect(env.clock.pending).toBe(0)
  })

  it('unmounting mid-draw cancels it: no frame left, no played event, no errors', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const onPlayed = vi.fn() // a listener, not emitted(): it sees anything emitted, however late
    const w = mountDs(DpSignature, { props: { onPlayed } })
    const done = play(w, { duration: 1 })
    await env.clock.advance(300, 10)
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    expect(env.clock.pending).toBe(0)
    expect(await done).toBe(false)
    await env.clock.advance(2000, 10)
    expect(onPlayed).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
  })

  it('a second play() restarts it; the first resolves false and says nothing', async () => {
    const w = mountDs(DpSignature)
    const first = play(w, { duration: 1 })
    await env.clock.advance(300, 10)
    const second = play(w, { duration: 0.3 })
    expect(await first).toBe(false)
    await env.clock.drain(10)
    expect(await second).toBe(true)
    expect(w.emitted('played')).toHaveLength(1)
  })

  it('under reduced motion it is drawn at once and play() resolves true without a frame', async () => {
    setReduced()
    const w = mountDs(DpSignature)
    expect(await play(w)).toBe(true)
    expect(offset(w)).toBe('')
    expect(env.clock.pending).toBe(0)
    expect(w.emitted('played')).toHaveLength(1)
  })
})

describe('DpStamp (FE2b rows 1 and 3)', () => {
  const stamp = (props: Record<string, unknown> = {}) =>
    mountDs(DpStamp, { props: { text: 'Approved', detail: 'Elif K. · 14:02', ...props } })

  it('is the gallery stamp: role img with a label, a big word and a small line, hidden until played', () => {
    const w = stamp()
    expect(w.classes()).toEqual(['dp-stamp', 'is-pending'])
    expect(w.attributes('role')).toBe('img')
    expect(w.attributes('aria-label')).toBe('Approved Elif K. · 14:02')
    expect(w.get('.dp-stamp__big').text()).toBe('Approved')
    expect(w.get('.dp-stamp__small').text()).toBe('Elif K. · 14:02')
  })

  it('takes its accessible label from the prop when there is one, and drops the small line when there is none', () => {
    const w = stamp({ label: 'Approved by Elif K. at 14:02' })
    expect(w.attributes('aria-label')).toBe('Approved by Elif K. at 14:02')
    const bare = mountDs(DpStamp, { props: { text: 'Sent' } })
    expect(bare.find('.dp-stamp__small').exists()).toBe(false)
    expect(bare.attributes('aria-label')).toBe('Sent')
  })

  it('a stamp that is already stamped (a finished campaign) is shown at rest, without the motion', async () => {
    const w = stamp({ stamped: true })
    expect(w.classes()).toEqual(['dp-stamp'])
    await settle()
    expect(env.clock.pending).toBe(0)
  })

  it('play() lands it big and tilted, settles it, and ends at rest, not pending, resolving true', async () => {
    const w = stamp()
    const done = play(w)
    await nextTick()
    expect(w.classes()).not.toContain('is-pending')
    const el = w.element as HTMLElement
    await env.clock.advance(60, 10)
    expect(el.style.transform).toContain('scale(')
    expect(Number(el.style.opacity)).toBeGreaterThan(0)
    await env.clock.drain(10)
    expect(await done).toBe(true)
    expect(el.style.transform).toBe('')
    expect(el.style.opacity).toBe('')
    expect(w.classes()).toEqual(['dp-stamp'])
    expect(w.emitted('played')).toEqual([[]])
  })

  it('the sheet under it takes the hit and ends still', async () => {
    const host = mountDs({ components: { DpStamp }, template: '<article class="dp-signoff"><DpStamp text="Approved" /></article>' })
    const sheet = host.element as HTMLElement
    const w = host.getComponent(DpStamp)
    const done = (w.vm as unknown as Played).play()
    const moves = new Set<string>()
    for (let i = 0; i < 60; i++) {
      await env.clock.frame(10)
      moves.add(sheet.style.transform)
    }
    await done
    expect([...moves].some((t) => t.startsWith('translate('))).toBe(true)
    expect(sheet.style.transform).toBe('')
  })

  it('a prop change from not stamped to stamped plays it', async () => {
    const w = stamp()
    await w.setProps({ stamped: true })
    expect(w.classes()).not.toContain('is-pending')
    await env.clock.advance(60, 10)
    expect((w.element as HTMLElement).style.transform).toContain('scale(')
    await env.clock.drain(10)
    expect(w.classes()).toEqual(['dp-stamp'])
  })

  it('a stamp the screen already played is not played again when it then says stamped', async () => {
    const w = stamp()
    const done = play(w)
    await env.clock.drain(10)
    await done
    await w.setProps({ stamped: true })
    expect(env.clock.pending).toBe(0)
    expect(w.emitted('played')).toHaveLength(1)
  })

  it('unmounting mid-landing cancels it: no frame left, no played event, no errors', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const onPlayed = vi.fn()
    const w = stamp({ onPlayed })
    const done = play(w)
    await env.clock.advance(100, 10)
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    expect(env.clock.pending).toBe(0)
    expect(await done).toBe(false)
    await env.clock.advance(1000, 10)
    expect(onPlayed).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
  })

  it('under reduced motion it is there at once', async () => {
    setReduced()
    const w = stamp()
    expect(await play(w)).toBe(true)
    expect(w.classes()).toEqual(['dp-stamp'])
    expect((w.element as HTMLElement).style.opacity).toBe('')
    expect(env.clock.pending).toBe(0)
    expect(w.emitted('played')).toHaveLength(1)
  })
})

describe('DpCircledZero (FE2b rows 1 and 3)', () => {
  const RING = 'M74 9C56 -1 14 4 7 27C0 51 46 60 78 49C97 42 99 19 66 8'
  const zero = (props: Record<string, unknown> = {}) => mountDs(DpCircledZero, { props: { value: 0, play: true, ...props } })
  const ring = (w: ReturnType<typeof zero>) => w.find('.dp-circle__ring')
  const d = (w: ReturnType<typeof zero>) => ring(w).get('path').attributes('d') ?? ''

  it('is the gallery mark: a wrapper around a plain split-flap number', () => {
    const w = zero()
    expect(w.classes()).toContain('dp-circle')
    const flap = w.get('.dp-flap')
    expect(flap.classes()).toEqual(expect.arrayContaining(['dp-flap--plain']))
    expect(flap.get('.dp-sr').text()).toBe('0')
  })

  it('draws the ring in one stroke when the value is 0 and play is set, and ends with the full ring', async () => {
    const w = zero()
    expect(ring(w).exists()).toBe(true)
    expect(ring(w).attributes('aria-hidden')).toBe('true')
    const seen = new Set<string>()
    for (let i = 0; i < 70; i++) {
      await env.clock.frame(10)
      seen.add(d(w))
    }
    expect(seen.size).toBeGreaterThan(3) // it grew through the frames
    expect(d(w)).toBe(RING)
    expect(env.clock.pending).toBe(0)
  })

  it('does not draw while play is not set, and draws when it turns true', async () => {
    const w = zero({ play: false })
    expect(ring(w).exists()).toBe(false)
    await w.setProps({ play: true })
    expect(ring(w).exists()).toBe(true)
    await env.clock.drain(10)
    expect(d(w)).toBe(RING)
  })

  it('never circles a number that is not zero: a duplicate is the one thing that must not look fine', async () => {
    const w = zero({ value: 3 })
    expect(ring(w).exists()).toBe(false)
    expect(w.get('.dp-flap .dp-sr').text()).toBe('3')
    expect(env.clock.pending).toBe(0)
  })

  it('takes the ring away if the value stops being zero, and stops the ring that was being drawn', async () => {
    const w = zero()
    await env.clock.advance(100, 10)
    const path = ring(w).get('path').element
    await w.setProps({ value: 1 })
    expect(ring(w).exists()).toBe(false)
    const settled = path.getAttribute('d')
    await env.clock.advance(1000, 10)
    expect(ring(w).exists()).toBe(false)
    expect(path.getAttribute('d')).toBe(settled) // the draw no longer touches it
  })

  it('unmounting mid-draw cancels it: no frame left, no errors', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const w = zero()
    await env.clock.advance(100, 10)
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    expect(env.clock.pending).toBe(0)
    await env.clock.advance(1000, 10)
    expect(error).not.toHaveBeenCalled()
  })

  it('under reduced motion the full ring is there at once', async () => {
    setReduced()
    const w = zero()
    await settle()
    expect(d(w)).toBe(RING)
    expect(env.clock.pending).toBe(0)
  })
})
