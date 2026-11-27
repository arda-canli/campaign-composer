import { describe, expect, it } from 'vitest'
import { channelRun, reasonOf } from '@/test/liveFixtures'
import { emailRun, smsRun } from '@/test/reportFixtures'
import { explanations, notDelivered, reasonRows } from './reasons'

// FE7 row 5: not delivered, by reason, across channels. One row per (channel, state, code), biggest first, on one scale;
// the words under them are the mock's, said only for the kinds of loss the run had.

const both = () => [{ channel: 'sms' as const, run: smsRun() }, { channel: 'email' as const, run: emailRun() }]

describe('FE7 row 5: reasonRows', () => {
  it('lists every reason of both channels, the biggest first, with the server\'s words and its channel', () => {
    expect(reasonRows(both()).map((r) => [r.channel, r.state, r.code, r.label, r.count])).toEqual([
      ['sms', 'undelivered', '30003', 'Phone unreachable (switched off or out of coverage)', 14],
      ['sms', 'failed', 'invalid_recipient', 'Invalid phone number or email address', 9],
      ['email', 'undelivered', 'bounced', 'Email bounced (the address does not exist or cannot receive mail)', 7],
      ['email', 'failed', 'invalid_recipient', 'Invalid phone number or email address', 4],
      ['sms', 'skipped', 'consent_revoked', 'Consent withdrawn before sending', 3],
    ])
  })

  it('draws every bar on one scale, the biggest reason full width', () => {
    expect(reasonRows(both()).map((r) => Math.round(r.width))).toEqual([100, 64, 50, 29, 21])
  })

  it('gives each row a key that tells it from the same code on the other channel', () => {
    const keys = reasonRows(both()).map((r) => r.key)
    expect(new Set(keys).size).toBe(keys.length)
    expect(keys).toContain('email:failed:invalid_recipient')
    expect(keys).toContain('sms:failed:invalid_recipient')
  })

  it('on equal counts lists SMS before email, as the page does everywhere', () => {
    const rows = reasonRows([
      { channel: 'email', run: channelRun({ reasons: [reasonOf('failed', 'x', 'X', 5)] }) },
      { channel: 'sms', run: channelRun({ reasons: [reasonOf('failed', 'y', 'Y', 5)] }) },
    ])
    expect(rows.map((r) => r.channel)).toEqual(['sms', 'email'])
  })

  it('has no rows when every message that was sent was delivered', () => {
    expect(reasonRows([{ channel: 'sms', run: channelRun({ reasons: [] }) }])).toEqual([])
  })
})

describe('FE7 row 5: how many of how many', () => {
  it('counts the failed, undelivered and skipped of both channels out of every message queued', () => {
    expect(notDelivered(both())).toEqual({ count: 37, of: 2070 })
  })
})

describe('FE7 row 5: the words under the list', () => {
  it('explain a 422, an undelivered message and a skipped one, as the mock does, once each', () => {
    expect(explanations(reasonRows(both()), 'Elif K.')).toEqual([
      'A message the provider refuses for good (a 422) is never retried: a bad number stays bad.',
      'Undelivered means the provider took the message, then reported that it could not reach the person.',
      'Skipped messages never reached a provider; their consent was withdrawn after Elif K. approved.',
    ])
  })

  it('say only what the run had: no skipped message, no sentence about one', () => {
    const rows = reasonRows([{ channel: 'email', run: emailRun() }])
    expect(explanations(rows, 'Elif K.').some((e) => e.startsWith('Skipped'))).toBe(false)
  })

  it('say "after the campaign was approved" when nobody is named as the approver', () => {
    expect(explanations(reasonRows([{ channel: 'sms', run: smsRun() }]), null).at(-1)).toBe('Skipped messages never reached a provider; their consent was withdrawn after the campaign was approved.')
  })

  it('are none at all when there is nothing to explain', () => {
    expect(explanations([], 'Elif K.')).toEqual([])
  })
})
