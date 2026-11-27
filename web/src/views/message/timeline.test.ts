import { describe, expect, it } from 'vitest'
import { attempt, messageDetail } from '@/test/liveFixtures'
import { consentOf, receiptOf } from './timeline'

// FE6 row 8: one message's receipt, in time order, made only of what the record says: when it was queued, each
// attempt with the outcome the server worded, the provider's answer, the delivery reports it received, and how
// it ended. A time that is worked out is a sum of two times the server gave.

const rows = (d = messageDetail()) => receiptOf(d).rows.map((r) => [r.kind, r.at, r.text, r.tone])

describe('FE6 row 8: the receipt of a message that was retried after a 503', () => {
  it('runs in time order: queued, each attempt and its result, the provider\'s answer, the delivery report', () => {
    expect(rows()).toEqual([
      ['event', '2026-11-27T14:02:07.120Z', 'queued', ''],
      ['attempt', '2026-11-27T14:02:07.125Z', 'sending · attempt 1', ''],
      ['event', '2026-11-27T14:02:07.211Z', 'Service unavailable (HTTP 503)', 'err'],
      ['sub', null, 'HTTP 503 · 86 ms', ''],
      ['sub', null, 'the next attempt started 800 ms later', ''],
      ['attempt', '2026-11-27T14:02:08.011Z', 'sending · attempt 2', ''],
      ['event', '2026-11-27T14:02:08.095Z', 'Accepted', 'ok'],
      ['sub', null, 'HTTP 202 · 84 ms', ''],
      ['event', '2026-11-27T14:02:08.095Z', 'accepted · provider id sms_01JD7QK4X', ''],
      ['event', '2026-11-27T14:02:09.640Z', 'delivered · event evt_01JD7R2M', 'ok'],
      ['sub', null, 'signature verified · applied once', ''],
    ])
  })

  it('says the retry reuses the key: the second attempt, and only it, carries the same Idempotency-Key', () => {
    const attempts = receiptOf(messageDetail()).rows.filter((r) => r.kind === 'attempt')
    expect(attempts.map((a) => [a.attempt, a.sameKey])).toEqual([[1, false], [2, true]])
  })

  it('totals what the provider did: one send, two attempts, no replay', () => {
    expect(receiptOf(messageDetail()).totals).toEqual([
      { label: 'provider sends', value: '1' },
      { label: 'attempts', value: '2' },
      { label: 'replays', value: '0' },
    ])
  })
})

describe('FE6 row 8: a lost acknowledgement, replayed', () => {
  const lost = () =>
    messageDetail({
      channel: 'email',
      attempts: 2,
      attempt_log: [
        attempt(1, { outcome: 'timeout', http_status: null, label: 'Timed out: no answer in time', started_at: '2026-11-27T14:02:11.375Z', duration_ms: 2000 }),
        attempt(2, { outcome: 'replayed', http_status: 202, label: 'Replayed: the service had already accepted this key', started_at: '2026-11-27T14:02:13.975Z', duration_ms: 76 }),
      ],
      accepted_at: '2026-11-27T14:02:11.452Z',
      events: [{ event_id: 'evt_01JD7S9Q', status: 'delivered', outcome: 'applied', occurred_at: '2026-11-27T14:02:15.206Z', received_at: '2026-11-27T14:02:15.208Z' }],
    })

  it('says the service had already accepted the key, and that nothing was sent again', () => {
    const r = rows(lost())
    expect(r).toContainEqual(['event', '2026-11-27T14:02:14.051Z', 'Replayed: the service had already accepted this key', 'ok'])
    expect(r).toContainEqual(['sub', null, 'the service answered from what it stored: nothing was sent again', ''])
  })

  it('a call that never got an answer has no status to show, only how long it waited', () => {
    expect(rows(lost())).toContainEqual(['sub', null, '2.0 s', ''])
  })

  it('counts the replay apart: one send, two attempts, one replay', () => {
    expect(receiptOf(lost()).totals).toEqual([
      { label: 'provider sends', value: '0' },
      { label: 'attempts', value: '2' },
      { label: 'replays', value: '1' },
    ])
  })
})

