import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { CanvasRecorder, req, type DrawCall } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpConstellation from './DpConstellation.vue'

const env = useFrameClock()
const mountDs = useMounts()

let rec: CanvasRecorder
beforeEach(() => {
  CanvasRecorder.install()
  rec = new CanvasRecorder().attachWhen((c) => c.classList.contains('dp-constellation__canvas'), 800, 500).activate()
  // jsdom reports a document that is not visible; the loop only runs for a visible one.
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => false })
})
afterEach(() => {
  rec.deactivate()
  delete (document as { hidden?: boolean }).hidden
})

const FRAME = 16
// 786 on both is the lower bound of 1,102 + 968 - 1,284: nobody in this audience lacks consent, as in the mock.
const GALLERY = { total: 1284, sms: 1102, email: 968, both: 786, population: 5000, drift: false }

function field(props: Record<string, unknown> = {}) {
  return mountDs(DpConstellation, { props: { ...GALLERY, ...props } })
}
type W = ReturnType<typeof field>
const ctx = () => req(rec.contexts.at(-1), 'the canvas context')
/** The dots drawn in the last frame. */
const drawn = () => ctx().frameCalls
/** SMS only, email only, both (ringed), lit without consent: the sprites in the order the plane makes them. */
const bySprite = () => [0, 1, 2, 3].map((s) => drawn().filter((c) => c.sprite === s).length)
// Where and how big, not which sprite: each plane numbers its own sprites.
const key = (c: DrawCall) => [c.x, c.y, c.w, c.h, c.alpha]
/** What the legend says for a row, as a screen reader hears it. */
const legend = (w: W, label: string) => {
  const item = w.findAll('.dp-legend__item').find((i) => i.text().startsWith(label))
  if (!item) throw new Error('no legend row ' + label)
  return Number(item.get('b .dp-sr').text().replace(/,/g, ''))
}
/** The count as a screen reader hears it: the plain number, not the padded tiles. */
const hudSpoken = (w: W) => w.get('.dp-constellation__hud > .dp-sr').text()
const isHidden = (w: { element: Element }) => (w.element as HTMLElement).hidden
const hudCount = (w: W) => Number(hudSpoken(w).replace(/,/g, ''))

describe('DpConstellation markup (FE2c row 4)', () => {
  it('is the mock\'s plane: the canvas hidden from assistive tech, the count, the legend and the tip', () => {
    const w = field()
    expect(w.classes()).toEqual(['dp-constellation'])
    const canvas = w.get('canvas.dp-constellation__canvas')
    expect(canvas.attributes('aria-hidden')).toBe('true')
    expect(w.get('.dp-constellation__hud').text()).toContain('people match')
    expect(w.get('.dp-constellation__hud').text()).toContain('of 5,000 customers')
    expect(w.find('.dp-constellation__legend .dp-legend').exists()).toBe(true)
    expect(isHidden(w.get('.dp-constellation__tip'))).toBe(true)
  })

  it('the count is the audience, in a split-flap whose padded tiles are not what is read out', () => {
    const w = field({ total: 590, sms: 500, email: 400, both: 310 })
    const flap = w.get('.dp-constellation__hud .dp-flap')
    expect(flap.classes()).toContain('dp-flap--lg')
    expect(flap.attributes('aria-hidden')).toBe('true')
    expect(flap.get('.dp-flap__cells').text()).toBe('0,590') // the mock's look: tiles of a constant width
    expect(hudSpoken(w)).toBe('590')
  })

  it('without a population it does not say "of N customers"', () => {
    const w = field({ population: undefined })
    expect(w.get('.dp-constellation__hud').text()).not.toContain('customers')
    expect(w.findAll('.dp-legend__item').some((i) => i.text().startsWith('Not in audience'))).toBe(false)
  })

  it('the label can say something else than "people match"', () => {
    expect(field({ label: 'will be reached' }).get('.dp-constellation__hud p b').text()).toBe('will be reached')
  })
})

