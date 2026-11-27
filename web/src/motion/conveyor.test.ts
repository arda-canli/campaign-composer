import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  conveyor,
  conveyorTimeline,
  type ConveyorController,
  type ConveyorEventInfo,
  type ConveyorEventName,
  type ConveyorOptions,
  type ConveyorTickInfo,
  type TicketInfo,
} from './conveyor'
import { expectParity } from '@/test/motionParity'
import { fragment, html, layout, req } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

interface Tick extends ConveyorTickInfo {
  sent: number
}
interface Fired extends ConveyorEventInfo {
  name: ConveyorEventName
}

const MARKUP = (channel: string) => `<div class="dp-conveyor" data-channel="${channel}"><div class="dp-conveyor__track"></div></div>`

function rig(opts: Partial<ConveyorOptions> = {}, width = 600) {
  const host = html(MARKUP(opts.channel ?? 'sms'))
  const track = layout(host.querySelector<HTMLElement>('.dp-conveyor__track')!, { clientWidth: width })
  const ticks: Tick[] = []
  const events: Fired[] = []
  const ctl: ConveyorController = conveyor(track, {
    total: 1102,
    onTick: (sent, info) => ticks.push({ sent, ...info }),
    onEvent: (name, info) => events.push({ name, ...info }),
    ...opts,
  })
  const box = host.querySelector<HTMLElement>('.dp-conveyor')!
  return {
    ctl,
    track,
    box,
    ticks,
    events,
    belt: () => req(track.querySelector<HTMLElement>('.dp-conveyor__belt'), 'the belt'),
    nodes: () => [...track.querySelectorAll<HTMLButtonElement>('.dp-ticket')],
    shown: () => [...track.querySelectorAll<HTMLButtonElement>('.dp-ticket')].filter((n) => n.style.visibility !== 'hidden'),
    jam: () => req(track.querySelector<HTMLElement>('.dp-conveyor__jam'), 'the jam tag'),
  }
}

/** The jam of the gallery: 5 s in, a 1 s Retry-After. */
const JAM = { total: 1102, ratePerSec: 100, pauseAt: 5, pauseFor: 1 }

describe('conveyorTimeline: the sentAt and pausedAt math (row 8)', () => {
  const tl = conveyorTimeline({ total: 1102, rate: 100, pauseAt: 5, pauseFor: 1 })

  it('with a jam, the run is the send time plus the wait: 11.02 s + 1 s = 12.02 s', () => {
    expect(tl.sendSecs).toBeCloseTo(11.02, 10)
    expect(tl.hasJam).toBe(true)
    expect(tl.duration).toBeCloseTo(12.02, 10)
  })

  it('sends at the rate before the jam, holds the count through it, and resumes where it stopped', () => {
    expect(tl.sentAt(0)).toBe(0)
    expect(tl.sentAt(4)).toBe(400)
    expect(tl.sentAt(5)).toBe(500)
    expect(tl.sentAt(5.5)).toBe(500)
    expect(tl.sentAt(5.999)).toBe(500)
    expect(tl.sentAt(6)).toBe(500)
    expect(tl.sentAt(7)).toBe(600)
    expect(tl.sentAt(12.02)).toBeCloseTo(1102, 6)
    expect(tl.sentAt(60)).toBe(1102) // never more than the total
    expect(tl.sentAt(-3)).toBe(0)
  })

  it('is paused from pauseAt up to, not including, pauseAt + pauseFor', () => {
    expect([4.99, 5, 5.5, 5.99, 6, 6.01].map(tl.pausedAt)).toEqual([false, true, true, true, false, false])
  })

  it.each([
    ['no pauseAt', { pauseAt: null, pauseFor: 1 }],
    ['pauseFor 0', { pauseAt: 5, pauseFor: 0 }],
    ['a jam after the end (pauseAt at the send time)', { pauseAt: 11.02, pauseFor: 1 }],
    ['a jam far after the end', { pauseAt: 99, pauseFor: 1 }],
  ])('has no jam with %s: the duration is the send time and nothing is ever paused', (_name, jam) => {
    const t = conveyorTimeline({ total: 1102, rate: 100, ...jam })
    expect(t.hasJam).toBe(false)
    expect(t.duration).toBeCloseTo(11.02, 10)
    expect(t.pausedAt(5.5)).toBe(false)
    expect(t.sentAt(5.5)).toBe(550)
  })

  it('a jam at 0 holds the start', () => {
    const t = conveyorTimeline({ total: 100, rate: 100, pauseAt: 0, pauseFor: 2 })
    expect(t.pausedAt(1)).toBe(true)
    expect(t.sentAt(1)).toBe(0)
    expect(t.sentAt(2)).toBe(0)
    expect(t.sentAt(2.5)).toBe(50)
    expect(t.duration).toBe(3)
  })
})

