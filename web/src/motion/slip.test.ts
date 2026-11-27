import { describe, expect, it } from 'vitest'
import { slip, type SlipStep } from './slip'
import { expectParity } from '@/test/motionParity'
import { fragment, html } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

const STEPS: SlipStep[] = [
  { tool: 'get_schema', label: 'Read the audience schema', ms: 300 },
  { tool: 'count_audience', label: 'Count audience: 1,284', ms: 200 },
  { tool: 'sample_customers', label: 'Sample 5 customers', ms: 200 },
  { tool: 'propose_campaign', label: 'Propose campaign', ms: 6100, stamp: 'valid' },
]

const LIST = '<ol class="dp-slip__rows" aria-label="Claude\'s tool calls"></ol>'

function listIn() {
  const host = html(LIST)
  return host.querySelector<HTMLElement>('.dp-slip__rows')!
}
const rowsOf = (list: HTMLElement) => [...list.querySelectorAll<HTMLElement>('.dp-slip__row')]
const states = (list: HTMLElement) => rowsOf(list).map((r) => r.getAttribute('data-state'))
const times = (list: HTMLElement) => rowsOf(list).map((r) => r.querySelector('.dp-slip__time')!.textContent)

describe('slip: the rows (row 6)', () => {
  it('renders one row per step: hole, tool and label, real time, stamp', async () => {
    setReduced()
    const list = listIn()
    await slip(list, STEPS)
    const rows = rowsOf(list)
    expect(rows).toHaveLength(4)
    const first = rows[0]!
    expect([...first.children].map((c) => c.className)).toEqual(['dp-slip__hole', 'dp-slip__body', 'dp-slip__time', 'dp-slip__stamp'])
    expect(first.querySelector('.dp-slip__hole')!.getAttribute('aria-hidden')).toBe('true')
    expect(first.querySelector('.dp-slip__stamp')!.getAttribute('aria-hidden')).toBe('true')
    expect(first.querySelector('code.dp-slip__tool')!.textContent).toBe('get_schema')
    expect(first.querySelector('.dp-slip__label')!.textContent).toBe('Read the audience schema')
    expect(first.getAttribute('data-ms')).toBe('300')
    expect(times(list)).toEqual(['300 ms', '200 ms', '200 ms', '6.1 s']) // real times, not playback times
    expect(rows.map((r) => r.querySelector('.dp-slip__stamp')!.textContent)).toEqual(['done', 'done', 'done', 'valid'])
  })

  it('an error step ends in the error state with a "failed" stamp, unless it names its own', async () => {
    setReduced()
    const list = listIn()
    await slip(list, [
      { tool: 'a', label: 'a', ms: 10, state: 'error' },
      { tool: 'b', label: 'b', ms: 10, state: 'error', stamp: 'refused' },
    ])
    expect(states(list)).toEqual(['error', 'error'])
    expect(rowsOf(list).map((r) => r.querySelector('.dp-slip__stamp')!.textContent)).toEqual(['failed', 'refused'])
  })

  it('replaces whatever the list held', async () => {
    setReduced()
    const list = listIn()
    list.innerHTML = '<li class="dp-slip__row" data-state="done">old</li>'
    await slip(list, STEPS)
    expect(rowsOf(list)).toHaveLength(4)
    expect(list.textContent).not.toContain('old')
  })

  it('resolves false for a missing list', async () => {
    expect(await slip(null, STEPS)).toBe(false)
  })
})

