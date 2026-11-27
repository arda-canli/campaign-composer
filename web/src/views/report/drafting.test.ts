import { describe, expect, it } from 'vitest'
import { clockTime } from '@/utils/time'
import { composeRun, composeRuns } from '@/test/reportFixtures'
import { draftingOf } from './drafting'

// FE7 row 6: how the campaign was drafted, from the record of its compose runs: each run's kind, end, turns, repairs,
// tokens (cache reads as such) and duration, and the sentence the validation earns.

describe('FE7 row 6: draftingOf', () => {
  it('lists the runs oldest first, though the server lists them newest first, each with its kind named as a person would', () => {
    const d = draftingOf(composeRuns().runs)
    expect(d?.rows.map((r) => r.kind)).toEqual(['Brief', 'Answer', 'Refine'])
    expect(d?.rows.map((r) => r.startedAt)).toEqual(['2026-11-27T13:40:00Z', '2026-11-27T13:44:00Z', '2026-11-27T13:52:10Z'])
  })

  it('says how each run ended in words, and a failed run with its code', () => {
    const d = draftingOf([
      composeRun({ end: 'failed', failure_code: 'max_turns' }),
      composeRun({ end: 'canceled' }),
      composeRun({ end: 'question' }),
      composeRun({ end: 'proposed' }),
    ])
    expect(d?.rows.map((r) => r.end)).toEqual(['drafted a proposal', 'asked a question', 'stopped by the marketer', 'failed · max_turns'])
  })

  it('a run that failed without a code is just failed', () => {
    expect(draftingOf([composeRun({ end: 'failed', failure_code: null })])?.rows[0]?.end).toBe('failed')
  })

  it('shows turns, repairs and every kind of token, the cache reads as such', () => {
    const [brief, , refine] = draftingOf(composeRuns().runs)!.rows
    expect(brief).toMatchObject({ turns: 2, repairs: 0, input: 5210, output: 1034, cacheRead: 4800, cacheWrite: 0, by: 'Elif K.' })
    expect(refine).toMatchObject({ turns: 2, repairs: 1, input: 1900, output: 700, cacheRead: 5200 })
  })

  it('times a run from its start to its end', () => {
    expect(draftingOf(composeRuns().runs)?.rows.map((r) => r.duration)).toEqual(['4.1 s', '7.5 s', '6.2 s'])
  })

  it('says the proposals were validated, and how many repairs that took', () => {
    expect(draftingOf(composeRuns().runs)?.sentence).toBe('Every proposal was validated by the backend before it was saved; 1 repair was needed.')
    expect(draftingOf([composeRun({ repairs: 3 }), composeRun({ repairs: 2 })])?.sentence).toBe('Every proposal was validated by the backend before it was saved; 5 repairs were needed.')
    expect(draftingOf([composeRun({ repairs: 0 })])?.sentence).toBe('Every proposal was validated by the backend before it was saved; no repairs were needed.')
  })

  it('adds the runs up in a line, by name: runs, turns, tokens in and out, and what the cache served', () => {
    expect(draftingOf(composeRuns().runs)?.totals).toBe('3 runs · 7 turns · 12,320 tokens in · 2,768 out · 14,800 read from the cache')
    expect(draftingOf([composeRun()])?.totals).toBe('1 run · 4 turns · 5,210 tokens in · 1,034 out · 4,800 read from the cache')
  })

  it('has nothing to say for a campaign nobody asked Claude about: the screen says it was written by hand', () => {
    expect(draftingOf([])).toBeNull()
  })

  it('starts each row at the clock time the run started', () => {
    expect(clockTime(draftingOf(composeRuns().runs)!.rows[0]!.startedAt)).toBe(clockTime('2026-11-27T13:40:00Z'))
  })
})