describe('conveyor: running with a jam (row 8)', () => {
  it('fires start, pause, resume and done, in that order, at 0, 5, 6 and 12.02 s', async () => {
    const { ctl, events } = rig(JAM)
    const t0 = env.clock.t
    const run = ctl.run()
    await env.clock.drain(20)
    expect(await run).toBe(true)
    expect(events.map((e) => e.name)).toEqual(['start', 'pause', 'resume', 'done'])
    expect(events[0]).toMatchObject({ t: 0, sent: 0 })
    expect(events[1]).toMatchObject({ t: 5, sent: 500 })
    expect(events[2]).toMatchObject({ t: 6, sent: 500 })
    expect(events[3]!.t).toBeCloseTo(12.02, 10)
    expect(events[3]!.sent).toBe(1102)
    const took = env.clock.t - t0
    // The first frame sets the origin, so done lands on the first frame at or after 12.02 s of frames.
    expect(took).toBeGreaterThanOrEqual(12020)
    expect(took).toBeLessThan(12020 + 100)
    expect(ctl.state()).toBe('done')
    expect(ctl.sent()).toBe(1102)
  })

  it('counts at 100 a second, stands still through the jam, and ends on the total', async () => {
    const { ctl, ticks } = rig(JAM)
    ticks.length = 0
    void ctl.run()
    await env.clock.drain(20)
    const at = (t: number) => ticks.find((k) => k.t === t)
    expect(ticks[0]).toMatchObject({ sent: 0, t: 0, paused: false })
    expect(at(1)!.sent).toBe(100)
    expect(at(4)!.sent).toBe(400)
    expect(at(5)).toMatchObject({ sent: 500, paused: true })
    expect(ticks.filter((k) => k.t > 5 && k.t < 6)).toEqual([]) // the count does not move in the jam
    expect(at(6.5)!.sent).toBe(550)
    expect(ticks.at(-1)!.sent).toBe(1102)
    expect(ticks.at(-1)!.total).toBe(1102)
    const sent = ticks.map((k) => k.sent)
    expect(sent).toEqual([...sent].sort((a, b) => a - b))
    expect(ticks.filter((k) => k.paused)).toHaveLength(1)
  })

  it('shows the jam: data-paused on the conveyor, the tag text, then RESUMED for 0.7 s', async () => {
    const { ctl, box, jam } = rig(JAM)
    void ctl.run()
    await env.clock.advance(4000, 20)
    expect(box.hasAttribute('data-paused')).toBe(false)
    expect(jam().hidden).toBe(true)
    await env.clock.advance(1500, 20) // 5.5 s
    expect(box.hasAttribute('data-paused')).toBe(true)
    expect(jam().hidden).toBe(false)
    expect(jam().textContent).toBe('PAUSED · Retry-After 1s')
    expect(jam().getAttribute('role')).toBe('status')
    await env.clock.advance(700, 20) // 6.2 s
    expect(box.hasAttribute('data-paused')).toBe(false)
    expect(jam().hidden).toBe(false)
    expect(jam().textContent).toBe('RESUMED')
    expect(jam().classList.contains('is-resumed')).toBe(true)
    await env.clock.advance(700, 20) // 6.9 s
    expect(jam().hidden).toBe(true)
  })

  it('takes the jam and resume texts from the options', async () => {
    const { ctl, jam } = rig({ ...JAM, jamText: 'HELD', resumeText: 'GO' })
    void ctl.run()
    await env.clock.advance(5500, 20)
    expect(jam().textContent).toBe('HELD')
    await env.clock.advance(700, 20)
    expect(jam().textContent).toBe('GO')
  })

  it('holds the newest ticket back during the jam as "429 · hold"', async () => {
    // A jam at 5.3 s stops the belt between two tickets; at 5 s it would stop exactly on one, with none held in view.
    const { ctl, shown } = rig({ ...JAM, pauseAt: 5.3 })
    void ctl.run()
    await env.clock.advance(5800, 20)
    expect(shown().some((n) => n.classList.contains('dp-ticket--held') && n.textContent!.includes('429 · hold'))).toBe(true)
    await env.clock.advance(1000, 20)
    expect(shown().some((n) => n.classList.contains('dp-ticket--held'))).toBe(false)
  })

  it('draws a gate that names the rate', () => {
    const { track } = rig({ ...JAM, ratePerSec: 1200 })
    const gate = req(track.querySelector('.dp-conveyor__gate'), 'the gate')
    expect(gate.textContent).toBe('1,200/s')
    expect(gate.getAttribute('aria-hidden')).toBe('true')
  })

  it('a run needs no jam', async () => {
    const { ctl, events } = rig({ total: 300, ratePerSec: 100 })
    const run = ctl.run()
    await env.clock.drain(20)
    expect(await run).toBe(true)
    expect(events.map((e) => e.name)).toEqual(['start', 'done'])
    expect(events[1]!.t).toBeCloseTo(3, 10)
  })

  it('speed plays it faster: speed 2 ends in half the time', async () => {
    const { ctl, events } = rig({ total: 400, ratePerSec: 100, speed: 2 })
    const t0 = env.clock.t
    void ctl.run()
    await env.clock.drain(20)
    expect(events.at(-1)?.name).toBe('done')
    expect(env.clock.t - t0).toBeLessThan(2100)
    expect(env.clock.t - t0).toBeGreaterThanOrEqual(2000)
  })

  it('run() again restarts from zero; the first run resolves false', async () => {
    const { ctl, events } = rig({ total: 1000, ratePerSec: 100 })
    const first = ctl.run()
    await env.clock.advance(2000, 20)
    const second = ctl.run()
    expect(await first).toBe(false)
    expect(ctl.sent()).toBe(0)
    await env.clock.drain(20)
    expect(await second).toBe(true)
    expect(events.map((e) => e.name)).toEqual(['start', 'start', 'done'])
  })
})

