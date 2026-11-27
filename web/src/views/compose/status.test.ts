import { describe, expect, it } from 'vitest'
import type { ComposeEvent } from '@/api'
import { newRun, reduceRun, type RunView } from '@/stores/composeRun'
import { ev } from '@/test/composeFixtures'
import { runStatus } from './status'

const play = (events: ComposeEvent[]): RunView => events.reduce(reduceRun, newRun('brief', 'x', 0))
const status = (events: ComposeEvent[], who: 'Claude' | 'Mock LLM' = 'Claude', stopping = false) => runStatus(play(events), who, stopping)

describe('runStatus: the line next to the Stop button says what the run is doing (frame 01)', () => {
  it('before the stream has said which run it is', () => {
    expect(status([])).toBe('Starting…')
  })

  it('stopping, whatever else is going on', () => {
    expect(status([ev.run(), ev.step(1, 'count_audience', 'start')], 'Claude', true)).toBe('Stopping…')
  })

  it('each tool while it runs', () => {
    expect(status([ev.run(), ev.step(1, 'count_audience', 'start')])).toBe('Counting the audience.')
    expect(status([ev.run(), ev.step(1, 'sample_audience', 'start')])).toBe('Sampling the audience.')
    expect(status([ev.run(), ev.step(1, 'find_customer', 'start')])).toBe('Looking up a customer.')
  })

  it('writing: the proposal, then the SMS, then the email, in the name of whoever is writing', () => {
    const base = [ev.run(), ev.step(1, 'propose_campaign', 'start')]
    expect(status(base)).toBe('Claude is writing the proposal.')
    expect(status([...base, ev.draft('sms_body', 'Selam')])).toBe('Claude is writing the SMS.')
    expect(status([...base, ev.draft('sms_body', 'Selam'), ev.draft('email_subject', 'Ko')], 'Mock LLM')).toBe('Mock LLM is writing the email.')
  })

  it('between calls, and after a draft that did not pass', () => {
    expect(status([ev.run(), ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'done')])).toBe('Claude is working on the next step.')
    expect(status([ev.run(), ev.step(1, 'propose_campaign', 'start'), ev.step(1, 'propose_campaign', 'error'), ev.validation(false, 1, [])], 'Mock LLM')).toBe('Mock LLM is repairing the draft.')
  })

  it('a run that has said who it is and nothing else yet', () => {
    expect(status([ev.run()])).toBe('Claude is reading your request.')
  })
})