describe('slip: pending, running, done (row 6)', () => {
  it('walks every row through pending, running and done, in order, with onStep(start) before onStep(done)', async () => {
    const list = listIn()
    const calls: string[] = []
    const run = slip(list, STEPS, { timeScale: 0.3, onStep: (i, phase, step) => calls.push(`${i} ${phase} ${step.tool}`) })
    expect(states(list)).toEqual(['pending', 'pending', 'pending', 'pending']) // before the first frame
    expect(list.getAttribute('aria-busy')).toBe('true')

    const seen: Array<Array<string | null>> = [states(list)]
    for (let i = 0; i < 300; i++) {
      await env.clock.frame(10)
      seen.push(states(list))
    }
    await env.clock.drain(10)
    seen.push(states(list))
    expect(await run).toBe(true)
    for (let row = 0; row < 4; row++) {
      const path = seen.map((s) => s[row]).filter((s, i, all) => s !== all[i - 1])
      expect(path, `row ${row}`).toEqual(['pending', 'running', 'done'])
    }
    expect(calls).toEqual([
      '0 start get_schema', '0 done get_schema',
      '1 start count_audience', '1 done count_audience',
      '2 start sample_customers', '2 done sample_customers',
      '3 start propose_campaign', '3 done propose_campaign',
    ])
    expect(states(list)).toEqual(['done', 'done', 'done', 'done'])
    expect(times(list)).toEqual(['300 ms', '200 ms', '200 ms', '6.1 s'])
    expect(list.hasAttribute('aria-busy')).toBe(false)
  })

  it('only one row runs at a time, and rows below the running one are still pending', async () => {
    const list = listIn()
    void slip(list, STEPS, { timeScale: 0.3 })
    let sawRunning = 0
    for (let i = 0; i < 300; i++) {
      await env.clock.frame(10)
      const s = states(list)
      const running = s.indexOf('running')
      if (running >= 0) {
        sawRunning++
        expect(s.slice(0, running).every((x) => x === 'done')).toBe(true)
        expect(s.slice(running + 1).every((x) => x === 'pending')).toBe(true)
      }
    }
    expect(sawRunning).toBeGreaterThan(50)
  })

  it('counts the running row\'s time up to the step\'s real duration', async () => {
    const list = listIn()
    void slip(list, [{ tool: 'a', label: 'a', ms: 800 }], { timeScale: 1 })
    const shown: string[] = []
    for (let i = 0; i < 120; i++) {
      await env.clock.frame(10)
      shown.push(times(list)[0]!)
    }
    expect(shown[0]).toBe('') // the first frame only starts the row
    expect(shown[1]).toBe('0 ms')
    const ms = shown.map((t) => Number.parseInt(t))
    expect(ms.slice(0, 40)).toEqual([...ms.slice(0, 40)].sort((a, b) => a - b))
    expect(ms.some((n) => n > 300 && n < 700)).toBe(true)
    expect(shown.at(-1)).toBe('800 ms')
  })

  it('plays a step for ms x timeScale seconds, clamped to [min, max], and pauses `gap` between rows', async () => {
    const list = listIn()
    const at: Record<string, number> = {}
    const steps: SlipStep[] = [
      { tool: 'fast', label: 'fast', ms: 100 },
      { tool: 'mid', label: 'mid', ms: 1000 },
      { tool: 'slow', label: 'slow', ms: 9000 },
    ]
    const run = slip(list, steps, { timeScale: 0.5, min: 0.4, max: 1.2, gap: 0.3, onStep: (i, p) => (at[`${i} ${p}`] = env.clock.t) })
    await env.clock.drain(10)
    await run
    const took = (i: number) => at[`${i} done`]! - at[`${i} start`]!
    expect(took(0)).toBeGreaterThanOrEqual(400) // 100 ms x 0.5 = 0.05 s, raised to min
    expect(took(0)).toBeLessThanOrEqual(420)
    expect(took(1)).toBeGreaterThanOrEqual(500) // 1000 ms x 0.5, inside the range
    expect(took(1)).toBeLessThanOrEqual(520)
    expect(took(2)).toBeGreaterThanOrEqual(1200) // 9000 ms x 0.5 = 4.5 s, cut to max
    expect(took(2)).toBeLessThanOrEqual(1220)
    expect(at['1 start']! - at['0 done']!).toBeGreaterThanOrEqual(300)
    expect(at['1 start']! - at['0 done']!).toBeLessThanOrEqual(320)
  })

  it('the defaults: timeScale 1, min 0.25 s, max 2.4 s, gap 0.14 s', async () => {
    const list = listIn()
    const at: Record<string, number> = {}
    const run = slip(list, [{ tool: 'a', label: 'a', ms: 100 }, { tool: 'b', label: 'b', ms: 9000 }], { onStep: (i, p) => (at[`${i} ${p}`] = env.clock.t) })
    await env.clock.drain(10)
    await run
    expect(at['0 done']! - at['0 start']!).toBeGreaterThanOrEqual(250)
    expect(at['0 done']! - at['0 start']!).toBeLessThanOrEqual(270)
    expect(at['1 done']! - at['1 start']!).toBeGreaterThanOrEqual(2400)
    expect(at['1 done']! - at['1 start']!).toBeLessThanOrEqual(2420)
    expect(at['1 start']! - at['0 done']!).toBeGreaterThanOrEqual(140)
    expect(at['1 start']! - at['0 done']!).toBeLessThanOrEqual(160)
  })

  it('waits `delay` seconds before the first row', async () => {
    const list = listIn()
    let first = 0
    const start = env.clock.t
    const run = slip(list, STEPS.slice(0, 1), { delay: 0.5, onStep: (_i, p) => p === 'start' && (first = env.clock.t) })
    await env.clock.drain(10)
    await run
    expect(first - start).toBeGreaterThanOrEqual(500)
  })
})