// FE7 row 8: in the lost-acknowledgement case the provider's own accepted_at falls inside attempt 1, before that
// attempt's answer came back (or did not). The receipt is in strict time order, and says so.
describe('FE7 row 8: a message accepted during an attempt whose answer was lost', () => {
  const lostAck = (outcome: 'timeout' | 'unavailable' = 'unavailable') =>
    messageDetail({
      attempts: 2,
      accepted_at: '2026-11-27T14:02:11.452Z',
      attempt_log: [
        outcome === 'unavailable'
          ? attempt(1, { outcome: 'unavailable', http_status: 503, label: 'Service unavailable (HTTP 503)', started_at: '2026-11-27T14:02:11.375Z', duration_ms: 90 })
          : attempt(1, { outcome: 'timeout', http_status: null, label: 'Timed out: no answer in time', started_at: '2026-11-27T14:02:11.375Z', duration_ms: 2000 }),
        attempt(2, { outcome: 'replayed', http_status: 202, label: 'Replayed: the service had already accepted this key', started_at: '2026-11-27T14:02:13.975Z', duration_ms: 76 }),
      ],
      events: [{ event_id: 'evt_01JD7S9Q', status: 'delivered', outcome: 'applied', occurred_at: '2026-11-27T14:02:15.206Z', received_at: '2026-11-27T14:02:15.208Z' }],
    })

  it('reads: attempt 1, accepted (its answer lost), the 503, attempt 2 with the same key, replayed', () => {
    expect(rows(lostAck())).toEqual([
      ['event', '2026-11-27T14:02:07.120Z', 'queued', ''],
      ['attempt', '2026-11-27T14:02:11.375Z', 'sending · attempt 1', ''],
      ['event', '2026-11-27T14:02:11.452Z', 'accepted by the service; its answer was lost · provider id sms_01JD7QK4X', ''],
      ['event', '2026-11-27T14:02:11.465Z', 'Service unavailable (HTTP 503)', 'err'],
      ['sub', null, 'HTTP 503 · 90 ms', ''],
      ['sub', null, 'the next attempt started 2.5 s later', ''],
      ['attempt', '2026-11-27T14:02:13.975Z', 'sending · attempt 2', ''],
      ['event', '2026-11-27T14:02:14.051Z', 'Replayed: the service had already accepted this key', 'ok'],
      ['sub', null, 'HTTP 202 · 76 ms', ''],
      ['sub', null, 'the service answered from what it stored: nothing was sent again', ''],
      ['event', '2026-11-27T14:02:15.206Z', 'delivered · event evt_01JD7S9Q', 'ok'],
      ['sub', null, 'signature verified · applied once', ''],
    ])
  })

  it('every row that has a time is in time order, whatever the attempt that answered did', () => {
    const times = receiptOf(lostAck('timeout')).rows.flatMap((r) => (r.at ? [Date.parse(r.at)] : []))
    expect(times).toEqual([...times].sort((a, b) => a - b))
    const timedOut = rows(lostAck('timeout'))
    expect(timedOut.findIndex((r) => String(r[2]).startsWith('accepted by the service'))).toBeLessThan(timedOut.findIndex((r) => r[2] === 'Timed out: no answer in time'))
  })

  it('keeps the plain "accepted" row when the attempt that was running answered 202', () => {
    const r = rows(messageDetail())
    expect(r).toContainEqual(['event', '2026-11-27T14:02:08.095Z', 'accepted · provider id sms_01JD7QK4X', ''])
    expect(r.some((x) => String(x[2]).includes('its answer was lost'))).toBe(false)
  })

  it('an acceptance at the very moment a failed answer came back still counts as inside that attempt', () => {
    const d = messageDetail({
      accepted_at: '2026-11-27T14:02:11.465Z',
      attempt_log: [attempt(1, { outcome: 'unavailable', http_status: 503, label: 'Service unavailable (HTTP 503)', started_at: '2026-11-27T14:02:11.375Z', duration_ms: 90 })],
    })
    const r = rows(d).map((x) => x[2])
    expect(r.some((x) => String(x).startsWith('accepted by the service; its answer was lost'))).toBe(true)
  })

  it('the service stores a message before it answers, so on the very same millisecond the acceptance comes before the answer', () => {
    // As the real stack stamps it: the provider's acceptance and the end of the failed call are one instant.
    const d = messageDetail({
      accepted_at: '2026-11-27T14:02:11.465Z',
      attempt_log: [attempt(1, { outcome: 'unavailable', http_status: 503, label: 'Service unavailable (HTTP 503)', started_at: '2026-11-27T14:02:11.375Z', duration_ms: 90 })],
    })
    const r = rows(d).map((x) => String(x[2]))
    expect(r.findIndex((x) => x.startsWith('accepted by the service; its answer was lost'))).toBeLessThan(r.indexOf('Service unavailable (HTTP 503)'))
    expect(r.indexOf('sending · attempt 1')).toBeLessThan(r.findIndex((x) => x.startsWith('accepted by the service')))
  })

  it('does not call a message lost when it was accepted outside every attempt', () => {
    const d = messageDetail({ accepted_at: '2026-11-27T14:02:12.000Z', attempt_log: [attempt(1, { outcome: 'unavailable', http_status: 503, label: 'Service unavailable (HTTP 503)', started_at: '2026-11-27T14:02:07.000Z', duration_ms: 90 })] })
    expect(rows(d).some((x) => String(x[2]).includes('its answer was lost'))).toBe(false)
  })

  it('a row with no time stays under the row it explains: a closing row with no finish time comes last', () => {
    const d = messageDetail({ state: 'skipped', attempts: 0, error_code: 'consent_revoked', accepted_at: null, provider_message_id: null, events: [], attempt_log: [], finished_at: null })
    expect(rows(d).map((r) => r[2])).toEqual(['queued', 'skipped before any send: consent withdrawn', 'no provider call · not retried'])
  })
})