describe('DpConstellation legend: the real numbers (FE2c row 4)', () => {
  it('shows the exact audience split, from the numbers it is given', () => {
    const w = field()
    expect(legend(w, 'Both')).toBe(786)
    expect(legend(w, 'SMS only')).toBe(316)
    expect(legend(w, 'Email only')).toBe(182)
    expect(legend(w, 'Not in audience')).toBe(3716)
  })

  it('has the mock\'s keys, and a row for people with no consent only when there are some', async () => {
    const w = field()
    expect(w.findAll('.dp-legend__key').map((k) => k.classes().filter((c) => c !== 'dp-legend__key')[0])).toEqual(['dp-legend__key--both', 'dp-legend__key--sms', 'dp-legend__key--email', 'dp-legend__key--ground'])
    expect(w.findAll('.dp-legend__item').some((i) => i.text().startsWith('No consent'))).toBe(false)
    await w.setProps({ total: 100, sms: 30, email: 20, both: 0 })
    await env.clock.drain(FRAME)
    expect(legend(w, 'No consent')).toBe(50)
  })

  it('follows a change to the numbers, exactly, down and up', async () => {
    const w = field()
    await w.setProps({ total: 590, sms: 506, email: 445, both: 361 })
    await env.clock.drain(FRAME)
    expect([legend(w, 'Both'), legend(w, 'SMS only'), legend(w, 'Email only'), legend(w, 'Not in audience'), hudCount(w)]).toEqual([361, 145, 84, 4410, 590])
    await w.setProps({ total: 4650, sms: 3990, email: 3506, both: 2846 })
    await env.clock.drain(FRAME)
    expect([legend(w, 'Both'), legend(w, 'SMS only'), legend(w, 'Email only'), legend(w, 'Not in audience'), hudCount(w)]).toEqual([2846, 1144, 660, 350, 4650])
  })

  it('stays the real numbers when the plane only represents them: 30,000 of 120,000 customers', () => {
    const w = field({ total: 30_000, sms: 24_000, email: 15_000, both: 9000, population: 120_000 })
    expect(legend(w, 'Both')).toBe(9000)
    expect(legend(w, 'SMS only')).toBe(15_000)
    expect(legend(w, 'Email only')).toBe(6000)
    expect(legend(w, 'Not in audience')).toBe(90_000)
    expect(hudCount(w)).toBe(30_000)
    expect(w.get('.dp-constellation__hud').text()).toContain('of 120,000 customers')
    // ...while the dots are capped: a quarter of 5,000.
    expect(drawn()).toHaveLength(1250)
  })

  it('the numbers are counted by the flap, so a change is seen, not jumped to', async () => {
    const w = field()
    await w.setProps({ total: 590, sms: 506, email: 445, both: 361 })
    await env.clock.advance(300, FRAME)
    const mid = Number(w.get('.dp-constellation__hud .dp-flap__cells').text().replace(/,/g, ''))
    expect(mid).toBeGreaterThan(590)
    expect(mid).toBeLessThan(1284)
    await env.clock.drain(FRAME)
    expect(w.get('.dp-constellation__hud .dp-flap__cells').text()).toBe('0,590')
  })
})