describe('slip: replaying the rows already in the list (row 6)', () => {
  it('reads data-ms from the rows and keeps their current time text', async () => {
    setReduced()
    const list = listIn()
    await slip(list, STEPS)
    setReduced(false)

    const calls: string[] = []
    const run = slip(list, null, { timeScale: 0.1, onStep: (i, p, step) => calls.push(`${i} ${p} ${step.ms}`) })
    expect(states(list)).toEqual(['pending', 'pending', 'pending', 'pending'])
    expect(times(list)).toEqual(['', '', '', ''])
    await env.clock.drain(10)
    expect(await run).toBe(true)
    expect(calls).toEqual(['0 start 300', '0 done 300', '1 start 200', '1 done 200', '2 start 200', '2 done 200', '3 start 6100', '3 done 6100'])
    expect(states(list)).toEqual(['done', 'done', 'done', 'done'])
    expect(times(list)).toEqual(['300 ms', '200 ms', '200 ms', '6.1 s'])
  })

  it('replays a row that ended in error as an error again', async () => {
    setReduced()
    const list = listIn()
    await slip(list, [{ tool: 'a', label: 'a', ms: 50, state: 'error' }])
    setReduced(false)
    const run = slip(list, null, { timeScale: 0.1 })
    await env.clock.drain(10)
    await run
    expect(states(list)).toEqual(['error'])
  })
})

