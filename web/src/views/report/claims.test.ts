import { describe, expect, it } from 'vitest'
import type { ProviderStats } from '@/api'
import { channelRun, reasonOf, runStats } from '@/test/liveFixtures'
import { channelStats } from '@/test/fixtures'
import { emailRun, finishedStats, providerOf, smsRun } from '@/test/reportFixtures'
import { claimsOf, type Claim, type ClaimsInput } from './claims'

// FE7 row 1: the claims strip. Each claim is green only when a number the server sent proves it, and otherwise amber
// with that number; each carries its source, so a reviewer can see where the number came from.

const CAPS = { sms: 100, email: 100 }
const input = (over: Partial<ClaimsInput> = {}): ClaimsInput => ({
  channels: ['sms', 'email'],
  stats: finishedStats(),
  provider: providerOf(),
  caps: CAPS,
  finished: true,
  ...over,
})
const claims = (over: Partial<ClaimsInput> = {}) => Object.fromEntries(claimsOf(input(over)).map((c) => [c.key, c])) as Record<string, Claim>
const provided = (sms: Partial<ReturnType<typeof channelStats>> | null, email: Partial<ReturnType<typeof channelStats>> | null): ProviderStats => ({
  sms: sms ? channelStats(sms) : null,
  email: email ? channelStats(email) : null,
  checked_at: '2026-11-27T14:02:21Z',
})

describe('FE7 row 1: the run of the approved mock proves all of it', () => {
  it('lists the claims in the mock\'s order, the cap once per channel, every one green and every one with a source', () => {
    const list = claimsOf(input())
    expect(list.map((c) => c.key)).toEqual(['cap-sms', 'cap-email', 'final', 'duplicates', 'consent', 'reports'])
    expect(list.map((c) => c.ok)).toEqual([true, true, true, true, true, true])
    expect(list.every((c) => c.source.length > 0)).toBe(true)
  })

  it('says each claim with the number that proves it', () => {
    const c = claims()
    expect(c['cap-sms']?.text).toBe('SMS never above 100/s · busiest second 100/s')
    expect(c['cap-email']?.text).toBe('Email never above 100/s · busiest second 100/s')
    expect(c.final?.text).toBe('Every message has one final state · 2,070 of 2,070')
    expect(c.duplicates?.text).toBe('0 duplicates across 49 retries')
    expect(c.consent?.text).toBe('Consent re-checked at send · 3 skipped · Consent withdrawn before sending')
    expect(c.reports?.text).toBe('2,054 delivery reports applied: signed callbacks, plus the reconciler for any lost ones · 0 arrived late')
  })

  it('names where each number comes from', () => {
    const c = claims()
    expect(c['cap-sms']?.source).toBe('measured at the provider · sliding 1 s window')
    expect(c.final?.source).toContain('states')
    expect(c.duplicates?.source).toBe('measured at the provider · retries from the attempt record')
    expect(c.consent?.source).toContain('reasons')
    expect(c.reports?.source).toContain('reports')
  })
})

describe('FE7 row 1: never above the cap, per channel', () => {
  it('is amber for the channel that went over, with its number, and green for the other', () => {
    const c = claims({ provider: provided({ max_in_any_second: 104 }, { max_in_any_second: 98 }) })
    expect(c['cap-sms']).toMatchObject({ ok: false, text: 'SMS reached 104/s against a cap of 100/s' })
    expect(c['cap-email']).toMatchObject({ ok: true, text: 'Email never above 100/s · busiest second 98/s' })
  })

  it('a busiest second exactly at the cap holds: the claim is "never above"', () => {
    expect(claims({ provider: provided({ max_in_any_second: 100 }, { max_in_any_second: 100 }) })['cap-sms']?.ok).toBe(true)
  })

  it('is amber when the provider could not say, and then names what our own records show, labelled as ours', () => {
    const c = claims({ provider: provided(null, { max_in_any_second: 90 }) })
    expect(c['cap-sms']).toMatchObject({ ok: false, text: 'SMS busiest second not reported by the provider · our own records show 100/s' })
    expect(c['cap-email']?.ok).toBe(true)
  })

  it('is amber for both when nothing was read from the providers at all', () => {
    const c = claims({ provider: null })
    expect([c['cap-sms']?.ok, c['cap-email']?.ok]).toEqual([false, false])
  })

  it('is amber when the cap is not known, because the app has not said what it is', () => {
    const c = claims({ caps: null })
    expect(c['cap-sms']).toMatchObject({ ok: false, text: 'SMS cap unknown: the app has not said what it is' })
  })

  it('holds each channel to its own cap', () => {
    const c = claims({ caps: { sms: 50, email: 200 }, provider: provided({ max_in_any_second: 60 }, { max_in_any_second: 150 }) })
    expect(c['cap-sms']).toMatchObject({ ok: false, text: 'SMS reached 60/s against a cap of 50/s' })
    expect(c['cap-email']).toMatchObject({ ok: true, text: 'Email never above 200/s · busiest second 150/s' })
  })

  it('only a channel that sent has a claim', () => {
    const c = claimsOf(input({ channels: ['sms', 'email'], stats: runStats(smsRun(), null) }))
    expect(c.map((x) => x.key)).toEqual(['cap-sms', 'final', 'duplicates', 'consent', 'reports'])
  })
})