describe('conveyor: finish, stop and state (row 8)', () => {
  it('starts idle showing the finished run, and tells onTick the total once at construction', () => {
    const { ctl, ticks } = rig(JAM)
    expect(ctl.state()).toBe('idle')
    expect(ctl.sent()).toBe(1102)
    expect(ticks).toHaveLength(1)
    expect(ticks[0]).toMatchObject({ sent: 1102, paused: false, total: 1102 })
    expect(ticks[0]!.t).toBeCloseTo(12.02, 10)
  })

  it('initial "empty" shows nothing and counts 0', () => {
    const { ctl, ticks, shown } = rig({ ...JAM, initial: 'empty' })
    expect(ctl.sent()).toBe(0)
    expect(ticks[0]).toMatchObject({ sent: 0, paused: false })
    expect(shown()).toHaveLength(0)
  })

  it('finish() jumps to the end: all sent, onTick(total), a done event, and the pending run() resolves true', async () => {
    const { ctl, ticks, events } = rig(JAM)
    const run = ctl.run()
    await env.clock.advance(2000, 20)
    ticks.length = 0
    expect(ctl.finish()).toBe(ctl)
    expect(await run).toBe(true)
    expect(ctl.state()).toBe('done')
    expect(ctl.sent()).toBe(1102)
    expect(ticks.at(-1)).toMatchObject({ sent: 1102, total: 1102 })
    expect(events.map((e) => e.name)).toEqual(['start', 'done'])
    expect(events.at(-1)).toMatchObject({ t: expect.closeTo(12.02, 10), sent: 1102 })
    expect(env.clock.pending).toBe(0)
  })

  it('finish() in the middle of the jam clears the jam and does not announce a resume', async () => {
    const { ctl, events, box } = rig(JAM)
    void ctl.run()
    await env.clock.advance(5500, 20)
    expect(box.hasAttribute('data-paused')).toBe(true)
    ctl.finish()
    expect(box.hasAttribute('data-paused')).toBe(false)
    expect(events.map((e) => e.name)).toEqual(['start', 'pause', 'done'])
  })

  it('finish() when idle only shows the end', () => {
    const { ctl, events } = rig({ ...JAM, initial: 'empty' })
    ctl.finish()
    expect(ctl.sent()).toBe(1102)
    expect(events).toEqual([]) // it was not running, so there is no "done"
  })

  it('stop() halts where it is: run() resolves false, state is stopped, and no more frames come', async () => {
    const { ctl, ticks } = rig(JAM)
    const run = ctl.run()
    await env.clock.advance(2000, 20)
    expect(ctl.stop()).toBe(ctl)
    expect(await run).toBe(false)
    expect(ctl.state()).toBe('stopped')
    expect(ctl.sent()).toBeGreaterThanOrEqual(190)
    expect(ctl.sent()).toBeLessThanOrEqual(200)
    expect(env.clock.pending).toBe(0)
    const n = ticks.length
    await env.clock.advance(1000, 20)
    expect(ticks).toHaveLength(n)
  })

  it('reduced motion: run() finishes at once, with only the done event', async () => {
    setReduced()
    const { ctl, events, ticks } = rig(JAM)
    ticks.length = 0
    expect(await ctl.run()).toBe(true)
    expect(ctl.state()).toBe('done')
    expect(events.map((e) => e.name)).toEqual(['done'])
    expect(ctl.sent()).toBe(1102)
    expect(env.clock.pending).toBe(0)
  })
})

