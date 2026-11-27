import { describe, expect, it, vi } from 'vitest'
import { flap } from './flap'
import { expectParity } from '@/test/motionParity'
import { fragment, html, req } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

function counter(attrs = ''): HTMLElement {
  // A class, not an id: jsdom's selector engine misses a scoped #id when the document holds a second one.
  const host = html(`<span class="ctr" ${attrs}></span>`)
  return host.querySelector<HTMLElement>('.ctr')!
}
const text = (el: HTMLElement) => req(el.querySelector('.dp-flap__cells'), 'the tiles').textContent
const tiles = (el: HTMLElement) => [...el.querySelectorAll('.dp-flap__cells > *')]

describe('flap: what it paints (row 3)', () => {
  it('groups thousands and pads: 968 with pad 4 shows 0,968', async () => {
    const el = counter()
    expect(await flap(el, 968, { pad: 4 })).toBe(true)
    expect(text(el)).toBe('0,968')
    expect(tiles(el).map((t) => `${t.tagName.toLowerCase()}.${t.className}:${t.textContent}`)).toEqual([
      'b.dp-flap__d:0',
      'i.dp-flap__sep:,',
      'b.dp-flap__d:9',
      'b.dp-flap__d:6',
      'b.dp-flap__d:8',
    ])
    expect(el.classList.contains('dp-flap')).toBe(true)
  })

  it('keeps data-value as the plain number and a screen-reader copy of what is shown', async () => {
    const el = counter()
    await flap(el, 968, { pad: 4 })
    expect(el.getAttribute('data-value')).toBe('968')
    const children = [...el.children]
    expect(children.map((c) => c.className)).toEqual(['dp-flap__cells', 'dp-sr'])
    expect(children[0]!.getAttribute('aria-hidden')).toBe('true')
    expect(children[1]!.textContent).toBe('0,968')
  })

  it('reads the pad from data-pad when no option is given, and the option wins', async () => {
    const el = counter('data-pad="5"')
    await flap(el, 42)
    expect(text(el)).toBe('00,042')
    await flap(el, 42, { pad: 3 })
    expect(text(el)).toBe('042')
  })

  it('leaves out the commas when asked', async () => {
    const el = counter()
    await flap(el, 1284, { comma: false })
    expect(text(el)).toBe('1284')
  })

  it('rounds, and clamps at zero', async () => {
    const el = counter()
    await flap(el, 3.6)
    expect(text(el)).toBe('4')
    await flap(el, -12)
    expect(text(el)).toBe('0')
    expect(el.getAttribute('data-value')).toBe('0')
  })

  it('gives a string one tile per letter or digit, a separator per other character, and keeps it as data-value', async () => {
    const el = counter()
    expect(await flap(el, '14:02:11')).toBe(true)
    expect(tiles(el).map((t) => t.className)).toEqual([
      'dp-flap__d', 'dp-flap__d', 'dp-flap__sep', 'dp-flap__d', 'dp-flap__d', 'dp-flap__sep', 'dp-flap__d', 'dp-flap__d',
    ])
    expect(text(el)).toBe('14:02:11')
    expect(el.getAttribute('data-value')).toBe('14:02:11')
    expect(el.querySelector('.dp-sr')!.textContent).toBe('14:02:11')
    await flap(el, 'AB-7')
    expect(text(el)).toBe('AB-7')
  })

  it('reuses the tiles when the shape is the same and rebuilds them when it changes', async () => {
    const el = counter()
    await flap(el, 120)
    const before = tiles(el)
    await flap(el, 121)
    expect(tiles(el)[0]).toBe(before[0])
    expect(text(el)).toBe('121')
    await flap(el, 1210)
    expect(tiles(el)[0]).not.toBe(before[0])
    expect(text(el)).toBe('1,210')
  })

  it('treats a non-finite number as text', async () => {
    const el = counter()
    await flap(el, Number.NaN)
    expect(text(el)).toBe('NaN')
  })

  it('resolves false for a missing element', async () => {
    expect(await flap(null, 5)).toBe(false)
    expect(await flap(undefined, 5)).toBe(false)
  })
})

