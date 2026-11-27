// The routing slip in follow mode (FE2c row 1): the rows are the server's `step` events and
// nothing else. The replay path (slip.test.ts, with its frame-by-frame comparison against the
// approved source) is untouched; these tests only cover what follow adds.
import { describe, expect, it } from 'vitest'
import { slipFollow, type SlipFollower, type SlipRow } from './slip'
import { html, req, useAnimationRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()
const anim = useAnimationRecorder()

const LIST = '<ol class="dp-slip__rows" aria-label="Claude\'s tool calls"></ol>'

function rig() {
  const list = html(LIST).querySelector<HTMLElement>('.dp-slip__rows')!
  const follower: SlipFollower = slipFollow(list)
  return { list, follower }
}

const row = (key: string, state: SlipRow['state'], more: Partial<SlipRow> = {}): SlipRow => ({
  key,
  tool: 'count_audience',
  label: 'Count audience: 1,284',
  state,
  ...more,
})
const rowsOf = (list: HTMLElement) => [...list.querySelectorAll<HTMLElement>('.dp-slip__row')]
const states = (list: HTMLElement) => rowsOf(list).map((r) => r.getAttribute('data-state'))
const times = (list: HTMLElement) => rowsOf(list).map((r) => r.querySelector('.dp-slip__time')?.textContent)
const stamps = (list: HTMLElement) => rowsOf(list).map((r) => r.querySelector('.dp-slip__stamp')?.textContent)
const stampAnimations = () => anim.calls.filter((c) => c.el.classList.contains('dp-slip__stamp'))
const rowAnimations = () => anim.calls.filter((c) => c.el.classList.contains('dp-slip__row'))

describe('slip follow: rows appear when the server says so (row 1)', () => {
  it('an empty list shows no rows, and a row appears only when the list gets it', () => {
    const { list, follower } = rig()
    follower.sync([])
    expect(rowsOf(list)).toHaveLength(0)
    follower.sync([row('1', 'running')])
    expect(rowsOf(list)).toHaveLength(1)
    follower.sync([row('1', 'running'), row('2', 'pending')])
    expect(rowsOf(list)).toHaveLength(2)
  })

  it('draws the same row as the replay: hole, tool and label, time, stamp', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'done', { ms: 200 })], { instant: true })
    const li = req(rowsOf(list)[0], 'the row')
    expect([...li.children].map((c) => c.className)).toEqual(['dp-slip__hole', 'dp-slip__body', 'dp-slip__time', 'dp-slip__stamp'])
    expect(req(li.querySelector('.dp-slip__hole')).getAttribute('aria-hidden')).toBe('true')
    expect(req(li.querySelector('.dp-slip__stamp')).getAttribute('aria-hidden')).toBe('true')
    expect(req(li.querySelector('code.dp-slip__tool')).textContent).toBe('count_audience')
    expect(req(li.querySelector('.dp-slip__label')).textContent).toBe('Count audience: 1,284')
    expect(li.getAttribute('data-ms')).toBe('200')
  })

  it('a new row enters with a mechanical flick (the mock\'s step easing), but the rows of the first sync do not animate', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'done', { ms: 100 })], { instant: true })
    expect(anim.calls).toHaveLength(0)
    follower.sync([row('1', 'done', { ms: 100 }), row('2', 'running')])
    const entries = rowAnimations()
    expect(entries).toHaveLength(1)
    expect(entries[0]?.el).toBe(rowsOf(list)[1])
    expect(entries[0]?.options.easing).toBe('steps(3, end)')
  })

  it('keeps the same row element across updates, so nothing flickers', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'running')])
    const li = req(rowsOf(list)[0], 'the row')
    follower.sync([row('1', 'done', { ms: 300 }), row('2', 'running')])
    expect(rowsOf(list)[0]).toBe(li)
  })

  it('a list that is not an extension (a new run) drops the rows from the first difference on', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'done', { ms: 1 }), row('2', 'done', { ms: 1 }), row('3', 'running')])
    const first = req(rowsOf(list)[0], 'the first row')
    follower.sync([row('1', 'done', { ms: 1 }), row('x', 'running', { tool: 'propose_campaign', label: 'Propose' })])
    expect(rowsOf(list)).toHaveLength(2)
    expect(rowsOf(list)[0]).toBe(first)
    expect(req(rowsOf(list)[1], 'the second row').querySelector('code')?.textContent).toBe('propose_campaign')
    follower.sync([])
    expect(rowsOf(list)).toHaveLength(0)
  })
})