describe('conveyor: the ticket pool (row 8)', () => {
  it.each([
    [1102, 600, 92, 10], // ceil(600 / 92) + 3
    [1102, 1200, 92, 17],
    [50, 300, 40, 11],
  ])('total %s on a %spx track with pitch %s uses %s ticket nodes', async (total, width, pitch, want) => {
    const { ctl, nodes } = rig({ total, pitch, ratePerSec: 100 }, width)
    expect(nodes()).toHaveLength(want)
    void ctl.run()
    await env.clock.advance(3000, 20)
    expect(nodes()).toHaveLength(want) // recycled, never added to
    ctl.finish()
    expect(nodes()).toHaveLength(want)
  })

  it.each([1_000, 100_000, 50_000_000])('never has more than 64 nodes, whatever the total (%s)', async (total) => {
    const { ctl, nodes } = rig({ total, pitch: 10, ratePerSec: 5000 }, 4000)
    expect(nodes().length).toBeLessThanOrEqual(64)
    void ctl.run()
    for (let i = 0; i < 60; i++) {
      await env.clock.frame(20)
      expect(nodes().length).toBeLessThanOrEqual(64)
    }
    ctl.finish()
    expect(nodes().length).toBeLessThanOrEqual(64)
    expect(nodes()).toHaveLength(64)
  })

  it('hides the nodes it is not using', () => {
    const { nodes, shown } = rig({ total: 20, ratePerSec: 100 }) // 20 messages: 2 drawn tickets (8 a second at 100/s)
    expect(shown().length).toBeLessThan(nodes().length)
    expect(shown().length).toBeGreaterThan(0)
  })

  it('draws tickets as buttons that name the message and the channel, with a retry tint and label for the retried ones', () => {
    const { shown } = rig({ ...JAM, retryTickets: [88, { seq: 87, label: '429 ↻ 2/5' }] })
    const byId = new Map(shown().map((n) => [n.firstChild!.textContent, n]))
    const t = (id: string) => req(byId.get(id), 'ticket ' + id)
    expect(t('#1102').lastChild!.textContent).toBe('sms')
    expect(t('#1100').className).toBe('dp-ticket dp-ticket--sms dp-ticket--retry')
    expect(t('#1100').lastChild!.textContent).toBe('503 ↻ retry')
    expect(t('#1088').lastChild!.textContent).toBe('429 ↻ 2/5') // 87 x 12.5 = 1087.5 rounds to 1088
    expect(t('#1102').tagName).toBe('BUTTON')
    expect(t('#1102').getAttribute('type')).toBe('button')
  })

  it('takes the channel from the options, or the conveyor\'s data-channel, or sms', () => {
    expect(req(rig({ total: 100, channel: 'email' }).shown()[0], 'a ticket').className).toContain('dp-ticket--email')
    const host = html(MARKUP('email'))
    const track = layout(host.querySelector<HTMLElement>('.dp-conveyor__track')!, { clientWidth: 400 })
    conveyor(track, { total: 100 })
    expect(req(track.querySelector('.dp-ticket'), 'a ticket').className).toContain('dp-ticket--email')
    const bare = html('<div class="dp-conveyor__track"></div>')
    const t2 = layout(bare.querySelector<HTMLElement>('.dp-conveyor__track')!, { clientWidth: 400 })
    conveyor(t2, { total: 100 })
    expect(req(t2.querySelector('.dp-ticket'), 'a ticket').className).toContain('dp-ticket--sms')
  })
})