describe('DpConstellation dots follow the audience (FE2c row 4)', () => {
  it('lights one dot for every customer in the audience, in the colour of each channel', () => {
    field()
    expect(drawn()).toHaveLength(1284)
    expect(bySprite()).toEqual([316, 182, 786, 0])
  })

  it('a count that drops dims dots: some fade out first, and when it settles the lit dots are the new ones', async () => {
    const w = field()
    await w.setProps({ total: 590, sms: 506, email: 445, both: 361 })
    await env.clock.advance(250, FRAME)
    expect(drawn().length).toBeGreaterThan(590) // still fading: not all gone at once
    expect(drawn().some((c) => c.alpha < 0.6)).toBe(true) // and some of them are dim
    await env.clock.drain(FRAME)
    expect(drawn()).toHaveLength(590)
    expect(bySprite()).toEqual([145, 84, 361, 0])
    expect(env.clock.pending).toBe(0)
  })

  it('a count that rises lights dots: more of them appear, and when it settles the lit dots are the new ones', async () => {
    const w = field({ total: 590, sms: 506, email: 445, both: 361 })
    expect(drawn()).toHaveLength(590)
    await w.setProps({ total: 4650, sms: 3990, email: 3506, both: 2846 })
    await env.clock.advance(250, FRAME)
    expect(drawn().length).toBeGreaterThan(590)
    await env.clock.drain(FRAME)
    expect(drawn()).toHaveLength(4650)
    expect(bySprite()).toEqual([1144, 660, 2846, 0])
  })

  it('a channel that changes while the audience does not re-colours the dots', async () => {
    const w = field({ total: 1000, sms: 500, email: 500, both: 0 })
    expect(bySprite()).toEqual([500, 500, 0, 0])
    await w.setProps({ sms: 900, email: 800, both: 700 })
    await env.clock.drain(FRAME)
    expect(drawn()).toHaveLength(1000)
    expect(bySprite()).toEqual([200, 100, 700, 0])
  })

  it('people with no consent on either channel are lit, in their own colour', () => {
    field({ total: 100, sms: 30, email: 20, both: 0, population: 1000 })
    expect(bySprite()).toEqual([30, 20, 0, 50])
  })

  it('under reduced motion a change is drawn at once', async () => {
    setReduced()
    const w = field()
    await w.setProps({ total: 590, sms: 506, email: 445, both: 361 })
    expect(drawn()).toHaveLength(590) // before any frame
    await env.clock.frame(FRAME) // the plane draws once more, and rests
    expect(env.clock.pending).toBe(0)
    expect(drawn()).toHaveLength(590)
  })

  it('shows the real audience as a picture of at most 5,000 dots, however big the population', () => {
    field({ total: 900_000, sms: 700_000, email: 800_000, both: 600_000, population: 1_000_000 })
    expect(drawn()).toHaveLength(4500)
  })
})

describe('DpConstellation seed (FE2c row 4)', () => {
  it('the same seed draws the same layout, every dot in the same place; another seed another', () => {
    field({ seed: 7 })
    const a = ctx().frameCalls.map(key)
    field({ seed: 7 })
    const b = ctx().frameCalls.map(key)
    field({ seed: 8 })
    const c = ctx().frameCalls.map(key)
    expect(a).toHaveLength(1284)
    expect(b).toEqual(a)
    expect(c).not.toEqual(a)
  })

  it('changing the seed draws the new layout', async () => {
    const w = field({ seed: 7 })
    const before = drawn().map(key)
    await w.setProps({ seed: 8 })
    expect(drawn().map(key)).not.toEqual(before)
    expect(drawn()).toHaveLength(1284)
  })
})

describe('DpConstellation remakes the plane when its size changes (FE2c row 4)', () => {
  it('a population of another size is a plane of another size: the same as one opened with it', async () => {
    const w = field()
    await w.setProps({ population: 1000, total: 200, sms: 150, email: 120, both: 80 })
    const remade = drawn().map(key)
    field({ population: 1000, total: 200, sms: 150, email: 120, both: 80 })
    expect(remade).toHaveLength(200)
    expect(remade).toEqual(drawn().map(key))
  })

  it('the old plane is stopped when a new one is made: only one is swaying', async () => {
    const w = field({ drift: true })
    await env.clock.advance(100, FRAME)
    expect(env.clock.pending).toBe(1)
    await w.setProps({ seed: 99 })
    await env.clock.advance(100, FRAME)
    expect(env.clock.pending).toBe(1)
  })
})

