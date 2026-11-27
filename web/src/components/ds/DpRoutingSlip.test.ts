import { describe, expect, it, vi } from 'vitest'
import { reactive, nextTick } from 'vue'
import type { SlipRow } from '@/motion'
import { useAnimationRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpRoutingSlip from './DpRoutingSlip.vue'

const env = useFrameClock()
const anim = useAnimationRecorder()
const mountDs = useMounts()

const row = (key: string, state: SlipRow['state'], more: Partial<SlipRow> = {}): SlipRow => ({ key, tool: 'count_audience', label: 'Count audience: 1,284', state, ...more })
const HISTORY: SlipRow[] = [
  row('1', 'done', { tool: 'get_schema', label: 'Read the audience schema', ms: 300 }),
  row('2', 'done', { label: 'Count audience: 1,284', ms: 200 }),
  row('3', 'done', { tool: 'sample_customers', label: 'Sample 5 customers', ms: 200 }),
  row('4', 'done', { tool: 'propose_campaign', label: 'Propose campaign', ms: 6100, stamp: 'valid' }),
]

const rows = (w: ReturnType<typeof mountDs>) => w.findAll('.dp-slip__row')
const states = (w: ReturnType<typeof mountDs>) => rows(w).map((r) => r.attributes('data-state'))
const times = (w: ReturnType<typeof mountDs>) => rows(w).map((r) => r.get('.dp-slip__time').text())

describe('DpRoutingSlip markup (FE2c row 1)', () => {
  it('is the mock\'s slip: a head with the title and an aside, and the list of rows with its label', () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: HISTORY, aside: '4 of max 8 calls' } })
    expect(w.classes()).toEqual(['dp-slip'])
    const head = w.get('p.dp-slip__head')
    expect(head.findAll('span').map((s) => s.text())).toEqual(['Routing slip', '4 of max 8 calls'])
    const list = w.get('ol.dp-slip__rows')
    expect(list.attributes('aria-label')).toBe("Claude's tool calls")
    expect(rows(w)).toHaveLength(4)
  })

  it('takes its own title and list label, and leaves the aside out when there is none', () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: [], title: 'Tool calls', label: 'Calls of this turn' } })
    expect(w.get('.dp-slip__head').findAll('span').map((s) => s.text())).toEqual(['Tool calls'])
    expect(w.get('ol').attributes('aria-label')).toBe('Calls of this turn')
  })

  it('shows rows that are already there at rest, with no motion (a reopened screen)', async () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: HISTORY } })
    await nextTick()
    expect(states(w)).toEqual(['done', 'done', 'done', 'done'])
    expect(times(w)).toEqual(['300 ms', '200 ms', '200 ms', '6.1 s'])
    expect(rows(w).map((r) => r.get('.dp-slip__stamp').text())).toEqual(['done', 'done', 'done', 'valid'])
    expect(anim.calls).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
  })
})

describe('DpRoutingSlip follows the steps (FE2c row 1)', () => {
  it('rows appear and change state only when the list says so', async () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: [] } })
    expect(rows(w)).toHaveLength(0)
    await w.setProps({ steps: [row('1', 'running')] })
    expect(states(w)).toEqual(['running'])
    // However long the server takes, the slip stays where the server left it.
    await env.clock.advance(20_000, 50)
    expect(states(w)).toEqual(['running'])
    expect(times(w)).toEqual([''])
    expect(env.clock.pending).toBe(0)
    await w.setProps({ steps: [row('1', 'done', { ms: 1800 }), row('2', 'running', { tool: 'sample_customers', label: 'Sample 5 customers' })] })
    expect(states(w)).toEqual(['done', 'running'])
    expect(times(w)).toEqual(['1.8 s', ''])
  })

  it('no row shows done before its done step arrived: pending and running rows have no stamp showing', async () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: [row('1', 'pending'), row('2', 'running')] } })
    for (const r of rows(w)) expect(['pending', 'running']).toContain(r.attributes('data-state'))
    expect(rows(w).map((r) => r.get('.dp-slip__body .dp-sr').text())).toEqual([', waiting', ', running'])
    expect(anim.calls.filter((c) => c.el.classList.contains('dp-slip__stamp'))).toHaveLength(0)
  })

  it('done shows ms and stamps in; an error row has the error state and the failed stamp', async () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: [row('1', 'running'), row('2', 'running', { tool: 'find_customer' })] } })
    await w.setProps({ steps: [row('1', 'done', { ms: 200 }), row('2', 'error', { tool: 'find_customer', ms: 40 })] })
    expect(states(w)).toEqual(['done', 'error'])
    expect(times(w)).toEqual(['200 ms', '40 ms'])
    expect(rows(w).map((r) => r.get('.dp-slip__stamp').text())).toEqual(['done', 'failed'])
    expect(anim.calls.filter((c) => c.el.classList.contains('dp-slip__stamp'))).toHaveLength(2)
  })

  it('follows a reactive list that is changed in place, the way the compose store builds it', async () => {
    const steps = reactive<SlipRow[]>([])
    const w = mountDs(DpRoutingSlip, { props: { steps } })
    steps.push(row('1', 'running'))
    await nextTick()
    expect(states(w)).toEqual(['running'])
    const first = steps[0]!
    first.state = 'done'
    first.ms = 300
    await nextTick()
    expect(states(w)).toEqual(['done'])
    expect(times(w)).toEqual(['300 ms'])
    expect(anim.calls.filter((c) => c.el.classList.contains('dp-slip__stamp'))).toHaveLength(1)
    steps.splice(0) // a new run
    await nextTick()
    expect(rows(w)).toHaveLength(0)
  })

  it('under reduced motion the states follow and nothing is animated', async () => {
    setReduced()
    const w = mountDs(DpRoutingSlip, { props: { steps: [row('1', 'running')] } })
    await w.setProps({ steps: [row('1', 'done', { ms: 10 }), row('2', 'running')] })
    expect(states(w)).toEqual(['done', 'running'])
    expect(anim.calls).toHaveLength(0)
  })
})