describe('FE6 row 8: other ends', () => {
  it('a message rejected for good shows the rejection and how it ended, with no provider send', () => {
    const failed = messageDetail({
      state: 'failed',
      attempts: 1,
      error_code: 'invalid_recipient',
      error_detail: 'the number +90544*****31 is not valid',
      accepted_at: null,
      provider_message_id: null,
      events: [],
      finished_at: '2026-11-27T14:02:07.300Z',
      attempt_log: [attempt(1, { outcome: 'rejected', http_status: 422, error_code: 'invalid_recipient', label: 'Rejected: Invalid phone number or email address', duration_ms: 41 })],
    })
    const r = rows(failed)
    expect(r).toContainEqual(['event', '2026-11-27T14:02:07.166Z', 'Rejected: Invalid phone number or email address', 'err'])
    expect(r).toContainEqual(['sub', null, 'HTTP 422 · invalid_recipient · 41 ms', ''])
    expect(r.at(-2)).toEqual(['event', '2026-11-27T14:02:07.300Z', 'failed · invalid_recipient', 'err'])
    expect(r.at(-1)).toEqual(['sub', null, 'the number +90544*****31 is not valid', ''])
    expect(receiptOf(failed).totals[0]).toEqual({ label: 'provider sends', value: '0' })
    expect(r.some((x) => String(x[2]).startsWith('accepted'))).toBe(false)
  })

  it('a message skipped for consent says it was skipped before any send, with no attempt and no retry (frame 07)', () => {
    const skipped = messageDetail({
      state: 'skipped',
      attempts: 0,
      error_code: 'consent_revoked',
      accepted_at: null,
      provider_message_id: null,
      events: [],
      attempt_log: [],
      finished_at: '2026-11-27T14:02:08.370Z',
    })
    expect(rows(skipped)).toEqual([
      ['event', '2026-11-27T14:02:07.120Z', 'queued', ''],
      ['event', '2026-11-27T14:02:08.370Z', 'skipped before any send: consent withdrawn', 'err'],
      ['sub', null, 'no provider call · not retried', ''],
    ])
    expect(receiptOf(skipped).totals).toEqual([
      { label: 'provider sends', value: '0' },
      { label: 'attempts', value: '0' },
    ])
    expect(receiptOf(skipped).unrecorded).toBe(false)
  })

  it('an undelivered report is shown as one, and a late report as one that was not applied', () => {
    const d = messageDetail({
      state: 'undelivered',
      error_code: '30003',
      events: [
        { event_id: 'evt_1', status: 'undelivered', outcome: 'applied', occurred_at: '2026-11-27T14:02:10.000Z', received_at: '2026-11-27T14:02:10.010Z' },
        { event_id: 'evt_2', status: 'delivered', outcome: 'stale', occurred_at: '2026-11-27T14:02:11.000Z', received_at: '2026-11-27T14:02:11.010Z' },
      ],
    })
    const r = rows(d)
    expect(r).toContainEqual(['event', '2026-11-27T14:02:10.000Z', 'undelivered · event evt_1', 'err'])
    expect(r).toContainEqual(['sub', null, 'signature verified · applied once', ''])
    expect(r).toContainEqual(['event', '2026-11-27T14:02:11.000Z', 'delivered · event evt_2', ''])
    expect(r).toContainEqual(['sub', null, 'signature verified · arrived after the message had finished, so it changed nothing', ''])
  })

  it('a report the reconciler applied says so, and does not claim a verified signature', () => {
    const d = messageDetail({
      events: [
        { event_id: 'reconcile:0d3d2f1c-0000-4000-8000-000000000009:delivered', status: 'delivered', outcome: 'applied', occurred_at: '2026-11-27T14:05:10.000Z', received_at: '2026-11-27T14:05:10.010Z' },
      ],
    })
    const r = rows(d)
    expect(r).toContainEqual(['sub', null, 'found by the reconciler: no callback came, so the service was asked · applied once', ''])
    expect(r.some((row) => String(row[2]).includes('signature verified'))).toBe(false)
  })

  it('a report that changed nothing does not explain how the message ended: the message still gets its closing row', () => {
    const d = messageDetail({
      state: 'undelivered',
      error_code: '30005',
      events: [{ event_id: 'evt_9', status: 'undelivered', outcome: 'stale', occurred_at: '2026-11-27T14:02:11.000Z', received_at: '2026-11-27T14:02:11.010Z' }],
      finished_at: '2026-11-27T14:02:10.000Z',
    })
    // In time order the message finished (10.000) before the report that changed nothing arrived (11.000).
    const r = rows(d)
    const closing = r.findIndex((x) => x[2] === 'undelivered · 30005')
    expect(r[closing]).toEqual(['event', '2026-11-27T14:02:10.000Z', 'undelivered · 30005', 'err'])
    expect(r[closing + 1]).toEqual(['event', '2026-11-27T14:02:11.000Z', 'undelivered · event evt_9', ''])
  })

  it('a delivered message with no report on record closes in the success colour', () => {
    const d = messageDetail({ events: [], finished_at: '2026-11-27T14:02:10.000Z' })
    expect(rows(d).at(-1)).toEqual(['event', '2026-11-27T14:02:10.000Z', 'delivered', 'ok'])
  })

  it('a message still waiting has just its first row and no totals of sends', () => {
    const waiting = messageDetail({ state: 'queued', attempts: 0, attempt_log: [], accepted_at: null, provider_message_id: null, events: [], finished_at: null })
    expect(rows(waiting)).toEqual([['event', '2026-11-27T14:02:07.120Z', 'queued', '']])
    expect(receiptOf(waiting).totals).toEqual([
      { label: 'provider sends', value: '0' },
      { label: 'attempts', value: '0' },
    ])
  })

  it('a message that ended some other way gets its closing row with the code the server recorded', () => {
    const d = messageDetail({ state: 'failed', attempts: 6, error_code: 'too_many_tries', error_detail: null, events: [], accepted_at: null, provider_message_id: null, finished_at: '2026-11-27T14:02:30.000Z' })
    expect(rows(d).at(-1)).toEqual(['event', '2026-11-27T14:02:30.000Z', 'failed · too_many_tries', 'err'])
  })

  it('a message sent before attempts were recorded says so, and shows the counter it has', () => {
    const old = messageDetail({ attempts: 3, attempt_log: [] })
    const r = receiptOf(old)
    expect(r.unrecorded).toBe(true)
    expect(r.rows.some((x) => x.kind === 'attempt')).toBe(false)
    expect(r.totals).toEqual([{ label: 'attempts', value: '3' }])
  })

  it('no gap is shown after an attempt that succeeded, even when another is on record', () => {
    const d = messageDetail({
      attempt_log: [attempt(1, { started_at: '2026-11-27T14:02:07.000Z', duration_ms: 50 }), attempt(2, { outcome: 'replayed', label: 'Replayed: the service had already accepted this key', started_at: '2026-11-27T14:02:09.000Z', duration_ms: 50 })],
    })
    expect(receiptOf(d).rows.some((r) => r.text.startsWith('the next attempt'))).toBe(false)
  })

  it('exactly a second is written in seconds', () => {
    const d = messageDetail({ attempt_log: [attempt(1, { started_at: '2026-11-27T14:02:07.000Z', duration_ms: 1000 })] })
    expect(receiptOf(d).rows.filter((r) => r.kind === 'sub')[0]!.text).toBe('HTTP 202 · 1.0 s')
  })

  it('a wait of a second or more is in seconds, a shorter one in milliseconds, and no gap is shown when there is none', () => {
    const d = messageDetail({
      attempt_log: [
        attempt(1, { outcome: 'unavailable', http_status: 503, label: 'Service unavailable (HTTP 503)', started_at: '2026-11-27T14:02:07.000Z', duration_ms: 100 }),
        attempt(2, { outcome: 'unavailable', http_status: 503, label: 'Service unavailable (HTTP 503)', started_at: '2026-11-27T14:02:07.350Z', duration_ms: 100 }),
        attempt(3, { started_at: '2026-11-27T14:02:07.450Z', duration_ms: 50 }),
      ],
    })
    const subs = receiptOf(d).rows.filter((r) => r.text.startsWith('the next attempt')).map((r) => r.text)
    expect(subs).toEqual(['the next attempt started 250 ms later'])
    const long = messageDetail({
      attempt_log: [
        attempt(1, { outcome: 'timeout', http_status: null, label: 'Timed out: no answer in time', started_at: '2026-11-27T14:02:07.000Z', duration_ms: 2000 }),
        attempt(2, { started_at: '2026-11-27T14:02:10.500Z', duration_ms: 50 }),
      ],
    })
    expect(receiptOf(long).rows.filter((r) => r.text.startsWith('the next attempt')).map((r) => r.text)).toEqual(['the next attempt started 1.5 s later'])
  })
})