describe('DpConstellation hover, replay and the tip (FE2c row 4)', () => {
  it('tells the screen which sample customer a hovered dot stands for, and where, and tells it when the pointer leaves', async () => {
    const onHover = vi.fn()
    const w = field({ onHover, samples: 5 })
    const dot = drawn()[0]!
    const x = dot.x + dot.w / 2
    const y = dot.y + dot.h / 2
    w.get('canvas').element.dispatchEvent(new MouseEvent('pointermove', { clientX: x, clientY: y, bubbles: true }))
    expect(onHover).toHaveBeenCalledTimes(1)
    const point = onHover.mock.calls[0]![0]
    expect(point.sample).toBeGreaterThanOrEqual(0)
    expect(point.sample).toBeLessThan(5)
    expect(['sms', 'email', 'both', 'none']).toContain(point.channel)
    w.get('canvas').element.dispatchEvent(new MouseEvent('pointerleave', { bubbles: true }))
    expect(onHover).toHaveBeenLastCalledWith(null)
  })

  it('shows the screen\'s own tip next to the dot while one is hovered', async () => {
    const w = mountDs(DpConstellation, { props: { ...GALLERY }, slots: { tip: '<template #tip="{ point }">Sample {{ point.sample + 1 }} · {{ point.channel }}</template>' } })
    const dot = drawn()[0]!
    w.get('canvas').element.dispatchEvent(new MouseEvent('pointermove', { clientX: dot.x + dot.w / 2, clientY: dot.y + dot.h / 2, bubbles: true }))
    await nextTick()
    const tip = w.get('.dp-constellation__tip')
    expect(isHidden(tip)).toBe(false)
    // At the dot it is about.
    expect(tip.attributes('style')).toMatch(/left: [\d.]+px; top: [\d.]+px/)
    expect(tip.text()).toMatch(/^Sample \d · (sms|email|both|none)$/)
    w.get('canvas').element.dispatchEvent(new MouseEvent('pointerleave', { bubbles: true }))
    await nextTick()
    expect(isHidden(tip)).toBe(true)
  })

  it('a click gives the point to the screen', async () => {
    const onSelect = vi.fn()
    const w = field({ onSelect })
    const dot = drawn()[0]!
    w.get('canvas').element.dispatchEvent(new MouseEvent('pointermove', { clientX: dot.x + dot.w / 2, clientY: dot.y + dot.h / 2, bubbles: true }))
    w.get('canvas').element.dispatchEvent(new MouseEvent('click', { clientX: dot.x + dot.w / 2, clientY: dot.y + dot.h / 2, bubbles: true }))
    expect(onSelect).toHaveBeenCalledTimes(1)
    expect(onSelect.mock.calls[0]![0]).toHaveProperty('channel')
  })

  it('replay() clears the plane and lights the audience again, with the ripple', async () => {
    const w = field()
    const vm = w.vm as unknown as { replay: () => void }
    vm.replay()
    await nextTick()
    await env.clock.advance(50, FRAME)
    expect(drawn().length).toBeLessThan(1284)
    await env.clock.advance(200, FRAME)
    const mid = drawn().length
    expect(mid).toBeGreaterThan(0)
    await env.clock.drain(FRAME)
    expect(drawn()).toHaveLength(1284)
    expect(bySprite()).toEqual([316, 182, 786, 0])
  })
})

describe('DpConstellation lifecycle (FE2c row 5)', () => {
  it('unmounting mid-ripple leaves no frame, draws nothing more and breaks nothing', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const w = field()
    await w.setProps({ total: 590, sms: 506, email: 445, both: 361 })
    await env.clock.advance(100, FRAME)
    expect(env.clock.pending).toBeGreaterThan(0)
    const clears = ctx().clears
    w.unmount()
    expect(env.clock.pending).toBe(0)
    await env.clock.advance(3000, FRAME)
    expect(ctx().clears).toBe(clears)
    expect(error).not.toHaveBeenCalled()
    expect(warn).not.toHaveBeenCalled()
  })

  it('the plane sways while it is on screen, and stops with the component', async () => {
    const w = field({ drift: true })
    await env.clock.advance(200, FRAME)
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    expect(env.clock.pending).toBe(0)
  })

  it('does not sway under reduced motion, or when asked not to', async () => {
    field({ drift: false })
    await env.clock.advance(200, FRAME)
    expect(env.clock.pending).toBe(0)
    setReduced()
    field({ drift: true })
    await env.clock.advance(200, FRAME)
    expect(env.clock.pending).toBe(0)
  })

  it('a hover on an unmounted plane does nothing', async () => {
    const onHover = vi.fn()
    const w = field({ onHover })
    const canvas = w.get('canvas').element
    const dot = drawn()[0]!
    w.unmount()
    canvas.dispatchEvent(new MouseEvent('pointermove', { clientX: dot.x + 1, clientY: dot.y + 1, bubbles: true }))
    expect(onHover).not.toHaveBeenCalled()
  })
})

/** The legend rows as a reader meets them: the words, without the number. */
const rows = (w: W) => w.findAll('.dp-legend__item').map((i) => i.text().replace(i.get('b').text(), '').trim())