describe('slip: reduced motion and instant (row 6)', () => {
  it('shows every row done at once and reports only done, for every row, in order', async () => {
    setReduced()
    const list = listIn()
    const calls: string[] = []
    expect(await slip(list, STEPS, { onStep: (i, p) => calls.push(`${i} ${p}`) })).toBe(true)
    expect(calls).toEqual(['0 done', '1 done', '2 done', '3 done'])
    expect(states(list)).toEqual(['done', 'done', 'done', 'done'])
    expect(times(list)).toEqual(['300 ms', '200 ms', '200 ms', '6.1 s'])
    expect(list.hasAttribute('aria-busy')).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('instant is the same without the preference', async () => {
    const list = listIn()
    const calls: string[] = []
    expect(await slip(list, STEPS, { instant: true, onStep: (i, p) => calls.push(`${i} ${p}`) })).toBe(true)
    expect(calls).toEqual(['0 done', '1 done', '2 done', '3 done'])
    expect(env.clock.pending).toBe(0)
  })

  it('an empty list is done at once', async () => {
    const list = listIn()
    expect(await slip(list, [])).toBe(true)
    expect(list.hasAttribute('aria-busy')).toBe(false)
  })
})

describe('slip: cancellation (row 6)', () => {
  it('a second call cancels the first: it resolves false, stops reporting, and leaves every row in its final state', async () => {
    const list = listIn()
    const first: string[] = []
    const run = slip(list, STEPS, { timeScale: 1, onStep: (i, p) => first.push(`${i} ${p}`) })
    await env.clock.advance(400, 10)
    const before = first.length
    setReduced()
    const second = slip(list, null)
    expect(await run).toBe(false)
    expect(await second).toBe(true)
    await env.clock.advance(3000, 10)
    expect(first).toHaveLength(before)
    expect(states(list)).toEqual(['done', 'done', 'done', 'done'])
    expect(times(list)).toEqual(['300 ms', '200 ms', '200 ms', '6.1 s'])
    expect(list.hasAttribute('aria-busy')).toBe(false)
  })
})

describe('slip: a step without ms (FE2b row 5)', () => {
  // A live tool call has no known duration until it returns, so the screens pass none and the
  // row plays for the slip's minimum instead of for 0 s.
  const NO_MS: SlipStep[] = [
    { tool: 'get_schema', label: 'Read the audience schema' },
    { tool: 'count_audience', label: 'Count audience', ms: 1000 },
  ]

  it('plays for the minimum on screen (default 0.25 s) and shows no time, running or done', async () => {
    const list = listIn()
    const at: Record<string, number> = {}
    const run = slip(list, NO_MS, { timeScale: 1, onStep: (i, p) => (at[`${i} ${p}`] = env.clock.t) })
    const seen: string[] = []
    for (let i = 0; i < 40; i++) {
      await env.clock.frame(10)
      if (states(list)[0] === 'running') seen.push(times(list)[0]!)
    }
    await env.clock.drain(10)
    await run
    expect(at['0 done']! - at['0 start']!).toBeGreaterThanOrEqual(250)
    expect(at['0 done']! - at['0 start']!).toBeLessThanOrEqual(270)
    expect(seen.length).toBeGreaterThan(10)
    expect(seen.every((t) => t === '')).toBe(true) // never "0 ms"
    expect(times(list)).toEqual(['', '1.0 s'])
    expect(rowsOf(list)[0]!.hasAttribute('data-ms')).toBe(false)
  })

  it('takes the min option as that minimum, and scales and clamps the steps that do have ms as before', async () => {
    const list = listIn()
    const at: Record<string, number> = {}
    const run = slip(list, NO_MS, { timeScale: 0.5, min: 0.6, onStep: (i, p) => (at[`${i} ${p}`] = env.clock.t) })
    await env.clock.drain(10)
    await run
    expect(at['0 done']! - at['0 start']!).toBeGreaterThanOrEqual(600)
    expect(at['0 done']! - at['0 start']!).toBeLessThanOrEqual(620)
    expect(at['1 done']! - at['1 start']!).toBeGreaterThanOrEqual(600) // 1000 ms x 0.5 = 0.5 s, raised to min
    expect(at['1 done']! - at['1 start']!).toBeLessThanOrEqual(620)
  })

  it('under reduced motion it is done at once, with no time', async () => {
    setReduced()
    const list = listIn()
    expect(await slip(list, NO_MS)).toBe(true)
    expect(states(list)).toEqual(['done', 'done'])
    expect(times(list)).toEqual(['', '1.0 s'])
  })

  it('replaying the rows keeps a row that had no time without one', async () => {
    setReduced()
    const list = listIn()
    await slip(list, NO_MS)
    setReduced(false)
    const run = slip(list, null, { timeScale: 0.1 })
    await env.clock.drain(10)
    expect(await run).toBe(true)
    expect(times(list)).toEqual(['', '1.0 s'])
  })
})

describe('slip: frame by frame, the same as the approved source (row 6)', () => {
  const fixture = () => fragment(LIST)
  const listOf = (root: HTMLElement) => root.querySelector<HTMLElement>('.dp-slip__rows')!

  it('the gallery run', async () => {
    const t = await expectParity(
      fixture,
      (api, root, log, clock) => {
        void api.slip(listOf(root), STEPS, { timeScale: 0.3, onStep: (i, p, s) => log(`${clock.t - 1000} ${i} ${p} ${s.tool}`) }).then((ok) => log('slip ' + ok))
      },
      { frames: 340, step: 10 },
    )
    expect(t.log.at(-1)).toBe('slip true')
  })

  it('a replay of rows already in the list, cancelled by another replay', async () => {
    await expectParity(
      fixture,
      async (api, root, log, clock) => {
        const list = listOf(root)
        await api.slip(list, STEPS, { instant: true })
        void api.slip(list, null, { timeScale: 0.2, onStep: (i, p) => log(`a ${i} ${p}`) }).then((ok) => log('first ' + ok))
        await clock.advance(300, 10)
        void api.slip(list, null, { timeScale: 0.2, delay: 0.1, onStep: (i, p) => log(`b ${i} ${p}`) }).then((ok) => log('second ' + ok))
      },
      { frames: 200, step: 10 },
    )
  })

  it('error steps, delay, gap and clamps', async () => {
    await expectParity(
      fixture,
      (api, root, log) => {
        void api
          .slip(
            listOf(root),
            [
              { tool: 'a', label: 'a', ms: 700, state: 'error' },
              { tool: 'b', label: 'b', ms: 50 },
            ],
            { delay: 0.1, gap: 0.2, min: 0.3, max: 0.5, onStep: (i, p) => log(`${i} ${p}`) },
          )
          .then((ok) => log('slip ' + ok))
      },
      { frames: 100, step: 10 },
    )
  })

  it('reduced', async () => {
    await expectParity(fixture, (api, root, log) => void api.slip(listOf(root), STEPS, { onStep: (i, p) => log(`${i} ${p}`) }).then((ok) => log('slip ' + ok)), { frames: 3, reduced: true })
  })
})
