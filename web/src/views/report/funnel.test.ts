import { describe, expect, it } from 'vitest'
import { channelRun, reasonOf } from '@/test/liveFixtures'
import { emailRun, smsRun } from '@/test/reportFixtures'
import { funnelOf } from './funnel'

// FE7 row 3: the funnel of one channel, to scale, with its losses in words. The arithmetic is the states': what was
// queued, less the skipped, is what was sent; less the failed, what the provider took; less the undelivered, what arrived.

describe('FE7 row 3: funnelOf', () => {
  it('is the SMS funnel of the approved mock: queued, sent (accepted by a provider), delivered, each bar to scale', () => {
    const steps = funnelOf(smsRun())
    expect(steps.map((s) => [s.key, s.label, s.n])).toEqual([
      ['queued', 'queued at approval', 1102],
      ['sent', 'sent · accepted by a provider', 1090],
      ['delivered', 'delivered', 1076],
    ])
    expect(steps.map((s) => +s.width.toFixed(2))).toEqual([100, 98.91, 97.64])
  })

  it('says each loss in words, with the reason the server gave: skipped and failed at send before the provider, undelivered after it', () => {
    expect(funnelOf(smsRun()).map((s) => s.drops)).toEqual([
      [],
      [
        { text: '3 skipped · Consent withdrawn before sending', soft: true },
        { text: '9 failed at send · Invalid phone number or email address', soft: false },
      ],
      [{ text: '14 undelivered · Phone unreachable (switched off or out of coverage)', soft: false }],
    ])
  })

  it('the steps sum: what was queued less the losses on the way is what the next step holds', () => {
    const [queued, sent, delivered] = funnelOf(smsRun())
    expect(queued!.n - 3 - 9).toBe(sent!.n)
    expect(sent!.n - 14).toBe(delivered!.n)
  })

  it('a loss of none is said too, softly: nobody being skipped is as much an answer as three', () => {
    const drops = funnelOf(channelRun({ total: 10, states: { delivered: 10 } })).map((s) => s.drops)
    expect(drops).toEqual([
      [],
      [{ text: 'none skipped', soft: true }, { text: 'none failed at send', soft: false }],
      [{ text: 'none undelivered', soft: false }],
    ])
  })

  it('splits a loss with several reasons by reason, the biggest first as the server lists them', () => {
    const run = channelRun({
      total: 30,
      states: { delivered: 20, failed: 10 },
      reasons: [reasonOf('failed', 'invalid_recipient', 'Invalid phone number or email address', 7), reasonOf('failed', 'too_many_tries', 'Gave up after the retry limit', 3)],
    })
    expect(funnelOf(run)[1]?.drops[1]?.text).toBe('10 failed at send · 7 Invalid phone number or email address · 3 Gave up after the retry limit')
  })

  it('shows what is still on its way while the campaign sends: waiting to be sent, awaiting a report', () => {
    const run = channelRun({ total: 100, states: { queued: 20, sending: 5, accepted: 10, delivered: 55, undelivered: 4, failed: 3, skipped: 3 } })
    const steps = funnelOf(run)
    expect(steps.map((s) => s.n)).toEqual([100, 69, 55])
    expect(steps[1]?.drops.map((d) => d.text)).toEqual(['3 skipped', '25 still waiting to be sent', '3 failed at send'])
    expect(steps[2]?.drops.map((d) => d.text)).toEqual(['4 undelivered', '10 awaiting a delivery report'])
  })

  it('the email funnel of the mock has no skipped message', () => {
    const steps = funnelOf(emailRun())
    expect(steps.map((s) => s.n)).toEqual([968, 964, 957])
    expect(steps[1]?.drops[0]).toEqual({ text: 'none skipped', soft: true })
  })

  it('has no width to scale to when nothing was queued', () => {
    expect(funnelOf(channelRun({ total: 0, states: {} })).map((s) => s.width)).toEqual([0, 0, 0])
  })
})
