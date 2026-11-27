// The ticket conveyor in follow mode (FE2c row 3): the belt shows the count the live snapshots
// give, moving between them at the speed they implied, and never shows more than the latest
// real count. The replay (conveyor.test.ts, compared frame by frame with the approved source)
// is untouched.
import { describe, expect, it } from 'vitest'
import { conveyorFollow, type ConveyorFollower, type ConveyorFollowOptions, type ConveyorFollowState, type FollowEventName, type FollowTicketInfo } from './conveyor'
import { html, layout, req, useAnimationRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()
const anim = useAnimationRecorder()

const FRAME = 16
const MARKUP = (channel: string) => `<div class="dp-conveyor" data-channel="${channel}"><div class="dp-conveyor__track"></div></div>`

interface Rig {
  ctl: ConveyorFollower
  track: HTMLElement
  box: HTMLElement
  /** Every count the belt reported, with the real count at that moment. */
  ticks: Array<{ shown: number; real: number }>
  events: Array<{ name: FollowEventName; sent: number }>
  /** The real count the test last gave the belt. */
  real: { sent: number }
  nodes: () => HTMLButtonElement[]
  visible: () => HTMLButtonElement[]
  tickets: () => Array<{ from: number; to: number; state: string; seq: number }>
  jam: () => HTMLElement
  /** Tells the belt a new real state; remembers the real count. */
  say: (s: Partial<ConveyorFollowState> & { sent: number }) => void
}

function rig(opts: Partial<ConveyorFollowOptions> = {}, state: Partial<ConveyorFollowState> = {}, width = 600): Rig {
  const host = html(MARKUP(opts.channel ?? 'sms'))
  const track = layout(host.querySelector<HTMLElement>('.dp-conveyor__track')!, { clientWidth: width })
  const box = host.querySelector<HTMLElement>('.dp-conveyor')!
  const real = { sent: state.sent ?? 0 }
  const ticks: Rig['ticks'] = []
  const events: Rig['events'] = []
  const total = state.total ?? 1102
  const ctl = conveyorFollow(track, {
    onTick: (shown) => ticks.push({ shown, real: real.sent }),
    onEvent: (name, info) => events.push({ name, sent: info.sent }),
    ...opts,
  })
  ctl.update({ total, sent: real.sent, ...state }, { instant: true })
  const visible = () => [...track.querySelectorAll<HTMLButtonElement>('.dp-ticket')].filter((n) => n.style.visibility !== 'hidden')
  return {
    ctl,
    track,
    box,
    ticks,
    events,
    real,
    nodes: () => [...track.querySelectorAll<HTMLButtonElement>('.dp-ticket')],
    visible,
    tickets: () => visible().map((n) => ({ from: Number(n.dataset.from), to: Number(n.dataset.to), state: n.dataset.state!, seq: Number(n.dataset.seq) })),
    jam: () => req(track.querySelector<HTMLElement>('.dp-conveyor__jam'), 'the jam tag'),
    say: (s) => {
      real.sent = s.sent
      ctl.update({ total, ...s })
    },
  }
}

interface Snap {
  at: number
  sent: number
  total?: number
  paused?: boolean
}

/**
 * Feeds snapshots to the belt on the frame clock and checks, after every update and every
 * frame, the one rule of this component: what the belt shows is never more than the latest real
 * count (and neither is any ticket it draws that is not still being filled).
 */
async function run(r: Rig, script: readonly Snap[], ms: number, step = FRAME) {
  const queue = [...script].sort((a, b) => a.at - b.at)
  const start = env.clock.t
  const violations: string[] = []
  let worst = Number.NEGATIVE_INFINITY
  let frames = 0
  const check = (when: string) => {
    const shown = r.ctl.shown()
    worst = Math.max(worst, shown - r.real.sent)
    if (shown > r.real.sent) violations.push(`${when}: shown ${shown} vs real ${r.real.sent}`)
    for (const t of r.tickets()) {
      if (t.state !== 'held' && t.to > r.real.sent) violations.push(`${when}: ticket #${t.to} vs real ${r.real.sent}`)
    }
  }
  for (let t = 0; t <= ms; t += step) {
    while (queue.length && queue[0]!.at <= t) {
      const s = queue.shift()!
      r.say({ sent: s.sent, ...(s.total != null && { total: s.total }), ...(s.paused != null && { paused: s.paused }) })
      check(`after the update at ${s.at} ms`)
    }
    await env.clock.frame(step)
    frames++
    check(`at frame ${frames} (${env.clock.t - start} ms)`)
  }
  expect(violations, 'the belt never showed more than the real count').toEqual([])
  for (const k of r.ticks) expect(k.shown, 'every count the belt reported').toBeLessThanOrEqual(k.real)
  return { worst, frames }
}

/** n snapshots every `every` ms of a channel sending at `rate` a second. */
const steady = (n: number, every: number, rate = 100): Snap[] => Array.from({ length: n }, (_, i) => ({ at: (i + 1) * every, sent: Math.round(((i + 1) * every * rate) / 1000) }))

function mulberry(seed: number): () => number {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

describe('conveyor follow: never ahead of the real count, at every frame (row 3)', () => {
  it('steady snapshots every 250 ms at 100 a second', async () => {
    const r = rig()
    await run(r, steady(24, 250), 6500)
    expect(r.ctl.shown()).toBe(r.real.sent)
  })

  it('bursty: 600 messages land in one snapshot, then a trickle, then another burst', async () => {
    const r = rig({}, { total: 5000 })
    const script: Snap[] = [
      { at: 250, sent: 600 },
      { at: 500, sent: 610 },
      { at: 750, sent: 622 },
      { at: 1000, sent: 640 },
      { at: 1250, sent: 1900 },
      { at: 1500, sent: 1905 },
    ]
    await run(r, script, 6000)
    expect(r.ctl.shown()).toBe(1905)
  })

  it('stalled: the server goes quiet for seconds, and the belt waits where the last snapshot left it', async () => {
    const r = rig()
    const script: Snap[] = [...steady(8, 250), { at: 9000, sent: 300 }, { at: 9250, sent: 330 }, { at: 12_000, sent: 600 }]
    const { frames } = await run(r, script, 14_000)
    expect(frames).toBeGreaterThan(800)
    expect(r.ctl.shown()).toBe(600)
  })

  it('stalled: nothing moves while nothing is said', async () => {
    const r = rig()
    await run(r, [{ at: 250, sent: 100 }], 2000)
    expect(r.ctl.shown()).toBe(100)
    const before = r.ticks.length
    await run(r, [], 5000)
    expect(r.ticks).toHaveLength(before)
    expect(env.clock.pending).toBe(0) // and it asks for no frame at all
  })

  it('decreasing intervals: 2 s, 1 s, 500 ms, 250 ms and 125 ms between snapshots', async () => {
    const r = rig()
    let at = 0
    let sent = 0
    const script: Snap[] = []
    for (const gap of [2000, 1000, 500, 250, 125, 125, 125, 125]) {
      at += gap
      sent += Math.round((gap * 100) / 1000)
      script.push({ at, sent })
    }
    await run(r, script, at + 3000)
    expect(r.ctl.shown()).toBe(sent)
  })

  it('a count that goes down (a recount) takes the belt down with it at once', async () => {
    const r = rig()
    await run(r, [{ at: 100, sent: 400 }], 3000)
    expect(r.ctl.shown()).toBe(400)
    r.say({ sent: 350 })
    expect(r.ctl.shown()).toBe(350)
    await run(r, [], 500)
    expect(r.ctl.shown()).toBe(350)
  })

  it('cannot show more than the total, even if sent says so', async () => {
    const r = rig({}, { total: 100 })
    r.say({ sent: 500 })
    await env.clock.advance(5000, FRAME)
    expect(r.ctl.shown()).toBe(100)
  })

  it('100 random snapshot sequences with seeded timing, bursts, stalls and repeats', async () => {
    for (let seed = 1; seed <= 100; seed++) {
      const rnd = mulberry(seed)
      const r = rig({}, { total: 3000 })
      const script: Snap[] = []
      let at = 0
      let sent = 0
      for (let i = 0; i < 12; i++) {
        at += 40 + Math.floor(rnd() * 2400) // 40 ms .. 2.4 s
        const roll = rnd()
        sent += roll < 0.25 ? 0 : roll < 0.8 ? Math.floor(rnd() * 60) : Math.floor(rnd() * 400)
        sent = Math.min(sent, 3000)
        script.push({ at, sent })
      }
      await run(r, script, at + 2500, 33) // 30 frames a second
      expect(r.ctl.shown(), `seed ${seed} ends on the real count`).toBe(sent)
      r.ctl.destroy()
      document.body.innerHTML = ''
    }
  }, 30_000)
})

describe('conveyor follow: interpolation between snapshots (row 3)', () => {
  it('moves at the speed the last two snapshots implied: steady, no plateaus, a snapshot behind the real count', async () => {
    const r = rig()
    const per: number[] = []
    let prev = 0
    const queue = steady(16, 250)
    const start = env.clock.t
    for (let t = 0; t < 4200; t += FRAME) {
      while (queue.length && queue[0]!.at <= t) r.say({ sent: queue.shift()!.sent })
      await env.clock.frame(FRAME)
      const n = r.ctl.shown()
      if (env.clock.t - start > 1000 && env.clock.t - start < 3800) per.push(n - prev)
      prev = n
    }
    // 100 a second is 1.6 a frame; whole messages, so 1 or 2.
    expect(Math.min(...per)).toBeGreaterThanOrEqual(1)
    expect(Math.max(...per)).toBeLessThanOrEqual(3)
    const avg = per.reduce((a, b) => a + b, 0) / per.length
    expect(avg).toBeGreaterThan(1.3)
    expect(avg).toBeLessThan(1.9)
  })

  it('lags the real count by about one snapshot interval, and no more', async () => {
    const r = rig()
    const queue = steady(16, 250)
    const gaps: number[] = []
    const start = env.clock.t
    for (let t = 0; t < 4000; t += FRAME) {
      while (queue.length && queue[0]!.at <= t) r.say({ sent: queue.shift()!.sent })
      await env.clock.frame(FRAME)
      if (env.clock.t - start > 1000) gaps.push(r.real.sent - r.ctl.shown())
    }
    expect(Math.max(...gaps)).toBeLessThanOrEqual(25 + 5) // one interval of sending is 25
    expect(Math.min(...gaps)).toBeGreaterThanOrEqual(0)
  })

  it('reaches the real value: a jump is worked off within the catch-up time, then the belt rests', async () => {
    const r = rig()
    r.say({ sent: 500 })
    await env.clock.advance(1500 + FRAME, FRAME)
    expect(r.ctl.shown()).toBe(500)
    expect(env.clock.pending).toBe(0)
  })

  it('a belt that is behind catches up faster than the speed of the last interval, so it never falls far behind', async () => {
    const r = rig({}, { total: 5000 })
    // 20 messages in 1 s is a slow rate, then 2,000 more arrive at once.
    r.say({ sent: 0 })
    await env.clock.advance(1000, FRAME)
    r.say({ sent: 20 })
    await env.clock.advance(20, FRAME)
    r.say({ sent: 2020 })
    await env.clock.advance(1500 + FRAME, FRAME)
    expect(r.ctl.shown()).toBe(2020)
  })

  it('a longer catch-up time can be given', async () => {
    const r = rig({ catchUp: 4000 })
    r.say({ sent: 400 })
    await env.clock.advance(2000, FRAME)
    expect(r.ctl.shown()).toBeLessThan(400)
    expect(r.ctl.shown()).toBeGreaterThan(100)
    await env.clock.advance(2100, FRAME)
    expect(r.ctl.shown()).toBe(400)
  })

  it('the speed starts from the moment the belt was opened, not from when it was made', async () => {
    const r = rig()
    await env.clock.advance(10_000, 1000) // made, and ten seconds of nothing before the first state
    r.ctl.update({ total: 1102, sent: 100 }, { instant: true })
    r.real.sent = 100
    await env.clock.advance(250, FRAME)
    r.say({ sent: 125 }) // 25 more in 250 ms: 100 a second
    await env.clock.advance(250, FRAME)
    expect(r.ctl.shown()).toBeGreaterThanOrEqual(120) // it moved at 100 a second, not at the 10 s average
  })

  it('what it opens with is shown at once, not counted up from zero (a page opened mid-run)', () => {
    const r = rig({}, { total: 1102, sent: 640 })
    expect(r.ctl.shown()).toBe(640)
    expect(env.clock.pending).toBe(0)
    expect(r.visible().length).toBeGreaterThan(0)
  })

  it('reports each whole count as it shows it, in order, ending on the real one', async () => {
    const r = rig()
    r.say({ sent: 60 })
    await env.clock.drain(FRAME)
    const counts = r.ticks.map((t) => t.shown).slice(1) // the first is the opening state
    expect(counts.at(-1)).toBe(60)
    expect(counts).toEqual([...counts].sort((a, b) => a - b))
    expect(new Set(counts).size).toBe(counts.length)
  })

  it('a count that did not change asks for nothing', async () => {
    const r = rig()
    r.say({ sent: 50 })
    await env.clock.drain(FRAME)
    const n = r.ticks.length
    r.say({ sent: 50 })
    r.say({ sent: 50 })
    expect(env.clock.pending).toBe(0)
    expect(r.ticks).toHaveLength(n)
  })

  it('bad numbers are zero: NaN, negative and fractions are cleaned up like the replay does', () => {
    const r = rig({}, { total: 100 })
    r.ctl.update({ total: 100, sent: Number.NaN })
    expect(r.ctl.shown()).toBe(0)
    r.ctl.update({ total: 100, sent: -5 })
    expect(r.ctl.shown()).toBe(0)
    r.ctl.update({ total: 100, sent: 12.9 }, { instant: true })
    expect(r.ctl.shown()).toBe(12)
  })
})

describe('conveyor follow: the jam (row 3)', () => {
  it('paused turns the gate red, shows the jam tag with its text, and stops the belt where it is', async () => {
    const r = rig()
    r.say({ sent: 100 })
    await env.clock.advance(200, FRAME)
    r.say({ sent: 200 })
    await env.clock.advance(300, FRAME)
    r.say({ sent: 220, paused: true })
    r.ctl.update({ total: 1102, sent: 220, paused: true, pauseText: 'PAUSED · Retry-After 1s' })
    const at = r.ctl.shown()
    expect(r.box.hasAttribute('data-paused')).toBe(true)
    expect(r.jam().hidden).toBe(false)
    expect(r.jam().textContent).toBe('PAUSED · Retry-After 1s')
    expect(r.jam().getAttribute('role')).toBe('status')
    // The server may still count what was in flight when the 429 came; the belt does not move for it.
    r.real.sent = 260
    r.ctl.update({ total: 1102, sent: 260, paused: true, pauseText: 'PAUSED · Retry-After 1s' })
    await env.clock.advance(3000, FRAME)
    expect(r.ctl.shown()).toBe(at)
    expect(r.ctl.state()).toBe('paused')
    expect(env.clock.pending).toBe(0) // a stopped belt asks for no frame
  })

  it('has a default jam text', () => {
    const r = rig()
    r.say({ sent: 10, paused: true })
    expect(r.jam().textContent).toBe('PAUSED · Retry-After')
  })

  it('the jam slams on and the track shakes, as in the mock', () => {
    const r = rig()
    r.say({ sent: 10, paused: true })
    const els = anim.calls.map((c) => c.el)
    expect(els).toContain(r.jam())
    expect(els).toContain(r.track)
  })

  it('holds the ticket that is filling while the gate is red, and says so', async () => {
    const r = rig({}, { total: 1102, sent: 130, paused: true })
    // 130 messages is ten whole tickets (125) and a fifth of the eleventh: that one is held.
    const held = r.tickets().filter((t) => t.state === 'held')
    expect(held).toEqual([{ seq: 11, from: 126, to: 130, state: 'held' }])
    const node = req(r.nodes().find((n) => n.dataset.state === 'held'), 'the held ticket')
    expect(node.classList.contains('dp-ticket--held')).toBe(true)
    expect(node.querySelector('i')?.textContent).toBe('429 · hold')
    expect(node.getAttribute('aria-label')).toContain('held')
    // Whole tickets are not held; they were sent.
    expect(r.tickets().filter((t) => t.state === 'sent').length).toBeGreaterThan(3)
    // And when the jam is over the same ticket is a filling one again.
    r.say({ sent: 130, paused: false })
    expect(r.tickets().filter((t) => t.state === 'held')).toEqual([])
    expect(r.tickets().filter((t) => t.state === 'sending')).toEqual([{ seq: 11, from: 126, to: 130, state: 'sending' }])
  })

  it('resuming takes the red off, says RESUMED for 0.7 s and carries on to the latest real count', async () => {
    const r = rig()
    r.say({ sent: 100, paused: true })
    r.real.sent = 300
    r.ctl.update({ total: 1102, sent: 300, paused: true })
    await env.clock.advance(1000, FRAME)
    const frozen = r.ctl.shown()
    expect(frozen).toBeLessThan(300)
    r.say({ sent: 300, paused: false })
    expect(r.box.hasAttribute('data-paused')).toBe(false)
    expect(r.jam().textContent).toBe('RESUMED')
    expect(r.jam().classList.contains('is-resumed')).toBe(true)
    expect(r.jam().hidden).toBe(false)
    await env.clock.advance(500, FRAME)
    expect(r.jam().hidden).toBe(false)
    await env.clock.advance(300, FRAME)
    expect(r.jam().hidden).toBe(true)
    await env.clock.advance(1500, FRAME)
    expect(r.ctl.shown()).toBe(300)
    expect(r.events.map((e) => e.name)).toEqual(['pause', 'resume'])
  })

  it('the belt stays under the real count through a whole jam: pause, a late count, resume', async () => {
    const r = rig()
    const script: Snap[] = [
      ...steady(8, 250),
      { at: 2250, sent: 215, paused: true },
      { at: 2500, sent: 240, paused: true },
      { at: 4000, sent: 240, paused: true },
      { at: 4250, sent: 245, paused: false },
      { at: 4500, sent: 270, paused: false },
    ]
    await run(r, script, 8000)
    expect(r.ctl.shown()).toBe(270)
    expect(r.events.map((e) => e.name)).toEqual(['pause', 'resume'])
  })

  it('pause and resume are told once each, with the count at the time', async () => {
    const r = rig()
    r.say({ sent: 50 })
    await env.clock.drain(FRAME)
    r.say({ sent: 50, paused: true })
    r.say({ sent: 50, paused: true })
    r.say({ sent: 50, paused: false })
    expect(r.events).toEqual([
      { name: 'pause', sent: 50 },
      { name: 'resume', sent: 50 },
    ])
  })

  it('the pause text can change while it is paused', () => {
    const r = rig()
    r.ctl.update({ total: 1102, sent: 10, paused: true, pauseText: 'PAUSED · 1 s' })
    r.ctl.update({ total: 1102, sent: 10, paused: true, pauseText: 'PAUSED · 2 s' })
    expect(r.jam().textContent).toBe('PAUSED · 2 s')
  })

  it('under reduced motion the jam shows without the slam or the shake', () => {
    setReduced()
    const r = rig()
    r.say({ sent: 10, paused: true })
    expect(r.jam().hidden).toBe(false)
    expect(r.box.hasAttribute('data-paused')).toBe(true)
    expect(anim.calls).toHaveLength(0)
  })
})

describe('conveyor follow: done (row 3)', () => {
  it('finishes the belt at the real count at once, clears the jam and says done once', async () => {
    const r = rig({}, { total: 1102 })
    r.say({ sent: 600, paused: true })
    r.say({ sent: 1102, done: true })
    expect(r.ctl.shown()).toBe(1102)
    expect(r.ctl.state()).toBe('done')
    expect(r.box.hasAttribute('data-paused')).toBe(false)
    expect(r.jam().hidden).toBe(true)
    expect(r.events.map((e) => e.name)).toEqual(['pause', 'done'])
    r.say({ sent: 1102, done: true })
    expect(r.events.filter((e) => e.name === 'done')).toHaveLength(1)
    expect(env.clock.pending).toBe(0)
    // The last ticket is on the belt, with the last message number.
    const newest = Math.max(...r.tickets().map((t) => t.to))
    expect(newest).toBe(1102)
  })

  it('done while the RESUMED tag is still up takes it away', async () => {
    const r = rig()
    r.say({ sent: 100, paused: true })
    r.say({ sent: 100, paused: false })
    expect(r.jam().hidden).toBe(false)
    r.say({ sent: 100, done: true })
    expect(r.jam().hidden).toBe(true)
    expect(env.clock.pending).toBe(0)
  })

  it('done does not claim more than was sent: a run that ends short shows what was sent', () => {
    const r = rig({}, { total: 1102 })
    r.say({ sent: 700, done: true })
    expect(r.ctl.shown()).toBe(700)
    expect(r.ctl.shown()).toBeLessThanOrEqual(r.real.sent)
  })

  it('a belt that was running jumps to the real count when done, not past it', async () => {
    const r = rig()
    r.say({ sent: 200 })
    await env.clock.advance(100, FRAME)
    expect(r.ctl.shown()).toBeLessThan(200)
    r.say({ sent: 200, done: true })
    expect(r.ctl.shown()).toBe(200)
  })

  it('done going back to false starts it again (a screen that is reused for another campaign)', async () => {
    const r = rig()
    r.say({ sent: 1102, done: true })
    r.ctl.update({ total: 500, sent: 0 }, { instant: true })
    expect(r.ctl.state()).not.toBe('done')
    r.say({ sent: 100 })
    await env.clock.advance(1600, FRAME)
    expect(r.ctl.shown()).toBe(100)
  })
})

describe('conveyor follow: the tickets (row 3)', () => {
  it('the pool of tickets is bounded at 64, however wide the belt and however many messages', async () => {
    const r = rig({}, { total: 1_000_000 }, 20_000)
    r.say({ sent: 400_000 })
    await env.clock.advance(2000, FRAME)
    expect(r.nodes().length).toBeLessThanOrEqual(64)
    const n = r.nodes().length
    r.say({ sent: 800_000 })
    await env.clock.advance(2000, FRAME)
    expect(r.nodes()).toHaveLength(n) // the same buttons are recycled, none are added
  })

  it('draws about width / pitch + 3 tickets, as the replay does', () => {
    const r = rig({}, { total: 1102, sent: 800 }, 600)
    expect(r.nodes()).toHaveLength(Math.ceil(600 / 92) + 3)
  })

  it('tickets are numbered by the messages they stand for, newest first on the left, each with its range', () => {
    const r = rig({}, { total: 1102, sent: 100 })
    const t = r.tickets().filter((x) => x.state === 'sent').sort((a, b) => b.seq - a.seq)
    expect(t.length).toBeGreaterThan(3)
    // 12.5 messages a ticket: ticket 8 stands for 88 .. 100.
    expect(t[0]).toMatchObject({ seq: 8, from: 88, to: 100 })
    expect(t[1]).toMatchObject({ seq: 7, from: 76, to: 87 })
    // The ranges tile the messages with no gap and no overlap.
    for (let i = 1; i < t.length; i++) expect(t[i - 1]!.from).toBe(t[i]!.to + 1)
    const first = req(r.nodes().find((n) => n.dataset.seq === '8'))
    expect(first.querySelector('b')?.textContent).toBe('#0100')
    expect(first.querySelector('i')?.textContent).toBe('sms')
  })

  it('a ticket that is still filling is numbered by what has been sent so far, not by where it will end', async () => {
    const r = rig({}, { total: 1102 })
    r.say({ sent: 60 })
    await env.clock.advance(1500 + FRAME, FRAME)
    r.say({ sent: 66 })
    await env.clock.advance(150, FRAME)
    const filling = r.tickets().filter((t) => t.state === 'sending')
    for (const t of filling) {
      expect(t.to).toBeLessThanOrEqual(r.ctl.shown())
      expect(t.to).toBeLessThanOrEqual(66)
    }
  })

  it('clicking a ticket reports its number range and state, and makes the tickets focusable', () => {
    const r = rig({}, { total: 1102, sent: 100 })
    expect(r.nodes().every((n) => n.tabIndex === -1)).toBe(true)
    const clicked: Array<{ info: FollowTicketInfo; type: string }> = []
    r.ctl.onTicketClick((info, e) => clicked.push({ info, type: e.type }))
    expect(r.nodes().every((n) => n.tabIndex === 0)).toBe(true)
    const node = req(r.nodes().find((n) => n.dataset.seq === '8'))
    req(node.querySelector('b'), 'the ticket number').dispatchEvent(new MouseEvent('click', { bubbles: true }))
    expect(clicked).toHaveLength(1)
    expect(clicked[0]!.info).toMatchObject({ seq: 8, from: 88, to: 100, id: '#0100', channel: 'sms', state: 'sent' })
    expect(clicked[0]!.info.el).toBe(node)
    expect(node.getAttribute('aria-label')).toContain('#0088')
    expect(node.getAttribute('aria-label')).toContain('#0100')
    expect(node.getAttribute('aria-label')).toContain('inspector')
    expect(r.track.querySelector('.dp-conveyor__belt')?.getAttribute('role')).toBe('group')
  })

  it('a held ticket reports the held state', () => {
    const r = rig({}, { total: 1102, sent: 130, paused: true })
    r.ctl.onTicketClick(() => {})
    const held = r.nodes().find((n) => n.dataset.state === 'held')
    if (held) {
      const got: FollowTicketInfo[] = []
      r.ctl.onTicketClick((info) => got.push(info))
      held.click()
      expect(got[0]!.state).toBe('held')
    }
  })

  it('belongs to the channel: SMS or email colour and name', () => {
    const r = rig({ channel: 'email' }, { total: 968, sent: 200 })
    expect(r.nodes().every((n) => n.classList.contains('dp-ticket--email'))).toBe(true)
    expect(req(r.visible()[0], 'a ticket').querySelector('i')?.textContent).toBe('email')
  })

  it('has the rate gate at the mouth of the track, labelled with the paced rate', () => {
    const r = rig({ ratePerSec: 90 })
    expect(r.track.querySelector('.dp-conveyor__gate')?.textContent).toBe('90/s')
  })

  it('with no messages yet (not materialised) the belt is empty and quiet', () => {
    const r = rig({}, { total: 0, sent: 0 })
    expect(r.visible()).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
  })
})

describe('conveyor follow: reduced motion (row 3)', () => {
  it('shows the real count as it arrives, with no interpolation and no frame', async () => {
    setReduced()
    const r = rig()
    r.say({ sent: 300 })
    expect(r.ctl.shown()).toBe(300)
    r.say({ sent: 340 })
    expect(r.ctl.shown()).toBe(340)
    expect(env.clock.pending).toBe(0)
    expect(r.ticks.at(-1)).toEqual({ shown: 340, real: 340 })
  })
})

describe('conveyor follow: teardown (row 5)', () => {
  it('destroy cancels the frame; a late update does nothing and reports nothing', async () => {
    const r = rig()
    r.say({ sent: 500 })
    await env.clock.advance(100, FRAME)
    expect(env.clock.pending).toBe(1)
    r.ctl.destroy()
    expect(env.clock.pending).toBe(0)
    expect(r.ctl.state()).toBe('destroyed')
    const ticks = r.ticks.length
    const events = r.events.length
    r.ctl.update({ total: 1102, sent: 900, paused: true })
    r.ctl.update({ total: 1102, sent: 1102, done: true })
    await env.clock.advance(3000, FRAME)
    expect(r.ticks).toHaveLength(ticks)
    expect(r.events).toHaveLength(events)
    expect(env.clock.pending).toBe(0)
  })

  it('destroy removes the belt and the click handling', () => {
    const r = rig({}, { total: 1102, sent: 100 })
    const clicked: unknown[] = []
    r.ctl.onTicketClick((info) => clicked.push(info))
    const node = req(r.nodes()[0], 'a ticket')
    r.ctl.destroy()
    expect(r.track.querySelector('.dp-conveyor__belt')).toBeNull()
    node.click()
    expect(clicked).toHaveLength(0)
  })

  it('destroying during a jam leaves nothing waiting', async () => {
    const r = rig()
    r.say({ sent: 100 })
    await env.clock.drain(FRAME) // the belt has caught up: nothing is waiting
    r.say({ sent: 100, paused: true })
    r.say({ sent: 100, paused: false }) // only the RESUMED tag is waiting for its 0.7 s
    expect(env.clock.pending).toBe(1)
    r.ctl.destroy()
    expect(env.clock.pending).toBe(0)
  })
})