describe('slip follow: a row changes only when its state does (row 1)', () => {
  it('pending, running and done are exactly the state it was given, in order', () => {
    const { list, follower } = rig()
    const seen: Array<string | null> = []
    for (const state of ['pending', 'running', 'done'] as const) {
      follower.sync([row('1', state, state === 'done' ? { ms: 250 } : {})])
      seen.push(states(list)[0]!)
    }
    expect(seen).toEqual(['pending', 'running', 'done'])
  })

  it('a running row stays running however long it takes: nothing in the slip moves it on by itself', async () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'done', { ms: 100 }), row('2', 'running')])
    anim.calls.length = 0
    await env.clock.advance(30_000, 50)
    expect(states(list)).toEqual(['done', 'running'])
    expect(times(list)[1]).toBe('') // no invented time while it runs
    expect(stampAnimations()).toHaveLength(0)
    expect(env.clock.pending).toBe(0) // it does not even wait for a frame
  })

  it('done shows the real ms and stamps in; running does not stamp', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'running')])
    expect(stampAnimations()).toHaveLength(0)
    follower.sync([row('1', 'done', { ms: 6100 })])
    expect(times(list)).toEqual(['6.1 s'])
    expect(req(rowsOf(list)[0], 'the row').getAttribute('data-ms')).toBe('6100')
    const stamp = stampAnimations()
    expect(stamp).toHaveLength(1)
    expect(stamp[0]?.el).toBe(rowsOf(list)[0]?.querySelector('.dp-slip__stamp'))
    // The replay's stamp: lands big and settles in two hard steps.
    expect(stamp[0]?.frames).toEqual([{ scale: '1.7', opacity: 0 }, { scale: '1', opacity: 0.9 }])
    expect(stamp[0]?.options).toMatchObject({ duration: 140, easing: 'steps(2, end)' })
  })

  it.each([
    [0, '0 ms'],
    [300, '300 ms'],
    [999, '999 ms'],
    [1000, '1.0 s'],
    [6100, '6.1 s'],
  ])('shows %i ms as %s, like the replay', (ms, text) => {
    const { list, follower } = rig()
    follower.sync([row('1', 'done', { ms })])
    expect(times(list)).toEqual([text])
  })

  it('a row that is done without a duration shows no time', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'done')])
    expect(times(list)).toEqual([''])
    expect(req(rowsOf(list)[0], 'the row').hasAttribute('data-ms')).toBe(false)
  })

  it('an error row has the error state and the failed stamp, with its time, and it stamps in', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'running')])
    follower.sync([row('1', 'error', { ms: 450 })])
    expect(states(list)).toEqual(['error'])
    expect(stamps(list)).toEqual(['failed'])
    expect(times(list)).toEqual(['450 ms'])
    expect(stampAnimations()).toHaveLength(1)
  })

  it('a stamp word of its own replaces done and failed', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'running', { tool: 'propose_campaign' }), row('2', 'running')])
    follower.sync([row('1', 'done', { tool: 'propose_campaign', ms: 6100, stamp: 'valid' }), row('2', 'error', { ms: 5, stamp: 'refused' })])
    expect(stamps(list)).toEqual(['valid', 'refused'])
  })

  it('an unchanged row is left alone: no write, no animation', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'done', { ms: 300 })])
    anim.calls.length = 0
    const li = req(rowsOf(list)[0], 'the row')
    const html0 = li.outerHTML
    follower.sync([row('1', 'done', { ms: 300 })])
    expect(li.outerHTML).toBe(html0)
    expect(anim.calls).toHaveLength(0)
  })

  it('a new label (the summary arrives with the done event) updates the text without animating', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'running', { label: 'Counting the audience' })])
    anim.calls.length = 0
    follower.sync([row('1', 'running', { label: 'Count audience: 1,284' })])
    expect(list.querySelector('.dp-slip__label')?.textContent).toBe('Count audience: 1,284')
    expect(anim.calls).toHaveLength(0)
  })

  it('notices a row the store changed in place, since a reactive list is mutated, not replaced', () => {
    const { list, follower } = rig()
    const live = row('1', 'running')
    follower.sync([live])
    live.state = 'done' // the same object, as a Pinia store would change it
    live.ms = 320
    follower.sync([live])
    expect(states(list)).toEqual(['done'])
    expect(stampAnimations()).toHaveLength(1)
    follower.sync([live])
    expect(stampAnimations()).toHaveLength(1) // and only once
  })

  it('a row that arrives already done (its start event was never seen) is stamped when it arrives', () => {
    const { list, follower } = rig()
    follower.sync([])
    follower.sync([row('1', 'done', { ms: 80 })])
    expect(states(list)).toEqual(['done'])
    expect(stampAnimations()).toHaveLength(1)
  })
})