// T15: the legend is exact only with the overlap the CRM counted. sms + email - total is a lower
// bound (the audience also holds people with no consent), so without the overlap no count is made
// of it.
describe('DpConstellation shows the overlap exactly, or not at all (T15 row 4)', () => {
  // 1,000 people, 800 on SMS, 900 on email, 750 on both: 50 SMS only, 150 email only, 50 neither.
  // The lower bound would say 700 on both, 100 SMS only and 200 email only, and nobody with neither.
  const EXACT = { total: 1000, sms: 800, email: 900, both: 750, population: 5000 }

  it('the legend is the four exact groups and who is outside, from the overlap it is given', () => {
    const w = field(EXACT)
    expect(rows(w)).toEqual(['Both', 'SMS only', 'Email only', 'No consent', 'Not in audience'])
    expect([legend(w, 'Both'), legend(w, 'SMS only'), legend(w, 'Email only'), legend(w, 'No consent'), legend(w, 'Not in audience')]).toEqual([750, 50, 150, 50, 4000])
  })

  it('the dots split in proportion to those exact groups, not to the lower bound', () => {
    field(EXACT)
    expect(drawn()).toHaveLength(1000)
    expect(bySprite()).toEqual([50, 150, 750, 50]) // SMS only, email only, both, no consent
  })

  it('a change of the overlap alone moves the legend and the dots', async () => {
    const w = field(EXACT)
    await w.setProps({ both: 700 }) // the fewest that is possible
    await env.clock.drain(FRAME)
    // Nobody is left without consent at the fewest, so that row goes, as it does whenever it would be 0.
    expect(rows(w)).toEqual(['Both', 'SMS only', 'Email only', 'Not in audience'])
    expect([legend(w, 'Both'), legend(w, 'SMS only'), legend(w, 'Email only')]).toEqual([700, 100, 200])
    expect(bySprite()).toEqual([100, 200, 700, 0])
  })

  it('an overlap of zero is shown as zero', () => {
    const w = field({ total: 100, sms: 30, email: 20, both: 0, population: 1000 })
    expect(legend(w, 'Both')).toBe(0)
    expect(legend(w, 'No consent')).toBe(50)
  })

  it('without the overlap it says the audience, SMS, email and who is out, and no Both, SMS only, Email only or No consent', () => {
    const w = field({ both: undefined })
    expect(rows(w)).toEqual(['SMS', 'Email', 'Not in audience'])
    expect([legend(w, 'SMS'), legend(w, 'Email'), legend(w, 'Not in audience'), hudCount(w)]).toEqual([1102, 968, 3716, 1284])
    // 786 is what the numbers alone can say, as a lower bound: it must not be on the screen as a count.
    expect(w.get('.dp-constellation__legend').text()).not.toContain('786')
    expect(w.text()).not.toMatch(/\b(316|182)\b/)
  })

  it('a null overlap, as an audience saved before it was counted has, is the same as none', () => {
    const w = field({ both: null })
    expect(rows(w)).toEqual(['SMS', 'Email', 'Not in audience'])
  })

  it('without the overlap and without a population, the legend is just SMS and email', () => {
    const w = field({ both: undefined, population: undefined })
    expect(rows(w)).toEqual(['SMS', 'Email'])
  })

  it('the keys of the rows without the overlap are the channels\' own, and the ground', () => {
    const w = field({ both: undefined })
    expect(w.findAll('.dp-legend__key').map((k) => k.classes().filter((c) => c !== 'dp-legend__key')[0])).toEqual(['dp-legend__key--sms', 'dp-legend__key--email', 'dp-legend__key--ground'])
  })

  it('the overlap arriving later turns the numbers exact: the legend follows from SMS and email to the four groups', async () => {
    const w = field({ ...EXACT, both: undefined })
    expect(rows(w)).toEqual(['SMS', 'Email', 'Not in audience'])
    await w.setProps({ both: 750 })
    await env.clock.drain(FRAME)
    expect(rows(w)).toEqual(['Both', 'SMS only', 'Email only', 'No consent', 'Not in audience'])
    expect(bySprite()).toEqual([50, 150, 750, 50])
  })
})

