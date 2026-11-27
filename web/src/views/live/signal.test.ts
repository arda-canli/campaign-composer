import { describe, expect, it } from 'vitest'
import type { Counts } from '@/api'
import { channelCounts } from '@/test/fixtures'
import { paused, running } from '@/test/liveFixtures'
import { clockTime, clockTimeMs } from '@/utils/time'
import { signalOf, type SignalInput } from './signal'

// FE6 row 3: the line above the numbers that says, in words, what the press is doing right now.

const GATES = { sms: 100, email: 100 }
const sig = (over: Partial<SignalInput> = {}, counts: Counts = channelCounts({ queued: 50, delivered: 10 }, { queued: 20, delivered: 5 })) =>
  signalOf({ status: 'sending', counts, pacing: { sms: running, email: running }, channels: ['sms', 'email'], gates: GATES, finishedAt: null, ...over })

describe('FE6 row 3: the signal line', () => {
  it('while the messages are still being queued, says the press has not started', () => {
    expect(sig({ status: 'approving' }, channelCounts())).toMatchObject({ phase: 'ready', lead: 'Approved.', rest: 'The messages are being queued; the press starts as soon as they are.' })
  })

  it('while sending, names the gate of each channel and the consent re-check', () => {
    expect(sig()).toEqual({ phase: 'sending', lead: 'Sending.', rest: 'SMS up to 100/s · email up to 100/s. Consent is re-checked right before each send.' })
  })

  it('names only the channels the campaign uses, and each one\'s own gate', () => {
    expect(sig({ channels: ['email'], gates: { sms: 100, email: 80 } }).rest).toBe('Email up to 80/s. Consent is re-checked right before each send.')
  })

  it('without the gates (the app has not answered yet) still says what it can', () => {
    expect(sig({ gates: null }).rest).toBe('Consent is re-checked right before each send.')
  })

  it('a paused channel is the lead: why, until when, and that the other channel keeps going', () => {
    const until = '2026-11-27T14:02:07.120Z'
    expect(sig({ pacing: { sms: paused(until), email: running } })).toEqual({
      phase: 'paused',
      lead: 'SMS paused · the provider asked us to slow down (429).',
      rest: `The whole SMS channel waits until ${clockTimeMs(until)}. Email keeps going.`,
    })
  })

  it('both channels paused', () => {
    const s = sig({ pacing: { sms: paused('2026-11-27T14:02:07Z'), email: paused('2026-11-27T14:02:08Z') } })
    expect(s).toMatchObject({ phase: 'paused', lead: 'SMS and email paused · the provider asked us to slow down (429).', rest: 'Both channels wait.' })
  })

  it('does not say the other channel keeps going when it is not sending', () => {
    const counts = channelCounts({ queued: 5 }, { delivered: 10 })
    expect(sig({ pacing: { sms: paused('2026-11-27T14:02:07Z'), email: running } }, counts).rest).not.toContain('keeps going')
    expect(sig({ channels: ['sms'], pacing: { sms: paused('2026-11-27T14:02:07Z') } }).rest).not.toContain('keeps going')
  })

  it('when everything has been handed to the providers, says it waits for the last reports', () => {
    expect(sig({}, channelCounts({ accepted: 3, delivered: 10 }, { accepted: 1, delivered: 5 }))).toEqual({
      phase: 'sending',
      lead: 'Everything is with the providers.',
      rest: 'Waiting for the last delivery reports.',
    })
  })

  it('keeps saying it is sending while anything is still queued or in flight, accepted messages or not', () => {
    expect(sig({}, channelCounts({ accepted: 3, delivered: 10 }, { queued: 1, accepted: 1 })).lead).toBe('Sending.')
    expect(sig({}, channelCounts({ sending: 1, accepted: 3 }, { accepted: 1 })).lead).toBe('Sending.')
  })

  it('does not claim to wait for reports when none is outstanding', () => {
    expect(sig({}, channelCounts({ delivered: 10 }, { delivered: 5 })).lead).toBe('Sending.')
  })

  it('a pause on a channel the campaign does not use is not its news', () => {
    expect(sig({ channels: ['email'], pacing: { sms: paused('2026-11-27T14:02:07Z'), email: running } }).phase).toBe('sending')
  })

  it('a finished campaign says when it finished and that every message has one final state', () => {
    const at = '2026-11-27T14:02:20Z'
    expect(sig({ status: 'completed', finishedAt: at, pacing: null }, channelCounts({ delivered: 10 }))).toEqual({
      phase: 'done',
      lead: `Finished at ${clockTime(at)}.`,
      rest: 'Every message has one final state.',
    })
  })

  it('a failed campaign says the press stopped and that nothing more was sent', () => {
    expect(sig({ status: 'failed', pacing: null })).toEqual({ phase: 'failed', lead: 'The press stopped.', rest: 'Nothing more was sent.' })
  })
})