describe('conveyor: clicking a ticket (row 8)', () => {
  it('onTicketClick makes the belt a group of focusable buttons and passes {seq, index, id, channel, retry, held, el}', () => {
    const { ctl, belt, shown } = rig({ ...JAM, retryTickets: [88] })
    const seen: Array<[TicketInfo, Event]> = []
    expect(belt().getAttribute('aria-hidden')).toBe('true') // decorative until it is clickable
    shown().forEach((n) => expect(n.tabIndex).toBe(-1))
    expect(ctl.onTicketClick((info, e) => seen.push([info, e]))).toBe(ctl)
    expect(belt().hasAttribute('aria-hidden')).toBe(false)
    expect(belt().getAttribute('role')).toBe('group')
    expect(belt().getAttribute('aria-label')).toBe('sms sends, newest on the left')
    shown().forEach((n) => expect(n.tabIndex).toBe(0))

    const retried = req(shown().find((n) => n.firstChild!.textContent === '#1100'), 'ticket #1100')
    expect(retried.getAttribute('aria-label')).toBe('Message #1100, sms, retried. Open in the inspector')
    retried.click()
    expect(seen).toHaveLength(1)
    expect(seen[0]![1].type).toBe('click')
    expect(seen[0]![0]).toEqual({ seq: 88, index: 1100, id: '#1100', channel: 'sms', retry: true, held: false, el: retried })

    const last = req(shown().find((n) => n.firstChild!.textContent === '#1102'), 'ticket #1102')
    last.click()
    expect(seen[1]![0]).toMatchObject({ seq: 89, index: 1102, id: '#1102', retry: false }) // 89 x 12.5 is past the total: clamped
  })

  it('tickets drawn after onTicketClick are focusable too, and clicks on the belt that miss a ticket do nothing', async () => {
    const { ctl, belt, shown } = rig({ ...JAM, initial: 'empty' })
    const handler = vi.fn()
    ctl.onTicketClick(handler)
    void ctl.run()
    await env.clock.advance(1000, 20)
    expect(shown().length).toBeGreaterThan(0)
    shown().forEach((n) => expect(n.tabIndex).toBe(0))
    belt().click()
    expect(handler).not.toHaveBeenCalled()
    req(shown()[0], 'a ticket').click()
    expect(handler).toHaveBeenCalledTimes(1)
  })

  it('reports a ticket held by the jam as held', async () => {
    const { ctl, shown } = rig({ ...JAM, pauseAt: 5.3 })
    const seen: TicketInfo[] = []
    ctl.onTicketClick((i) => seen.push(i))
    void ctl.run()
    await env.clock.advance(5800, 20)
    req(shown().find((n) => n.classList.contains('dp-ticket--held')), 'the held ticket').click()
    expect(seen[0]).toMatchObject({ held: true })
  })

  it('every handler hears the click', () => {
    const { ctl, shown } = rig(JAM)
    const a = vi.fn()
    const b = vi.fn()
    ctl.onTicketClick(a).onTicketClick(b)
    req(shown()[0], 'a ticket').click()
    expect(a).toHaveBeenCalledTimes(1)
    expect(b).toHaveBeenCalledTimes(1)
  })
})

