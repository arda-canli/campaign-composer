import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { layout, useAnimationRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpConveyor from './DpConveyor.vue'

const env = useFrameClock()
const anim = useAnimationRecorder()
const mountDs = useMounts()

const FRAME = 16

function belt(props: Record<string, unknown> = {}) {
  return mountDs(DpConveyor, { props: { channel: 'sms', total: 1102, sent: 0, caption: 'worker → sms-service', ...props } })
}
type W = ReturnType<typeof belt>
const track = (w: W) => w.get('.dp-conveyor__track')
const jam = (w: W) => w.get('.dp-conveyor__jam')
/** The plain number the meter says (what a screen reader hears), and what the tiles draw. */
const counted = (w: W) => Number(w.get('.dp-conveyor__count > .dp-sr').text().replace(/,/g, ''))
const tiles = (w: W) => Number(w.get('.dp-flap__cells').text().replace(/,/g, ''))
const tickets = (w: W) => w.findAll('.dp-ticket')
const isHidden = (w: { element: Element }) => (w.element as HTMLElement).hidden
const shownTickets = (w: W) => tickets(w).filter((t) => (t.element as HTMLElement).style.visibility !== 'hidden')

describe('DpConveyor markup (FE2c row 3)', () => {
  it('is the mock\'s conveyor: slot, track with the gate, and meter with the count', () => {
    const w = belt()
    expect(w.classes()).toEqual(['dp-conveyor'])
    expect(w.attributes('data-channel')).toBe('sms')
    const slot = w.get('.dp-conveyor__slot')
    expect(slot.get('b').text()).toBe('SMS')
    expect(slot.get('span').text()).toBe('worker → sms-service')
    expect(track(w).get('.dp-conveyor__gate').text()).toBe('100/s')
    expect(w.get('.dp-conveyor__meter .dp-conveyor__count').text()).toContain('/ 1,102 handled')
  })

  it('names the email channel, and takes a title of its own', () => {
    expect(belt({ channel: 'email' }).get('.dp-conveyor__slot b').text()).toBe('Email')
    expect(belt({ title: 'Texts' }).get('.dp-conveyor__slot b').text()).toBe('Texts')
  })

  it('the gate shows the paced rate it is given', () => {
    expect(belt({ ratePerSec: 90 }).get('.dp-conveyor__gate').text()).toBe('90/s')
  })

  it('the screen can add to the meter: a rate pill, a tag', () => {
    const w = mountDs(DpConveyor, { props: { channel: 'sms', total: 10, sent: 0 }, slots: { default: '<p class="dp-conveyor__rate">done</p>' } })
    expect(w.find('.dp-conveyor__meter .dp-conveyor__rate').exists()).toBe(true)
  })

  it('the count is spoken as the plain number, not the padded tiles', () => {
    const w = belt({ total: 1102, sent: 64 })
    expect(w.get('.dp-conveyor__count .dp-flap').attributes('aria-hidden')).toBe('true')
    expect(w.get('.dp-conveyor__count > .dp-sr').text()).toBe('64')
    expect(w.get('.dp-flap__cells').text()).toBe('0,064') // the look keeps its width
  })
})

describe('DpConveyor follows the snapshots (FE2c row 3)', () => {
  it('opens at the count it is given, with no counting up from zero and no frame waiting', async () => {
    const w = belt({ sent: 640 })
    await nextTick()
    expect(counted(w)).toBe(640)
    expect(tickets(w).length).toBeGreaterThan(0)
    expect(env.clock.pending).toBe(0)
  })

  it('moves between snapshots and rests on the latest, never above it at any frame', async () => {
    const w = belt()
    let real = 0
    const feed = async (sent: number) => {
      real = sent
      await w.setProps({ sent })
    }
    const over: string[] = []
    const watch = async (ms: number) => {
      for (let t = 0; t < ms; t += FRAME) {
        await env.clock.frame(FRAME)
        if (counted(w) > real) over.push(`${counted(w)} > ${real}`)
        if (tiles(w) > real) over.push(`tiles ${tiles(w)} > ${real}`)
      }
    }
    for (const [sent, wait] of [[25, 250], [50, 250], [75, 250], [600, 250], [610, 2500], [700, 250]] as const) {
      await feed(sent)
      await watch(wait)
    }
    await watch(2000)
    expect(over).toEqual([])
    expect(counted(w)).toBe(700)
    expect(env.clock.pending).toBe(0)
  })

  it('the tickets stay under the count too: no ticket is numbered above what the server said', async () => {
    const w = belt()
    await w.setProps({ sent: 300 })
    for (let i = 0; i < 40; i++) {
      await env.clock.frame(FRAME)
      for (const t of shownTickets(w)) {
        if (t.attributes('data-state') === 'held') continue
        expect(Number(t.attributes('data-to'))).toBeLessThanOrEqual(300)
      }
    }
  })

  it('the paced rate sets the size of a ticket: at 80 a second a ticket stands for 10 messages', async () => {
    const w = belt({ ratePerSec: 80, sent: 100 })
    await nextTick()
    const newest = shownTickets(w).map((t) => Number(t.attributes('data-seq')))
    expect(Math.max(...newest)).toBe(10)
  })

  it('shows the real number when the total changes (the campaign was materialised)', async () => {
    const w = belt({ total: 0, sent: 0 })
    await nextTick()
    expect(w.get('.dp-conveyor__count').text()).toContain('/ 0 handled')
    await w.setProps({ total: 968, sent: 100 })
    await env.clock.advance(1600, FRAME)
    expect(w.get('.dp-conveyor__count').text()).toContain('/ 968 handled')
    expect(counted(w)).toBe(100)
  })

  it('under reduced motion the number is the latest real one at once', async () => {
    setReduced()
    const w = belt()
    await w.setProps({ sent: 300 })
    expect(counted(w)).toBe(300)
    expect(env.clock.pending).toBe(0)
  })
})

describe('DpConveyor jam and done (FE2c row 3)', () => {
  it('paused turns the gate red and shows the text; the belt stops; resume says RESUMED and carries on', async () => {
    const onEvent = vi.fn()
    const w = belt({ sent: 100, onEvent })
    await env.clock.advance(100, FRAME)
    await w.setProps({ sent: 200, paused: true, pauseText: 'PAUSED · Retry-After 1s' })
    expect(w.attributes('data-paused')).toBeDefined()
    expect(jam(w).text()).toBe('PAUSED · Retry-After 1s')
    expect(jam(w).isVisible()).toBe(true)
    const stopped = counted(w)
    await env.clock.advance(2000, FRAME)
    expect(counted(w)).toBe(stopped)
    expect(env.clock.pending).toBe(0)
    await w.setProps({ paused: false })
    expect(w.attributes('data-paused')).toBeUndefined()
    expect(jam(w).text()).toBe('RESUMED')
    await env.clock.advance(1500, FRAME)
    expect(isHidden(jam(w))).toBe(true)
    expect(counted(w)).toBe(200)
    expect(onEvent.mock.calls.map((c) => c[0])).toEqual(['pause', 'resume'])
  })

  it('done finishes the belt at the real count and says so once', async () => {
    const onEvent = vi.fn()
    const w = belt({ sent: 600, onEvent })
    await w.setProps({ sent: 1102, done: true })
    expect(counted(w)).toBe(1102)
    await w.setProps({ done: true })
    expect(onEvent.mock.calls.filter((c) => c[0] === 'done')).toHaveLength(1)
    expect(env.clock.pending).toBe(0)
  })
})

describe('DpConveyor tickets (FE2c row 3)', () => {
  it('a click on a ticket tells the screen its number range and state, for the inspector link', async () => {
    const onTicket = vi.fn()
    const w = belt({ sent: 100, onTicket })
    await nextTick()
    const first = w.get('.dp-ticket[data-seq="8"]')
    expect(first.attributes('tabindex')).toBe('0')
    await first.get('b').trigger('click')
    expect(onTicket).toHaveBeenCalledTimes(1)
    expect(onTicket.mock.calls[0]![0]).toMatchObject({ seq: 8, from: 88, to: 100, id: '#0100', channel: 'sms', state: 'sent' })
  })

  it('tickets are not tab stops when nobody listens for a click', async () => {
    const w = belt({ sent: 100 })
    await nextTick()
    expect(tickets(w).every((t) => t.attributes('tabindex') === '-1')).toBe(true)
  })

  it('the pool of tickets is bounded at 64 however wide the belt', async () => {
    const w = belt({ total: 1_000_000, sent: 0 })
    layout(track(w).element as HTMLElement, { clientWidth: 30_000 })
    await w.setProps({ sent: 500_000 })
    await env.clock.advance(2000, FRAME)
    expect(tickets(w).length).toBeLessThanOrEqual(64)
    expect(tickets(w).length).toBeGreaterThan(8)
  })
})

describe('DpConveyor replay (FE2c row 3)', () => {
  const replay = { mode: 'replay', total: 200, sent: 0, ratePerSec: 100, pauseAt: 0.5, pauseFor: 0.4 }

  it('shows the finished run at rest, and play() runs the mock\'s timed belt, jam and all', async () => {
    const onEvent = vi.fn()
    const w = belt({ ...replay, onEvent })
    await nextTick()
    expect(counted(w)).toBe(200) // the whole run, at rest
    const vm = w.vm as unknown as { play: () => Promise<boolean> }
    const run = vm.play()
    await env.clock.advance(100, 10)
    expect(counted(w)).toBeLessThan(30)
    await env.clock.advance(500, 10) // 0.5 s: the jam
    expect(w.attributes('data-paused')).toBeDefined()
    expect(isHidden(jam(w))).toBe(false)
    const frozen = counted(w)
    await env.clock.advance(200, 10)
    expect(counted(w)).toBe(frozen)
    await env.clock.drain(10)
    expect(await run).toBe(true)
    expect(counted(w)).toBe(200)
    expect(onEvent.mock.calls.map((c) => c[0])).toEqual(['start', 'pause', 'resume', 'done'])
  })

  it('autoplay starts the run when mounted', async () => {
    const w = belt({ ...replay, autoplay: true })
    await env.clock.advance(100, 10)
    expect(counted(w)).toBeLessThan(200)
    await env.clock.drain(10)
    expect(counted(w)).toBe(200)
  })

  it('a click on a replay ticket gives the same shape: a number and a state', async () => {
    const onTicket = vi.fn()
    const w = belt({ ...replay, onTicket })
    await nextTick()
    const shown = shownTickets(w)[0]!
    await shown.get('b').trigger('click')
    expect(onTicket.mock.calls[0]![0]).toMatchObject({ channel: 'sms', state: expect.stringMatching(/sent|held/) })
    expect(onTicket.mock.calls[0]![0].from).toBe(onTicket.mock.calls[0]![0].to)
  })
})

describe('DpConveyor lifecycle (FE2c row 5)', () => {
  it('unmounting while the belt is catching up leaves no frame, changes nothing, and breaks nothing', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const onEvent = vi.fn()
    const w = belt({ onEvent })
    await w.setProps({ sent: 800 })
    await env.clock.advance(100, FRAME)
    expect(env.clock.pending).toBeGreaterThan(0)
    const el = w.element as HTMLElement
    w.unmount()
    expect(env.clock.pending).toBe(0)
    const frozen = el.outerHTML
    await env.clock.advance(3000, FRAME)
    expect(el.outerHTML).toBe(frozen)
    expect(onEvent).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
    expect(warn).not.toHaveBeenCalled()
  })

  it('unmounting during a jam, and a late snapshot after it, touch nothing', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const w = belt({ sent: 100, paused: true })
    const el = w.element as HTMLElement
    w.unmount()
    anim.calls.length = 0
    await env.clock.advance(1000, FRAME)
    expect(anim.calls).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
    expect(el.isConnected).toBe(false)
    expect(error).not.toHaveBeenCalled()
  })

  it('unmounting mid-replay stops the run', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const onEvent = vi.fn()
    const w = belt({ mode: 'replay', total: 400, ratePerSec: 100, autoplay: true, onEvent })
    await env.clock.advance(300, 10)
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    expect(env.clock.pending).toBe(0)
    const calls = onEvent.mock.calls.length
    await env.clock.advance(5000, 10)
    expect(onEvent.mock.calls.length).toBe(calls)
    expect(error).not.toHaveBeenCalled()
  })
})