describe('flap: counting (row 3)', () => {
  it('counts in stops, never backwards, and ends on the exact value', async () => {
    const el = counter()
    const seen: string[] = []
    const result = flap(el, 1284, { duration: 1 })
    for (let i = 0; i < 80; i++) {
      await env.clock.frame(16)
      seen.push(el.getAttribute('data-value') ?? '')
    }
    expect(await result).toBe(true)
    const values = seen.map(Number)
    expect(values).toEqual([...values].sort((a, b) => a - b))
    expect(new Set(values).size).toBeLessThanOrEqual(21) // 20 stops a second, plus the start
    expect(new Set(values).size).toBeGreaterThan(5) // and it did move in stops, not in one jump
    expect(el.getAttribute('data-value')).toBe('1284')
    expect(text(el)).toBe('1,284')
  })

  it('counts up from the current value, and from `from` when given', async () => {
    const el = counter()
    await flap(el, 100)
    const run = flap(el, 200, { duration: 0.5 })
    await env.clock.frame(16)
    expect(Number(el.getAttribute('data-value'))).toBeGreaterThanOrEqual(100)
    await env.clock.advance(700)
    expect(await run).toBe(true)
    expect(el.getAttribute('data-value')).toBe('200')

    const from = counter()
    const run2 = flap(from, 50, { duration: 0.5, from: 10 })
    await env.clock.frame(16)
    expect(from.getAttribute('data-value')).toBe('10')
    await env.clock.advance(700)
    await run2
    expect(from.getAttribute('data-value')).toBe('50')
  })

  it('uses the steps option for the number of stops', async () => {
    const el = counter()
    const run = flap(el, 100, { duration: 1, steps: 4 })
    const seen = new Set<string>()
    for (let i = 0; i < 80; i++) {
      await env.clock.frame(16)
      seen.add(el.getAttribute('data-value') ?? '')
    }
    await run
    expect([...seen].sort((a, b) => Number(a) - Number(b))).toEqual(['0', '25', '50', '75', '100'])
  })

  it('reads the start from the tiles after a text fallback: a plain number in the markup is the current value', async () => {
    const host = html('<span class="ctr">1,200</span>')
    const el = host.querySelector<HTMLElement>('.ctr')!
    const run = flap(el, 1300, { duration: 0.5 })
    await env.clock.frame(16)
    expect(Number(el.getAttribute('data-value'))).toBeGreaterThanOrEqual(1200)
    await env.clock.advance(700)
    await run
    expect(text(el)).toBe('1,300')
  })

  it('a second call cancels the first: it resolves false, and the final value is the second target', async () => {
    const el = counter()
    const first = flap(el, 500, { duration: 1 })
    await env.clock.advance(300)
    const second = flap(el, 100, { duration: 0.5 })
    expect(await first).toBe(false)
    await env.clock.advance(800)
    expect(await second).toBe(true)
    expect(el.getAttribute('data-value')).toBe('100')
    expect(text(el)).toBe('100')
  })

  it('an instant second call also supersedes a running count', async () => {
    const el = counter()
    const first = flap(el, 500, { duration: 1 })
    await env.clock.advance(200)
    expect(await flap(el, 7)).toBe(true)
    expect(await first).toBe(false)
    await env.clock.advance(1200) // the cancelled count must not paint over the cut
    expect(el.getAttribute('data-value')).toBe('7')
  })

  it('a counter that is cancelled mid-count is never empty: it shows a number between the start and the target', async () => {
    const el = counter()
    const run = flap(el, 500, { duration: 1 })
    await env.clock.advance(300)
    const shown = Number(el.getAttribute('data-value'))
    expect(shown).toBeGreaterThan(0)
    expect(shown).toBeLessThan(500)
    expect(text(el)).toBe(String(shown))
    void run
  })

  it('paints only when the shown value changes: a count to the value it already has paints once, on its first frame', async () => {
    const el = counter()
    await flap(el, 10)
    const sr = req(el.querySelector('.dp-sr'), 'the screen-reader copy')
    const set = vi.spyOn(sr, 'textContent', 'set')
    const run = flap(el, 10, { duration: 0.3 })
    await env.clock.advance(400)
    await run
    expect(set).toHaveBeenCalledTimes(1)
  })
})