describe('FE6 row 8: consent at send time', () => {
  it('was granted when the message was sent: the worker asks again right before each send', () => {
    expect(consentOf(messageDetail())).toMatchObject({ outcome: 'granted' })
  })

  it('was withdrawn for a skipped message', () => {
    expect(consentOf(messageDetail({ state: 'skipped', error_code: 'consent_revoked', attempt_log: [], attempts: 0 }))).toMatchObject({ outcome: 'withdrawn' })
  })

  it('could not be checked when the CRM did not answer in time, and nothing was sent', () => {
    expect(consentOf(messageDetail({ state: 'failed', error_code: 'consent_unavailable', attempt_log: [], attempts: 0 }))).toMatchObject({ outcome: 'unavailable' })
  })

  it('has not been asked yet for a message still waiting, or only just picked up', () => {
    expect(consentOf(messageDetail({ state: 'queued', attempt_log: [], attempts: 0 }))).toMatchObject({ outcome: 'pending' })
    expect(consentOf(messageDetail({ state: 'sending', attempt_log: [], attempts: 0 }))).toMatchObject({ outcome: 'pending' })
  })

  it('a skipped message is a withdrawal whatever code it kept, and an attempt on record means it was sent', () => {
    expect(consentOf(messageDetail({ state: 'skipped', error_code: null, attempt_log: [], attempts: 0 }))).toMatchObject({ outcome: 'withdrawn' })
    expect(consentOf(messageDetail({ attempts: 0 }))).toMatchObject({ outcome: 'granted' })
  })

  it('was never reached by a message that ended before a send', () => {
    expect(consentOf(messageDetail({ state: 'failed', error_code: 'campaign_failed', attempt_log: [], attempts: 0 }))).toMatchObject({ outcome: 'unreached' })
  })

  it('a message sent before attempts were recorded was sent, so consent was granted', () => {
    expect(consentOf(messageDetail({ attempt_log: [], attempts: 2 }))).toMatchObject({ outcome: 'granted' })
  })
})