describe('slip follow: what a screen reader gets (row 1)', () => {
  const said = (list: HTMLElement) => rowsOf(list).map((r) => r.querySelector('.dp-slip__body .dp-sr')?.textContent)

  it('says the state in words, since the hole and the stamp are drawings', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'pending'), row('2', 'running'), row('3', 'done', { ms: 5 }), row('4', 'error', { ms: 5 })])
    expect(said(list)).toEqual([', waiting', ', running', ', done', ', failed'])
    follower.sync([row('1', 'running'), row('2', 'done', { ms: 9 }), row('3', 'done', { ms: 5 }), row('4', 'error', { ms: 5 })])
    expect(said(list)).toEqual([', running', ', done', ', done', ', failed'])
  })

  it('marks the list busy while any row is waiting or running', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'running')])
    expect(list.getAttribute('aria-busy')).toBe('true')
    follower.sync([row('1', 'done', { ms: 1 }), row('2', 'pending')])
    expect(list.getAttribute('aria-busy')).toBe('true')
    follower.sync([row('1', 'done', { ms: 1 }), row('2', 'done', { ms: 1 })])
    expect(list.hasAttribute('aria-busy')).toBe(false)
    follower.sync([])
    expect(list.hasAttribute('aria-busy')).toBe(false)
  })
})

describe('slip follow: reduced motion and teardown (row 1)', () => {
  it('under reduced motion the states still follow, with no animation at all', () => {
    setReduced()
    const { list, follower } = rig()
    follower.sync([row('1', 'running')])
    follower.sync([row('1', 'done', { ms: 700 }), row('2', 'running')])
    expect(states(list)).toEqual(['done', 'running'])
    expect(times(list)).toEqual(['700 ms', ''])
    expect(anim.calls).toHaveLength(0)
  })

  it('after destroy a late sync changes nothing and animates nothing', () => {
    const { list, follower } = rig()
    follower.sync([row('1', 'running')])
    follower.destroy()
    anim.calls.length = 0
    follower.sync([row('1', 'done', { ms: 10 }), row('2', 'running')])
    expect(states(list)).toEqual(['running'])
    expect(anim.calls).toHaveLength(0)
  })

  it('a missing list gives a follower that does nothing', () => {
    const f = slipFollow(null)
    expect(() => {
      f.sync([row('1', 'running')])
      f.destroy()
    }).not.toThrow()
  })
})