describe('conveyor: observers and destroy (row 8)', () => {
  const observers: Array<{ kind: string; observe: ReturnType<typeof vi.fn>; disconnect: ReturnType<typeof vi.fn>; fire: (entries?: unknown[]) => void }> = []

  function stubObservers() {
    observers.length = 0
    for (const kind of ['IntersectionObserver', 'ResizeObserver']) {
      vi.stubGlobal(
        kind,
        class {
          observe = vi.fn()
          disconnect = vi.fn()
          constructor(cb: (entries: unknown[]) => void) {
            observers.push({ kind, observe: this.observe, disconnect: this.disconnect, fire: (entries = [{ isIntersecting: true }]) => cb(entries) })
          }
        },
      )
    }
  }
  afterEach(() => {
    observers.length = 0
  })

  it('watches the track only while running, and lets go when it is done', async () => {
    stubObservers()
    const { ctl, track } = rig({ total: 200, ratePerSec: 100 })
    expect(observers).toHaveLength(0)
    const run = ctl.run()
    expect(observers.map((o) => o.kind).sort()).toEqual(['IntersectionObserver', 'ResizeObserver'])
    observers.forEach((o) => expect(o.observe).toHaveBeenCalledWith(track))
    await env.clock.drain(20)
    await run
    observers.forEach((o) => expect(o.disconnect).toHaveBeenCalled())
  })

  it('lets go when stopped', async () => {
    stubObservers()
    const { ctl } = rig(JAM)
    void ctl.run()
    expect(observers).toHaveLength(2)
    ctl.stop()
    observers.forEach((o) => expect(o.disconnect).toHaveBeenCalled())
  })

  it('does not paint while the track is off screen', async () => {
    stubObservers()
    const { ctl, nodes } = rig({ ...JAM, initial: 'empty' })
    void ctl.run()
    const io = req(observers.find((o) => o.kind === 'IntersectionObserver'), 'the IntersectionObserver')
    io.fire([{ isIntersecting: false }])
    const before = nodes().map((n) => n.style.transform)
    await env.clock.advance(2000, 20)
    expect(nodes().map((n) => n.style.transform)).toEqual(before)
    expect(ctl.sent()).toBeGreaterThan(100) // it kept counting
    io.fire([{ isIntersecting: true }])
    await env.clock.advance(200, 20)
    expect(nodes().map((n) => n.style.transform)).not.toEqual(before)
  })

  it('measures the track again when it resizes', async () => {
    stubObservers()
    const { ctl, track, nodes } = rig({ total: 100_000, pitch: 10, ratePerSec: 1000 }, 200)
    expect(nodes()).toHaveLength(Math.ceil(200 / 10) + 3)
    void ctl.run()
    layout(track, { clientWidth: 400 })
    req(observers.find((o) => o.kind === 'ResizeObserver'), 'the ResizeObserver').fire()
    await env.clock.advance(100, 20)
    expect(nodes()).toHaveLength(Math.ceil(400 / 10) + 3)
  })

  it('destroy() stops, removes the belt and its click listener, and leaves state destroyed', async () => {
    stubObservers()
    const { ctl, belt, track } = rig(JAM)
    const handler = vi.fn()
    ctl.onTicketClick(handler)
    const el = belt()
    const remove = vi.spyOn(el, 'removeEventListener')
    const run = ctl.run()
    await env.clock.advance(1000, 20)
    ctl.destroy()
    expect(await run).toBe(false)
    expect(ctl.state()).toBe('destroyed')
    expect(track.querySelector('.dp-conveyor__belt')).toBeNull()
    expect(remove).toHaveBeenCalledWith('click', expect.any(Function))
    observers.forEach((o) => expect(o.disconnect).toHaveBeenCalled())
    expect(env.clock.pending).toBe(0)
  })

  // FE2b row 5. Vue unmounts a screen and a late live event can still call finish() or run()
  // on the controller it held: a dead component must not be called into.
  describe('after destroy() (FE2b row 5)', () => {
    function destroyed(opts: Partial<ConveyorOptions> = {}) {
      const r = rig({ ...JAM, ...opts })
      r.ctl.destroy()
      r.ticks.length = 0
      r.events.length = 0
      return r
    }

    it('finish() does nothing: no tick, no event, no belt, state stays destroyed', () => {
      const { ctl, ticks, events, track } = destroyed()
      expect(ctl.finish()).toBe(ctl)
      expect(ticks).toEqual([])
      expect(events).toEqual([])
      expect(ctl.state()).toBe('destroyed')
      expect(track.querySelector('.dp-conveyor__belt')).toBeNull()
    })

    it('run() does nothing: it resolves false, fires nothing, requests no frame and stays destroyed', async () => {
      const { ctl, ticks, events } = destroyed()
      expect(await ctl.run()).toBe(false)
      expect(env.clock.pending).toBe(0)
      await env.clock.advance(2000, 20)
      expect(ticks).toEqual([])
      expect(events).toEqual([])
      expect(ctl.state()).toBe('destroyed')
    })

    it('does not run under reduced motion either', async () => {
      setReduced()
      const { ctl, ticks, events } = destroyed()
      expect(await ctl.run()).toBe(false)
      expect(ticks).toEqual([])
      expect(events).toEqual([])
    })

    it('a controller that was never destroyed still finishes and runs', async () => {
      const { ctl, ticks, events } = rig({ total: 200, ratePerSec: 100 })
      ctl.finish()
      expect(ticks.at(-1)?.sent).toBe(200)
      const run = ctl.run()
      await env.clock.drain(20)
      expect(await run).toBe(true)
      expect(events.map((e) => e.name)).toContain('done')
    })
  })

  it('builds a fresh belt on the same track and drops the old one', () => {
    const host = html(MARKUP('sms'))
    const track = layout(host.querySelector<HTMLElement>('.dp-conveyor__track')!, { clientWidth: 600 })
    conveyor(track, { total: 100 })
    conveyor(track, { total: 100 })
    expect(track.querySelectorAll('.dp-conveyor__belt')).toHaveLength(1)
    expect(track.querySelectorAll('.dp-conveyor__gate')).toHaveLength(1)
    expect(track.querySelectorAll('.dp-conveyor__jam')).toHaveLength(1)
  })
})