describe('flap: the flick (row 3)', () => {
  it('flicks a tile that changed, at most once every 220 ms', async () => {
    env.clock.t = 1000 // a clock reading of 0 would look like "never flicked"
    const animate = vi.fn()
    Object.defineProperty(HTMLElement.prototype, 'animate', { value: animate, configurable: true, writable: true })
    try {
      const el = counter()
      await flap(el, 10) // first paint builds the tiles: nothing to flick
      expect(animate).not.toHaveBeenCalled()
      await flap(el, 11) // the ones digit changes
      expect(animate).toHaveBeenCalledTimes(1)
      await flap(el, 12) // 0 ms later: the same tile is rate-limited
      expect(animate).toHaveBeenCalledTimes(1)
      env.clock.t += 219
      await flap(el, 13) // still inside the 220 ms
      expect(animate).toHaveBeenCalledTimes(1)
      env.clock.t += 2
      await flap(el, 14)
      expect(animate).toHaveBeenCalledTimes(2)
      // What the flick is: a hard fold of the tile in two steps.
      expect(animate).toHaveBeenLastCalledWith([{ transform: 'perspective(3em) rotateX(-70deg)', filter: 'brightness(.9)' }, { transform: 'none', filter: 'none' }], { duration: 100, easing: 'steps(2, end)' })
    } finally {
      delete (HTMLElement.prototype as { animate?: unknown }).animate
    }
  })

  it('does not flick when cut is false', async () => {
    const animate = vi.fn()
    Object.defineProperty(HTMLElement.prototype, 'animate', { value: animate, configurable: true, writable: true })
    try {
      const el = counter()
      await flap(el, 10, { cut: false })
      await flap(el, 11, { cut: false })
      expect(text(el)).toBe('11')
      expect(animate).not.toHaveBeenCalled()
    } finally {
      delete (HTMLElement.prototype as { animate?: unknown }).animate
    }
  })
})

describe('flap: reduced motion (row 3)', () => {
  it('jumps to the final value at once, without a single frame', async () => {
    setReduced()
    const el = counter()
    expect(await flap(el, 1284, { duration: 2 })).toBe(true)
    expect(text(el)).toBe('1,284')
    expect(el.getAttribute('data-value')).toBe('1284')
    expect(env.clock.pending).toBe(0)
  })

  it('also ends a running count', async () => {
    const el = counter()
    const run = flap(el, 500, { duration: 1 })
    await env.clock.advance(200)
    setReduced()
    expect(await flap(el, 500, { duration: 1 })).toBe(true)
    expect(await run).toBe(false)
    expect(text(el)).toBe('500')
  })
})

describe('flap: frame by frame, the same as the approved source (row 3)', () => {
  const fixture = (attrs = '') => () => fragment(`<span class="ctr" ${attrs}></span>`)
  const counterOf = (root: HTMLElement) => root.querySelector<HTMLElement>('.ctr')!

  it('a count from zero with a duration', async () => {
    const t = await expectParity(fixture('data-pad="4"'), (api, root, log) => void api.flap(counterOf(root), 1284, { duration: 1.4 }).then((ok) => log('flap ' + ok)), {
      frames: 110,
      step: 16,
    })
    expect(t.log.filter((l) => !l.startsWith('animate'))).toEqual(['flap true'])
    expect(t.log.filter((l) => l.startsWith('animate')).length).toBeGreaterThan(3) // the tiles that changed fold, at most every 220 ms
  })

  it('a cut, a count from a start value, comma off, steps, and a string', async () => {
    await expectParity(
      fixture(),
      async (api, root, log) => {
        const el = counterOf(root)
        log('a ' + (await api.flap(el, 968, { pad: 4 })))
        log('b ' + (await api.flap(el, 12, { comma: false, cut: false })))
        void api.flap(el, 700, { from: 100, duration: 0.5, steps: 6 }).then((ok) => log('c ' + ok))
      },
      { frames: 50, step: 16 },
    )
    await expectParity(fixture(), (api, root, log) => void api.flap(counterOf(root), '14:02:11').then((ok) => log('clock ' + ok)), { frames: 2 })
  })

  it('a count cancelled by another count, and by a cut', async () => {
    await expectParity(
      fixture(),
      async (api, root, log, clock) => {
        const el = counterOf(root)
        void api.flap(el, 500, { duration: 1 }).then((ok) => log('first ' + ok))
        await clock.advance(300, 16)
        void api.flap(el, 100, { duration: 0.4 }).then((ok) => log('second ' + ok))
        await clock.advance(200, 16)
        void api.flap(el, 7).then((ok) => log('third ' + ok))
      },
      { frames: 60, step: 16 },
    )
  })

  it('reduced', async () => {
    await expectParity(fixture(), (api, root, log) => void api.flap(counterOf(root), 1284, { duration: 2 }).then((ok) => log('flap ' + ok)), { frames: 2, reduced: true })
  })
})
