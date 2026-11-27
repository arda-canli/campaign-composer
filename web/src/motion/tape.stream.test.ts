// The receipt tape in stream mode (FE2c row 2): the text is the server's `draft` events (always
// the whole value so far), and the tape prints it at its own pace without ever getting ahead of
// it or far behind it. The replay (tape.test.ts, compared frame by frame with the approved
// source) is untouched.
import { describe, expect, it } from 'vitest'
import { tapeStream, tearOff, type TapeStream, type TapeStreamOptions } from './tape'
import { claim } from './job'
import { html, useAnimationRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()
const anim = useAnimationRecorder()

const FRAME = 16
const PACE = 160
const LAG = 1500

interface Rig {
  tape: TapeStream
  /** Every `shown` text, in order, with the clock time. */
  seen: Array<{ t: number; text: string; printing: boolean }>
  tears: string[]
  dones: number[]
}

function rig(opts: Partial<TapeStreamOptions> = {}): Rig {
  const r: Rig = { tape: null as unknown as TapeStream, seen: [], tears: [], dones: [] }
  r.tape = tapeStream({
    pace: PACE,
    onShown: (text, info) => r.seen.push({ t: env.clock.t, text, printing: info.printing }),
    onTear: (torn) => r.tears.push(torn),
    onDone: () => r.dones.push(env.clock.t),
    ...opts,
  })
  return r
}

const lorem = (n: number, from = 0) => Array.from({ length: n }, (_, i) => String.fromCharCode(97 + ((from + i) % 26))).join('')

/**
 * Feeds `script` (cumulative texts at times) to the tape on the frame clock. Records, for each
 * character, when it arrived and when it was first shown; and checks at every frame that what is
 * shown is a prefix of what has arrived.
 */
async function play(tape: TapeStream, script: Array<{ at: number; text: string; final?: boolean }>, ms: number) {
  const arrival: number[] = []
  const shownAt: number[] = []
  const start = env.clock.t
  let fed = ''
  let perFrame = 0
  let prev = 0
  const queue = [...script].sort((a, b) => a.at - b.at)
  for (let t = 0; t <= ms; t += FRAME) {
    while (queue.length && queue[0]!.at <= t) {
      const ev = queue.shift()!
      fed = ev.text
      tape.update(ev.text, ev.final)
      for (let i = arrival.length; i < Array.from(ev.text).length; i++) arrival[i] = env.clock.t - start
    }
    await env.clock.frame(FRAME)
    const shown = tape.shown()
    // The invariant of the whole feature: never ahead of the server, and always a clean prefix of it.
    expect(fed.startsWith(shown), `at ${t} ms: "${shown}" is a prefix of "${fed}"`).toBe(true)
    const n = Array.from(shown).length
    for (let i = shownAt.length; i < n; i++) shownAt[i] = env.clock.t - start
    perFrame = Math.max(perFrame, n - prev)
    prev = n
  }
  const lag = arrival.map((a, i) => (shownAt[i] ?? Number.POSITIVE_INFINITY) - a)
  return { arrival, shownAt, lag, maxLag: Math.max(0, ...lag), perFrame, shown: tape.shown() }
}

describe('tape stream: printing a suffix at the tape pace (row 2)', () => {
  it('prints what arrives a few characters a frame, at the pace, as a clean prefix, and goes idle when it has caught up', async () => {
    const { tape, seen } = rig()
    tape.update('Selam {{first_name}}, sepetin seni bekliyor!')
    expect(tape.shown()).toBe('') // nothing is printed before a frame
    await env.clock.advance(100, FRAME)
    const n = tape.shown().length
    expect(n).toBeGreaterThan(8) // ~160 chars a second
    expect(n).toBeLessThan(20)
    expect('Selam {{first_name}}, sepetin seni bekliyor!'.startsWith(tape.shown())).toBe(true)
    await env.clock.drain(FRAME)
    expect(tape.shown()).toBe('Selam {{first_name}}, sepetin seni bekliyor!')
    expect(seen.at(-1)!.printing).toBe(false)
    expect(env.clock.pending).toBe(0) // idle: no frame is requested for a tape that has nothing to print
  })

  it('takes about length / pace seconds for text that arrived at once', async () => {
    const { tape } = rig({ pace: 100 })
    tape.update(lorem(100))
    await env.clock.advance(500, FRAME)
    expect(tape.shown().length).toBeGreaterThan(40)
    expect(tape.shown().length).toBeLessThan(60)
    await env.clock.advance(600, FRAME)
    expect(tape.shown()).toBe(lorem(100))
  })

  it('continues from where it is when the text grows, and wakes up again after it was idle', async () => {
    const { tape, seen } = rig()
    tape.update('abc')
    await env.clock.drain(FRAME)
    expect(env.clock.pending).toBe(0)
    tape.update('abcdef')
    expect(env.clock.pending).toBe(1)
    await env.clock.drain(FRAME)
    expect(tape.shown()).toBe('abcdef')
    // Each character was printed once: what is shown only ever grows.
    const lengths = seen.map((s) => s.text.length)
    expect(lengths).toEqual([...lengths].sort((a, b) => a - b))
    expect(new Set(lengths).size).toBe(lengths.length)
  })

  it('shows what is on the tape only when it changes', async () => {
    const { tape, seen } = rig()
    tape.update('abcdefgh')
    await env.clock.drain(FRAME)
    const texts = seen.map((s) => s.text)
    expect(new Set(texts).size).toBe(texts.length)
    texts.slice(1).forEach((t, i) => expect(t.length).toBeGreaterThan(texts[i]!.length))
  })

  it('never splits a character: an emoji is printed whole', async () => {
    const { tape, seen } = rig({ pace: 30 })
    const text = 'a😀b😀😀c'
    tape.update(text)
    await env.clock.drain(FRAME)
    expect(seen.length).toBeGreaterThan(3)
    for (const s of seen) {
      expect(text.startsWith(s.text)).toBe(true)
      expect(s.text).not.toMatch(/[\ud800-\udbff]$/) // no lone high surrogate at the end
    }
    expect(tape.shown()).toBe(text)
  })

  it('prints at the same speed whatever the frame rate: the pace is in time, not in frames', async () => {
    const printed: number[] = []
    for (const step of [7, 16, 33, 50]) {
      const { tape } = rig({ pace: 100, maxLag: 60_000 }) // no deadline in sight: only the pace
      tape.update(lorem(300))
      await env.clock.advance(1000, step)
      printed.push(tape.shown().length)
      tape.destroy()
    }
    for (const n of printed) expect(Math.abs(n - 100)).toBeLessThanOrEqual(8)
  })

  it('after it has been idle for a long time, the first frame starts the print: it is not a long frame', async () => {
    const { tape } = rig()
    tape.update('abc')
    await env.clock.drain(FRAME)
    await env.clock.advance(10_000, 1000) // nothing happens for ten seconds
    tape.update('abc' + lorem(400))
    await env.clock.frame(FRAME)
    expect(tape.shown().length).toBeGreaterThan(3)
    expect(tape.shown().length).toBeLessThan(15)
  })

  it('the same text again changes nothing', async () => {
    const { tape, seen, tears } = rig()
    tape.update('Selam')
    await env.clock.drain(FRAME)
    const n = seen.length
    tape.update('Selam')
    expect(env.clock.pending).toBe(0)
    expect(seen).toHaveLength(n)
    expect(tears).toEqual([])
  })

  it('text that is already there when the tape is opened can be shown at once, without printing', () => {
    const { tape, seen, tears } = rig()
    tape.update('Selam dünya', true, { instant: true })
    expect(tape.shown()).toBe('Selam dünya')
    expect(seen.at(-1)).toMatchObject({ text: 'Selam dünya', printing: false })
    expect(tears).toEqual([])
    expect(env.clock.pending).toBe(0)
  })
})

describe('tape stream: at most ~1.5 s behind the stream, never ahead of it (row 2)', () => {
  it('a stream faster than the pace: the worst lag over 1,500 characters is under the bound', async () => {
    const { tape } = rig()
    const script = Array.from({ length: 125 }, (_, i) => ({ at: i * FRAME, text: lorem((i + 1) * 12) }))
    const r = await play(tape, script, 6000)
    expect(r.shown).toBe(lorem(1500))
    // The pace alone would be 1500 / 160 = 9.4 s behind: it must have printed faster.
    expect(r.maxLag).toBeLessThanOrEqual(LAG + FRAME)
    expect(r.maxLag).toBeGreaterThan(1000) // and it did fall behind first: it is not simply instant
  })

  it('a burst that arrives at once is printed smoothly, finishing by the bound, not in one jump', async () => {
    const { tape } = rig()
    const r = await play(tape, [{ at: 0, text: lorem(400) }], 3000)
    expect(r.shown).toBe(lorem(400))
    expect(r.maxLag).toBeLessThanOrEqual(LAG + FRAME)
    expect(r.perFrame).toBeLessThanOrEqual(8) // 400 characters in 1.5 s is ~4 a frame
    expect(r.perFrame).toBeGreaterThan(PACE * (FRAME / 1000)) // faster than the pace, because the pace is too slow for the deadline
  })

  it('bursty and stalled: a burst, a long stall, a trickle, another stall and another burst', async () => {
    const { tape } = rig()
    let text = ''
    const script: Array<{ at: number; text: string }> = []
    const add = (at: number, n: number) => script.push({ at, text: (text += lorem(n, text.length)) })
    add(0, 300)
    // stall: the server says nothing for 2 s
    for (let i = 0; i < 12; i++) add(2200 + i * 64, 6)
    // stall again
    add(5000, 500)
    add(5016, 20)
    const r = await play(tape, script, 9000)
    expect(r.shown).toBe(text)
    expect(r.maxLag).toBeLessThanOrEqual(LAG + FRAME)
  })

  it('a slow stream is printed as it comes, with almost no lag', async () => {
    const { tape } = rig()
    const script = Array.from({ length: 40 }, (_, i) => ({ at: i * 100, text: lorem((i + 1) * 3) }))
    const r = await play(tape, script, 5000)
    expect(r.shown).toBe(lorem(120))
    expect(r.maxLag).toBeLessThan(200)
  })

  it('a frame that comes very late (a hidden tab) still meets the bound: what is overdue is shown then', async () => {
    const { tape } = rig()
    tape.update(lorem(900))
    await env.clock.frame(FRAME)
    // The tab was in the background for 4 s: one frame, 4 s later.
    await env.clock.frame(4000)
    expect(tape.shown()).toBe(lorem(900))
  })

  it('the lag bound and the pace can be set', async () => {
    const { tape } = rig({ pace: 50, maxLag: 500 })
    const r = await play(tape, [{ at: 0, text: lorem(200) }], 2000)
    expect(r.shown).toBe(lorem(200))
    expect(r.maxLag).toBeLessThanOrEqual(500 + FRAME)
  })
})

describe('tape stream: a repair restarts the field (row 2)', () => {
  it('a text that is not an extension tears the tape off and prints the new one from the start', async () => {
    const { tape, seen, tears } = rig()
    tape.update('Selam dünya, sepetin seni bekliyor')
    await env.clock.advance(100, FRAME)
    const printedBefore = tape.shown()
    expect(printedBefore.length).toBeGreaterThan(5)
    tape.update('Merhaba, sepetinde ürünler var')
    expect(tears).toEqual([printedBefore]) // what was on the paper, to tear off
    expect(tape.shown()).toBe('') // a fresh paper
    expect(seen.at(-1)).toMatchObject({ text: '', printing: true })
    await env.clock.drain(FRAME)
    expect(tape.shown()).toBe('Merhaba, sepetinde ürünler var')
    expect(tears).toHaveLength(1)
  })

  it('text that gets shorter is not an extension either', async () => {
    const { tape, tears } = rig()
    tape.update('Selam dünya')
    await env.clock.drain(FRAME)
    tape.update('Selam')
    expect(tears).toEqual(['Selam dünya'])
    expect(tape.shown()).toBe('')
    await env.clock.drain(FRAME)
    expect(tape.shown()).toBe('Selam')
  })

  it('a restart before anything was printed has nothing to tear off', () => {
    const { tape, tears } = rig()
    tape.update('Selam')
    tape.update('Merhaba')
    expect(tears).toEqual([])
    expect(tape.shown()).toBe('')
  })

  it('the new paper starts over at the pace: it is not rushed by the old one\'s deadlines', async () => {
    const { tape } = rig()
    tape.update(lorem(300))
    await env.clock.advance(400, FRAME)
    const at = env.clock.t
    const repaired = lorem(60, 7) // not an extension of the first text
    tape.update(repaired)
    let doneAt = -1
    for (let i = 0; i < 100 && doneAt < 0; i++) {
      await env.clock.frame(FRAME)
      if (tape.shown() === repaired) doneAt = env.clock.t
    }
    // 60 characters at 160 a second is about 375 ms.
    expect(doneAt - at).toBeGreaterThan(250)
    expect(doneAt - at).toBeLessThan(700)
  })

  it('keeps printing the new text as it grows after a restart', async () => {
    const { tape, tears } = rig()
    tape.update('first draft')
    await env.clock.advance(40, FRAME)
    tape.update('second')
    tape.update('second draft, longer')
    await env.clock.drain(FRAME)
    expect(tape.shown()).toBe('second draft, longer')
    expect(tears).toHaveLength(1)
  })

  it('under reduced motion a restart is just the new text, with no tear', async () => {
    const { tape, tears } = rig()
    tape.update('Selam dünya', false, { instant: true })
    setReduced()
    tape.update('Merhaba')
    expect(tape.shown()).toBe('Merhaba')
    expect(tears).toEqual([])
  })
})

describe('tape stream: final finishes the print within 300 ms (row 2)', () => {
  it('prints the rest within 300 ms of final, however much is waiting, and says it is done once', async () => {
    const { tape, dones, seen } = rig({ pace: 20, maxLag: 60_000 }) // a slow tape, so a lot is still waiting
    tape.update(lorem(500))
    await env.clock.advance(200, FRAME)
    expect(tape.shown().length).toBeLessThan(50)
    const finalAt = env.clock.t
    tape.update(lorem(500), true)
    await env.clock.advance(300 + FRAME, FRAME)
    expect(tape.shown()).toBe(lorem(500))
    expect(dones).toHaveLength(1)
    expect(dones[0]! - finalAt).toBeLessThanOrEqual(300 + FRAME)
    expect(seen.at(-1)!.printing).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('final with the last delta: the text and the flag can arrive together', async () => {
    const { tape, dones } = rig()
    tape.update('abc')
    const at = env.clock.t
    tape.update('abcdefghij'.repeat(30), true)
    await env.clock.advance(300 + FRAME, FRAME)
    expect(tape.shown()).toBe('abcdefghij'.repeat(30))
    expect(dones[0]! - at).toBeLessThanOrEqual(300 + FRAME)
  })

  it('final when everything is already printed is done at once', async () => {
    const { tape, dones } = rig()
    tape.update('Selam')
    await env.clock.drain(FRAME)
    expect(dones).toEqual([])
    tape.update('Selam', true)
    expect(dones).toHaveLength(1)
  })

  it('a print that was finishing is smooth, not a jump: it reaches the end at a steady speed', async () => {
    const { tape } = rig({ pace: 20, maxLag: 60_000 })
    tape.update(lorem(240))
    await env.clock.advance(100, FRAME)
    tape.update(lorem(240), true)
    let prev = tape.shown().length
    let biggest = 0
    for (let i = 0; i < 25; i++) {
      await env.clock.frame(FRAME)
      const n = tape.shown().length
      biggest = Math.max(biggest, n - prev)
      prev = n
    }
    expect(tape.shown()).toBe(lorem(240))
    expect(biggest).toBeLessThanOrEqual(18) // ~240 characters in 300 ms is ~13 a frame
  })

  it('more text after final starts a new print (a refinement writes the field again), and done is said again', async () => {
    const { tape, dones } = rig()
    tape.update('Selam', true)
    await env.clock.drain(FRAME)
    expect(dones).toHaveLength(1)
    tape.update('Selam dünya')
    await env.clock.drain(FRAME)
    expect(tape.shown()).toBe('Selam dünya')
    expect(dones).toHaveLength(1) // not final yet
    tape.update('Selam dünya', true)
    expect(dones).toHaveLength(2)
  })

  it('with nothing to print there is nothing to finish: an empty final text is done', () => {
    const { tape, dones } = rig()
    tape.update('', true)
    expect(dones).toHaveLength(1)
  })
})

describe('tape stream: reduced motion (row 2)', () => {
  it('shows the text as it arrives, without the print effect: no frame, no pace', () => {
    setReduced()
    const { tape, seen } = rig()
    tape.update('Selam')
    expect(tape.shown()).toBe('Selam')
    tape.update('Selam dünya, sepetin')
    expect(tape.shown()).toBe('Selam dünya, sepetin')
    expect(env.clock.pending).toBe(0)
    expect(seen.at(-1)).toMatchObject({ text: 'Selam dünya, sepetin', printing: false })
  })

  it('is done at final at once', () => {
    setReduced()
    const { tape, dones } = rig()
    tape.update('Selam', true)
    expect(dones).toHaveLength(1)
  })

  it('switching to reduced motion mid-print shows what is left at the next frame', async () => {
    const { tape } = rig({ pace: 20, maxLag: 60_000 })
    tape.update(lorem(300))
    await env.clock.advance(100, FRAME)
    expect(tape.shown().length).toBeLessThan(10)
    setReduced()
    await env.clock.frame(FRAME)
    expect(tape.shown()).toBe(lorem(300))
    expect(env.clock.pending).toBe(0)
  })
})

describe('tape stream: teardown (row 5)', () => {
  it('destroy cancels the frame: nothing is shown, torn or finished afterwards', async () => {
    const { tape, seen, tears, dones } = rig({ pace: 20, maxLag: 60_000 })
    tape.update(lorem(300))
    await env.clock.advance(100, FRAME)
    expect(env.clock.pending).toBe(1)
    tape.destroy()
    expect(env.clock.pending).toBe(0)
    const n = seen.length
    await env.clock.advance(2000, FRAME)
    tape.update('something else', true)
    tape.update(lorem(10, 3))
    await env.clock.advance(2000, FRAME)
    expect(seen).toHaveLength(n)
    expect(tears).toEqual([])
    expect(dones).toEqual([])
    expect(env.clock.pending).toBe(0)
  })
})

describe('tearOff: the torn strip drops away (row 2)', () => {
  const strip = () => html('<div class="app-tape__scrap"></div>').querySelector<HTMLElement>('.app-tape__scrap')!

  it('falls and fades in hard steps, and resolves true when it is gone', async () => {
    const el = strip()
    const done = tearOff(el)
    expect(anim.calls).toHaveLength(1)
    expect(anim.calls[0]!.el).toBe(el)
    expect(anim.calls[0]!.options).toMatchObject({ duration: 360, easing: 'steps(4, end)' })
    const frames = anim.calls[0]!.frames
    expect(frames[0]).toMatchObject({ opacity: 1 })
    expect(frames.at(-1)).toMatchObject({ opacity: 0 })
    let settled = false
    void done.then(() => (settled = true))
    await env.clock.advance(300, FRAME)
    expect(settled).toBe(false)
    await env.clock.advance(100, FRAME)
    expect(await done).toBe(true)
  })

  it('under reduced motion it is gone at once and nothing animates', async () => {
    setReduced()
    expect(await tearOff(strip())).toBe(true)
    expect(anim.calls).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
  })

  it('can be cancelled by taking its slot, and then resolves false', async () => {
    const el = strip()
    const done = tearOff(el)
    await env.clock.advance(100, FRAME)
    claim(el, 'tear')
    expect(await done).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('a missing element is not torn', async () => {
    expect(await tearOff(null)).toBe(false)
  })
})