describe('FE7 row 1: every message has one final state', () => {
  it('is amber while messages are queued, sending or waiting for a report, saying how many of each', () => {
    const sms = smsRun({ total: 1102, states: { queued: 5, sending: 2, accepted: 4, delivered: 1070, undelivered: 14, failed: 4, skipped: 3 } })
    const c = claims({ stats: runStats(sms, emailRun()) })
    expect(c.final).toMatchObject({ ok: false, text: '2,059 of 2,070 messages have a final state · 5 queued · 2 sending · 4 awaiting a delivery report' })
  })

  it('is amber when the states do not add up to the messages queued, naming both numbers', () => {
    const c = claims({ stats: runStats(smsRun({ total: 1110 }), emailRun()) })
    expect(c.final).toMatchObject({ ok: false, text: 'The states add up to 2,070, not the 2,078 queued' })
  })

  it('is amber over the whole campaign when one channel is not final', () => {
    const c = claims({ stats: runStats(smsRun(), emailRun({ states: { delivered: 900, accepted: 68 } })) })
    expect(c.final?.ok).toBe(false)
    expect(c.final?.text).toContain('68 awaiting a delivery report')
  })
})

describe('FE7 row 1: duplicates across retries', () => {
  it('counts the duplicates of both providers against the retries of both channels', () => {
    const c = claims({ provider: provided({ duplicate_recipients: 2 }, { duplicate_recipients: 1 }) })
    expect(c.duplicates).toMatchObject({ ok: false, text: '3 duplicates across 49 retries' })
  })

  it('writes one duplicate and one retry in the singular', () => {
    const c = claims({
      stats: runStats(smsRun({ retries: 1, retries_by_cause: { rate_limited: 1, unavailable: 0, timeout: 0, network: 0, replays: 0 } }), emailRun({ retries: 0, retries_by_cause: { rate_limited: 0, unavailable: 0, timeout: 0, network: 0, replays: 0 } })),
      provider: provided({ duplicate_recipients: 1 }, {}),
    })
    expect(c.duplicates?.text).toBe('1 duplicate across 1 retry')
  })

  it('is amber when a provider did not say, because nothing was measured there', () => {
    const c = claims({ provider: provided({}, null) })
    expect(c.duplicates).toMatchObject({ ok: false, text: 'Duplicates not measured: Email did not report · 49 retries' })
  })

  it('is amber when neither provider was read', () => {
    expect(claims({ provider: null }).duplicates).toMatchObject({ ok: false, text: 'Duplicates not measured: SMS and Email did not report · 49 retries' })
  })
})

describe('FE7 row 1: consent re-checked at send', () => {
  it('says "none skipped" when nobody was', () => {
    const c = claims({ stats: runStats(smsRun({ states: { delivered: 1076, undelivered: 14, failed: 12 }, reasons: [] }), emailRun()) })
    expect(c.consent).toMatchObject({ ok: true, text: 'Consent re-checked at send · none skipped' })
  })

  it('counts the skipped of both channels with the reason the server recorded for them', () => {
    const email = emailRun({ states: { delivered: 954, undelivered: 7, failed: 4, skipped: 3 }, reasons: [reasonOf('skipped', 'consent_revoked', 'Consent withdrawn before sending', 3)] })
    expect(claims({ stats: runStats(smsRun(), email) }).consent?.text).toBe('Consent re-checked at send · 6 skipped · Consent withdrawn before sending')
  })

  it('is amber when the consent check could not be made for some messages, which were failed and not sent', () => {
    const sms = smsRun({
      states: { delivered: 1070, undelivered: 14, failed: 15, skipped: 3 },
      reasons: [reasonOf('failed', 'consent_unavailable', 'Consent could not be checked in time', 6), reasonOf('skipped', 'consent_revoked', 'Consent withdrawn before sending', 3)],
    })
    expect(claims({ stats: runStats(sms, emailRun()) }).consent).toMatchObject({ ok: false, text: 'Consent could not be checked in time for 6 messages: they were failed, not sent · 3 skipped' })
  })
})

describe('FE7 row 1: delivery reports', () => {
  it('names the late ones that were ignored', () => {
    const c = claims({ stats: runStats(smsRun({ reports: { applied: 1090, stale: 2 } }), emailRun({ reports: { applied: 964, stale: 1 } })) })
    expect(c.reports).toMatchObject({ ok: true, text: '2,054 delivery reports applied: signed callbacks, plus the reconciler for any lost ones · 3 arrived late and were ignored' })
  })

  it('is amber when the reports applied are not the messages that were delivered or undelivered', () => {
    const c = claims({ stats: runStats(smsRun({ reports: { applied: 1000, stale: 0 } }), emailRun()) })
    expect(c.reports).toMatchObject({ ok: false, text: '1,964 delivery reports applied for 2,054 delivered or undelivered messages' })
  })

  it('writes one report in the singular', () => {
    const one = runStats(channelRun({ total: 1, states: { delivered: 1 }, reports: { applied: 1, stale: 0 } }), null)
    expect(claims({ stats: one }).reports?.text).toBe('1 delivery report applied: signed callbacks, plus the reconciler for any lost ones · 0 arrived late')
  })
})

describe('FE7 row 1: a campaign that is still sending', () => {
  const partial = () => claims({ finished: false, stats: runStats(smsRun({ states: { queued: 300, sending: 5, accepted: 20, delivered: 700, undelivered: 14, failed: 9, skipped: 3 }, reports: { applied: 714, stale: 0 } }), emailRun()) })

  it('is amber on the final state, because it has not finished', () => {
    expect(partial().final?.ok).toBe(false)
  })

  it('says "so far" on the counts that will still change', () => {
    const c = partial()
    expect(c.duplicates?.text).toBe('0 duplicates across 49 retries so far')
    expect(c.consent?.text).toBe('Consent re-checked at send · 3 skipped so far · Consent withdrawn before sending')
    expect(c.reports?.text).toBe('1,678 delivery reports applied so far: signed callbacks, plus the reconciler for any lost ones · 0 arrived late')
    expect(c['cap-sms']?.text).toBe('SMS never above 100/s so far · busiest second 100/s')
  })
})
