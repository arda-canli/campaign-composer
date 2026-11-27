import { afterEach, describe, expect, it, vi } from 'vitest'
import { liveStream, type LiveState } from './live'
import type { Snapshot } from './types'
import { FakeEventSource, installFakeEventSource } from '@/test/helpers'

const SNAPSHOT: Snapshot = {
  campaign_id: '0d3d2f1c-0000-4000-8000-000000000001',
  status: 'sending',
  version: 7,
  counts: {
    sms: { queued: 10, sending: 1, accepted: 20, delivered: 100, undelivered: 2, failed: 1, skipped: 3 },
    email: { queued: 0, sending: 0, accepted: 0, delivered: 0, undelivered: 0, failed: 0, skipped: 0 },
  },
  totals: { queued: 10, sending: 1, accepted: 20, delivered: 100, undelivered: 2, failed: 1, skipped: 3 },
  materialized_at: '2026-11-27T10:00:00Z',
  completed_at: null,
  pacing: { sms: { paused: false, paused_until: null }, email: { paused: false, paused_until: null } },
  at: '2026-11-27T10:01:00Z',
}

function setup() {
  installFakeEventSource()
  const snapshots: Snapshot[] = []
  const states: LiveState[] = []
  const handle = liveStream('camp 1', (s) => snapshots.push(s), (s) => states.push(s))
  expect(FakeEventSource.instances, 'liveStream opens exactly one EventSource').toHaveLength(1)
  const source = FakeEventSource.instances[0] as FakeEventSource
  return { handle, source, snapshots, states }
}

afterEach(() => vi.unstubAllGlobals())

describe('liveStream (row 3)', () => {
  it('opens the live route of the campaign and starts out connecting', () => {
    const { source, states } = setup()
    expect(source.url).toBe('/v1/campaigns/camp%201/live')
    expect(states).toEqual(['connecting'])
  })

  it('delivers typed snapshots from status events', () => {
    const { source, snapshots, states } = setup()
    source.open()
    source.emit('status', JSON.stringify(SNAPSHOT))
    source.emit('status', JSON.stringify({ ...SNAPSHOT, status: 'completed', completed_at: '2026-11-27T10:02:00Z' }))
    expect(snapshots).toEqual([SNAPSHOT, { ...SNAPSHOT, status: 'completed', completed_at: '2026-11-27T10:02:00Z' }])
    expect(states).toEqual(['connecting', 'open'])
  })

  it('delivers the pacing as sent: a jam with its end, and null when there is nothing to throttle', () => {
    const { source, snapshots } = setup()
    source.open()
    const jam: Snapshot = { ...SNAPSHOT, pacing: { sms: { paused: true, paused_until: '2026-11-27T10:01:30Z' }, email: { paused: false, paused_until: null } } }
    const idle: Snapshot = { ...SNAPSHOT, status: 'completed', pacing: null }
    source.emit('status', JSON.stringify(jam))
    source.emit('status', JSON.stringify(idle))
    expect(snapshots).toEqual([jam, idle])
  })

  it('does not take other event names for snapshots', () => {
    const { source, snapshots } = setup()
    source.open()
    source.emit('message', JSON.stringify(SNAPSHOT))
    expect(snapshots).toEqual([])
  })

  it('drops a status frame that is not JSON without ending the stream', () => {
    const { source, snapshots, states } = setup()
    source.open()
    source.emit('status', '{oops')
    source.emit('status', JSON.stringify(SNAPSHOT))
    expect(snapshots).toEqual([SNAPSHOT])
    expect(states).toEqual(['connecting', 'open'])
  })

  it('says "lost" on the third consecutive error and leaves reconnecting to the browser', () => {
    const { source, states } = setup()
    source.open()
    source.fail()
    source.fail()
    expect(states).toEqual(['connecting', 'open']) // two errors are a blip
    source.fail()
    expect(states).toEqual(['connecting', 'open', 'lost'])
    expect(source.closed).toBe(false) // the browser is still retrying; we do not give up for it
  })

  it('says "lost" only once however many errors follow', () => {
    const { source, states } = setup()
    for (let i = 0; i < 6; i++) source.fail()
    expect(states.filter((s) => s === 'lost')).toHaveLength(1)
  })

  it('counts only consecutive errors: a successful open or a snapshot starts the count again', () => {
    const { source, states } = setup()
    source.fail()
    source.fail()
    source.open() // reconnected
    source.fail()
    source.fail()
    source.emit('status', JSON.stringify(SNAPSHOT)) // data flowing again
    source.fail()
    source.fail()
    expect(states).not.toContain('lost')
  })

  it('recovers: after "lost", a reconnect reports "open" again', () => {
    const { source, states } = setup()
    source.fail()
    source.fail()
    source.fail()
    source.open()
    expect(states).toEqual(['connecting', 'lost', 'open'])
  })

  it('says "lost" at once when the browser gives up for good (the source is CLOSED)', () => {
    // A non-200 answer (a 401, a 404) closes an EventSource without retrying, so waiting for three errors would wait forever.
    const { source, states } = setup()
    source.failForGood()
    expect(states).toEqual(['connecting', 'lost'])
  })

  it('close() closes the source and silences every later callback', () => {
    const { handle, source, snapshots, states } = setup()
    source.open()
    handle.close()
    expect(source.closed).toBe(true)
    source.emit('status', JSON.stringify(SNAPSHOT))
    source.fail()
    source.fail()
    source.fail()
    expect(snapshots).toEqual([])
    expect(states).toEqual(['connecting', 'open'])
    expect(() => handle.close()).not.toThrow() // idempotent
  })
})