describe('DpRoutingSlip replay (FE2c row 1)', () => {
  it('shows the finished slip at rest, and play() runs the mock\'s timed animation, row by row, to the same end', async () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: HISTORY, mode: 'replay', options: { timeScale: 0.3 } } })
    await nextTick()
    expect(states(w)).toEqual(['done', 'done', 'done', 'done'])
    const vm = w.vm as unknown as { play: () => Promise<boolean> }
    const run = vm.play()
    await env.clock.advance(20, 10)
    expect(states(w)).toEqual(['running', 'pending', 'pending', 'pending'])
    await env.clock.drain(10)
    expect(await run).toBe(true)
    expect(states(w)).toEqual(['done', 'done', 'done', 'done'])
    expect(times(w)).toEqual(['300 ms', '200 ms', '200 ms', '6.1 s'])
    expect(w.emitted('played')).toHaveLength(1)
    const phases = w.emitted('step')!.map(([i, phase]) => `${i} ${phase}`)
    expect(phases).toEqual(['0 start', '0 done', '1 start', '1 done', '2 start', '2 done', '3 start', '3 done'])
  })

  it('autoplay starts it on mount; an error row replays as an error', async () => {
    const w = mountDs(DpRoutingSlip, {
      props: { steps: [row('1', 'done', { ms: 100 }), row('2', 'error', { ms: 50 })], mode: 'replay', autoplay: true, options: { timeScale: 0.3 } },
    })
    await env.clock.advance(20, 10)
    expect(states(w)).toEqual(['running', 'pending'])
    await env.clock.drain(10)
    expect(states(w)).toEqual(['done', 'error'])
  })

  it('does not follow: a replay ignores a state that is not final', async () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: [row('1', 'running')], mode: 'replay' } })
    await nextTick()
    expect(states(w)).toEqual(['done'])
  })
})

describe('DpRoutingSlip lifecycle (FE2c row 5)', () => {
  it('unmounting while a replay plays stops it: no frame left, nothing changes, nothing emitted, no errors', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const onStep = vi.fn()
    const onPlayed = vi.fn()
    const w = mountDs(DpRoutingSlip, { props: { steps: HISTORY, mode: 'replay', autoplay: true, options: { timeScale: 0.5 }, onStep, onPlayed } })
    await env.clock.advance(300, 10)
    expect(env.clock.pending).toBeGreaterThan(0)
    const el = w.element as HTMLElement
    const heard = onStep.mock.calls.length
    expect(heard).toBeGreaterThan(0) // it was playing
    w.unmount()
    expect(env.clock.pending).toBe(0)
    const frozen = el.outerHTML
    await env.clock.advance(5000, 10)
    expect(el.outerHTML).toBe(frozen)
    expect(onStep).toHaveBeenCalledTimes(heard)
    expect(onPlayed).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
    expect(warn).not.toHaveBeenCalled()
  })

  it('unmounting in follow mode, then a late change of the list, touches nothing and breaks nothing', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const steps = reactive<SlipRow[]>([row('1', 'running')])
    const w = mountDs(DpRoutingSlip, { props: { steps } })
    const el = w.element as HTMLElement
    w.unmount()
    anim.calls.length = 0
    steps[0]!.state = 'done'
    steps.push(row('2', 'running'))
    await nextTick()
    await env.clock.advance(1000, 50)
    expect(el.querySelectorAll('.dp-slip__row')).toHaveLength(1)
    expect(anim.calls).toHaveLength(0)
    expect(env.clock.pending).toBe(0)
    expect(error).not.toHaveBeenCalled()
  })
})