describe('conveyor: frame by frame, the same as the approved source (row 8)', () => {
  const fixture = () => {
    const root = fragment(MARKUP('sms'))
    layout(root.querySelector<HTMLElement>('.dp-conveyor__track')!, { clientWidth: 600 })
    return root
  }

  it('the gallery\'s SMS run with its jam, retries and a click handler', async () => {
    const t = await expectParity(
      fixture,
      (api, root, log, clock) => {
        const ctl = api.conveyor(root.querySelector<HTMLElement>('.dp-conveyor__track')!, {
          ...JAM,
          retryTickets: [{ seq: 21, label: '503 ↻ 2/5' }, 70],
          onTick: (sent, info) => log(`${clock.t - 1000} tick ${sent} ${info.paused} ${info.t}`),
          onEvent: (name, info) => log(`${clock.t - 1000} ${name} ${info.t} ${info.sent}`),
        })
        ctl.onTicketClick(() => {})
        void ctl.run().then((ok) => log('run ' + ok))
      },
      { frames: 640, step: 20 },
    )
    const jamSlam = t.log.filter((l) => l.startsWith('animate') && l.includes('dp-conveyor__jam') && l.includes('cubic-bezier(.34, 1.56, .64, 1)'))
    const shake = t.log.filter((l) => l.startsWith('animate') && l.includes('dp-conveyor__track') && l.includes('steps(4, end)'))
    expect([jamSlam.length, shake.length]).toEqual([1, 1]) // the tag slams on and the track shakes, once, when the 429 lands
    expect(jamSlam[0]).toMatch(/^animate 5020 /)
    expect(t.log.filter((l) => !l.includes(' tick ') && !l.startsWith('animate'))).toEqual([
      '0 start 0 0',
      '5020 pause 5 500', // the first frame (20 ms in) is the origin of the run's time
      '6020 resume 6 500',
      expect.stringMatching(/^12040 done 12\.02\d* 1102$/), // the frame at exactly 12.02 s of run time
      'run true',
    ])
  })

  it('an email run without a jam, at a different rate, pitch and speed', async () => {
    await expectParity(
      () => {
        const root = fragment(MARKUP('email'))
        layout(root.querySelector<HTMLElement>('.dp-conveyor__track')!, { clientWidth: 480 })
        return root
      },
      (api, root, log, clock) => {
        const ctl = api.conveyor(root.querySelector<HTMLElement>('.dp-conveyor__track')!, {
          total: 968,
          ratePerSec: 80,
          perTicket: 5,
          pitch: 60,
          speed: 2,
          initial: 'empty',
          onTick: (sent) => log(`${clock.t - 1000} tick ${sent}`),
          onEvent: (name, info) => log(`${name} ${info.t} ${info.sent}`),
        })
        void ctl.run().then((ok) => log('run ' + ok))
      },
      { frames: 400, step: 20 },
    )
  })

  it('stop, finish and a jam cut short by finish()', async () => {
    await expectParity(
      fixture,
      async (api, root, log, clock) => {
        const ctl = api.conveyor(root.querySelector<HTMLElement>('.dp-conveyor__track')!, {
          ...JAM,
          onTick: (sent) => log(`${clock.t - 1000} tick ${sent}`),
          onEvent: (name, info) => log(`${name} ${info.t} ${info.sent}`),
        })
        void ctl.run().then((ok) => log('first ' + ok))
        await clock.advance(5500, 20)
        ctl.finish()
        void ctl.run().then((ok) => log('second ' + ok))
        await clock.advance(1000, 20)
        ctl.stop()
        log('state ' + ctl.state())
      },
      { frames: 20, step: 20 },
    )
  })

  it('reduced', async () => {
    await expectParity(
      fixture,
      (api, root, log) => {
        const ctl = api.conveyor(root.querySelector<HTMLElement>('.dp-conveyor__track')!, { ...JAM, onEvent: (name, info) => log(`${name} ${info.t} ${info.sent}`) })
        void ctl.run().then((ok) => log('run ' + ok))
      },
      { frames: 3, reduced: true },
    )
  })
})
