import { describe, expect, it } from 'vitest'
import { newRun, reduceRun, type RunView } from '@/stores/composeRun'
import { ev } from '@/test/composeFixtures'
import { slipAside, slipRows, slipTitle } from './slip'

const play = (events: Parameters<typeof reduceRun>[1][]): RunView => events.reduce(reduceRun, newRun('brief', 'x', 0))

describe('slipRows (FE4 row 3: the slip says what the server counted)', () => {
  it('puts the count of an audience on the row of the count that made it, with the server\'s own number', () => {
    const run = play([
      ev.step(1, 'count_audience', 'start', { summary: 'city is İstanbul' }),
      ev.step(1, 'count_audience', 'done', { summary: 'city is İstanbul', ms: 180 }),
      ev.audience(1685, 1400, 1250),
    ])
    expect(slipRows(run, false)[0]).toMatchObject({ key: '1', label: 'city is İstanbul · 1,685 people', state: 'done', ms: 180 })
  })

  it('each count has its own number, a later one does not rewrite an earlier row', () => {
    const run = play([
      ev.step(1, 'count_audience', 'start'),
      ev.step(1, 'count_audience', 'done'),
      ev.audience(5000, 4000, 3500),
      ev.step(2, 'count_audience', 'start'),
      ev.step(2, 'count_audience', 'done'),
      ev.audience(1284, 1102, 968),
    ])
    expect(slipRows(run, false).map((r) => r.label.split(' · ').at(-1))).toEqual(['5,000 people', '1,284 people'])
  })

  it('a count that is still running, or that failed, has no number to show', () => {
    const run = play([ev.step(1, 'count_audience', 'start', { summary: 'x' }), ev.step(2, 'count_audience', 'start', { summary: 'y' }), ev.step(2, 'count_audience', 'error', { summary: 'y' })])
    expect(slipRows(run, false).map((r) => r.label)).toEqual(['x', 'y'])
  })

  it('leaves every other row as the server worded it, and does not change the run', () => {
    const run = play([ev.step(1, 'sample_audience', 'start', { summary: 'a rule' }), ev.step(1, 'sample_audience', 'done', { summary: 'a rule' }), ev.step(2, 'propose_campaign', 'start')])
    expect(slipRows(run, false).map((r) => r.label)).toEqual(['a rule', 'Propose campaign'])
    expect(run.slip[0]?.label).toBe('a rule')
  })

  it('is the same list while nothing has been counted', () => {
    const run = play([ev.step(1, 'sample_audience', 'start')])
    expect(slipRows(run, false)).toBe(run.slip)
  })
})

describe('slipRows: a run that is over has no call still running (FE4 row 7)', () => {
  it('a call the run ended on is drawn as waiting, neutral: stopping in the middle of a call leaves no spinner behind', () => {
    const run = play([ev.step(1, 'count_audience', 'start', { summary: 'x' }), ev.done('canceled')])
    expect(slipRows(run, true)).toEqual([{ key: '1', tool: 'count_audience', label: 'x', state: 'pending' }])
  })

  it('while the run goes on, a running call is running', () => {
    const run = play([ev.step(1, 'count_audience', 'start', { summary: 'x' })])
    expect(slipRows(run, false)[0]?.state).toBe('running')
  })

  it('a call that did finish keeps its own state, done or error, when the run is over', () => {
    const run = play([ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'done'), ev.step(2, 'sample_audience', 'start'), ev.step(2, 'sample_audience', 'error'), ev.done('failed')])
    expect(slipRows(run, true).map((r) => r.state)).toEqual(['done', 'error'])
  })
})

describe('slipAside: the head\'s right side', () => {
  it('has nothing to say before the first call', () => {
    expect(slipAside(play([ev.run()]))).toBe('')
  })

  it('counts the calls and the model turn they came in, against the turn budget', () => {
    const run = play([ev.step(1, 'count_audience', 'start', { turn: 1 }), ev.step(2, 'sample_audience', 'start', { turn: 1 }), ev.step(3, 'propose_campaign', 'start', { turn: 2 })])
    expect(slipAside(run)).toBe('3 calls · turn 2 of max 8')
  })

  it('one call is "1 call"', () => {
    expect(slipAside(play([ev.step(1, 'count_audience', 'start', { turn: 1 })]))).toBe('1 call · turn 1 of max 8')
  })
})

describe('slipTitle (FE4 row 9)', () => {
  it('names who made the calls: Claude, or the mock by its own name', () => {
    expect(slipTitle('Claude')).toBe('Claude · routing slip')
    expect(slipTitle('Mock LLM')).toBe('Mock LLM · routing slip')
  })

  it('is just a routing slip before the app has said who', () => {
    expect(slipTitle('The assistant')).toBe('Routing slip')
  })
})
