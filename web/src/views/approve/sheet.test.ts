import { describe, expect, it } from 'vitest'
import { BODY, campaignOf, checkOf, savedCampaign, SMS, SUBJECT } from '@/test/composeFixtures'
import { issue } from '@/test/draftFixtures'
import { appInfo, PACING } from '@/test/fixtures'
import { pacingLines, pacingMain, pacingSmall, sheetRows, variablesUsed, type SheetRow } from './sheet'

// FE5 row 8: every value on the sign-off sheet comes from the API: the campaign, the server's check of
// it, and `/v1/app` (the customers, the pacing, the mode). The pacing time is an estimate made of the
// pacer's target rate and the reach the server counted, and it is labelled one.

const REACH = { sms: 1102, email: 968 }

describe('pacing (S1)', () => {
  it('is the recipients of each channel divided by the pacer\'s target rate, rounded up, with the cap beside it', () => {
    const lines = pacingLines(['sms', 'email'], REACH, PACING)
    expect(lines).toEqual([
      { channel: 'sms', recipients: 1102, perSec: 90, cap: 100, seconds: 13 },
      { channel: 'email', recipients: 968, perSec: 90, cap: 100, seconds: 11 },
    ])
    expect(pacingMain(lines)).toBe('SMS 1,102 at 90/s ≈ 13 s · Email 968 at 90/s ≈ 11 s')
  })

  it('takes each channel\'s own rate from the server, not a constant', () => {
    const pacing = { sms_per_sec: 100, email_per_sec: 50, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 45 }
    const lines = pacingLines(['sms', 'email'], REACH, pacing)
    expect(pacingMain(lines)).toBe('SMS 1,102 at 90/s ≈ 13 s · Email 968 at 45/s ≈ 22 s')
    expect(pacingSmall(lines)).toBe('Capped at 100/s for SMS and 50/s for email. An estimate: a 429 pauses that channel until Retry-After, then it resumes, so it can take longer.')
  })

  it('says the cap once when both channels share it', () => {
    expect(pacingSmall(pacingLines(['sms', 'email'], REACH, PACING))).toBe('Capped at 100/s per channel. An estimate: a 429 pauses that channel until Retry-After, then it resumes, so it can take longer.')
  })

  it('leaves out a channel that is not in the campaign', () => {
    const lines = pacingLines(['email'], REACH, PACING)
    expect(lines.map((l) => l.channel)).toEqual(['email'])
    expect(pacingMain(lines)).toBe('Email 968 at 90/s ≈ 11 s')
  })

  it('a long send is said in minutes', () => {
    expect(pacingMain(pacingLines(['sms'], { sms: 100_000, email: 0 }, PACING))).toBe('SMS 100,000 at 90/s ≈ 18 min 32 s')
  })

  it('has no estimate without the server\'s rate: it says so and makes none', () => {
    const lines = pacingLines(['sms', 'email'], REACH, null)
    expect(lines.map((l) => l.seconds)).toEqual([null, null])
    expect(pacingMain(lines)).toBe('SMS 1,102 · Email 968')
    expect(pacingSmall(lines)).toBe('The send rate was not available, so there is no time estimate.')
  })

  it('nothing to send is said, not "0 s"', () => {
    expect(pacingMain(pacingLines([], REACH, PACING))).toBe('Nothing to send')
  })
})

describe('variables', () => {
  it('are the known ones the copy uses, once each, in the order they appear', () => {
    expect(variablesUsed([SMS, SUBJECT, BODY])).toEqual(['first_name'])
    expect(variablesUsed(['Merhaba'])).toEqual([])
  })

  it('an unknown one is not listed as if it were allowed', () => {
    expect(variablesUsed(['Selam {{city}} {{ first_name }}'])).toEqual(['first_name'])
  })
})

describe('the sheet', () => {
  // Reading a row that is not on the sheet is a failed assertion, not a stray TypeError.
  const rows = (over: Parameters<typeof sheetRows>[0]) => {
    const list = sheetRows(over)
    return new Proxy({} as Record<string, SheetRow>, {
      get: (_t, key: string) => {
        const found = list.find((r) => r.key === key)
        expect(found, `a row "${key}" on the sheet`).toBeDefined()
        return found
      },
    })
  }
  const base = { campaign: savedCampaign(), check: checkOf(), app: appInfo() }

  it('has the rows of the approved sheet in order, and no row for what was left out (the A/B variants)', () => {
    expect(sheetRows(base).map((r) => r.key)).toEqual(['audience', 'sms', 'email', 'variables', 'consent', 'pacing', 'delivery', 'when', 'mode'])
  })

  it('the audience is the server\'s count of the saved rule, out of the crm\'s customers, in the server\'s words', () => {
    const row = rows(base).audience!
    expect(row.main).toBe('1,284 people of 5,000')
    expect(row.small).toBe(`${checkOf().rule_description} · Rule checked, compiled to parameterised SQL.`)
    expect(row.ok).toBe(true)
  })

  it('the audience without the crm\'s size is still the audience', () => {
    expect(rows({ ...base, app: appInfo({ customers: null }) }).audience!.main).toBe('1,284 people')
    expect(rows({ ...base, app: null }).audience!.main).toBe('1,284 people')
  })

  it('the SMS: recipients, the worst case against 160, and how it goes out, all from the check', () => {
    const row = rows(base).sms!
    expect(row.main).toBe('1,102 recipients · worst case 121 / 160')
    expect(row.small).toBe('UCS-2 · 2 parts · the longest first name has 9 letters')
    expect(row.ok).toBe(true)
  })

  it('the email: recipients and the subject\'s worst case against 80', () => {
    const row = rows(base).email!
    expect(row.main).toBe('968 recipients · subject worst case 53 / 80')
    expect(row.small).toBe('the longest first name has 9 letters')
  })

  it('a channel that is not in the campaign says so and is not ticked', () => {
    const smsOnly = rows({ ...base, campaign: savedCampaign({ email_subject: '', email_body: '', channels: ['sms'] }), check: checkOf({ worst_case: { sms_body: 121 } }) })
    expect(smsOnly.email!.main).toBe('Not in this campaign')
    expect(smsOnly.email!.ok).toBeNull()
    expect(rows({ ...base, campaign: savedCampaign({ sms_body: '', channels: ['email'] }) }).sms!.main).toBe('Not in this campaign')
  })

  it('a channel over its limit is not ticked', () => {
    const row = rows({ ...base, check: checkOf({ ok: false, worst_case: { sms_body: 163, email_subject: 53 }, issues: [issue('sms_body', 'too_long_worst_case', 'too long')] }) }).sms!
    expect(row.ok).toBe(false)
    expect(row.main).toBe('1,102 recipients · worst case 163 / 160')
  })

  it('the variables row lists the allow-listed variables the copy uses', () => {
    const row = rows(base).variables!
    expect(row.vars).toEqual(['first_name'])
    expect(row.small).toBe('Allow-listed. Limits were checked after personalisation, for the longest first name.')
  })

  it('consent and delivery say what the system promises (A2, S2)', () => {
    const r = rows(base)
    expect(r.consent!.main).toBe('Re-checked right before each send')
    expect(r.consent!.small).toBe('Anyone who withdraws after you sign is skipped, never sent.')
    expect(r.delivery!.main).toBe('One message per person per channel')
    expect(r.delivery!.small).toBe('Idempotency key per campaign · recipient · channel. Retries back off with jitter and reuse the key.')
  })

  it('the pacing row is the estimate from /v1/app', () => {
    const row = rows(base).pacing!
    expect(row.main).toBe('SMS 1,102 at 90/s ≈ 13 s · Email 968 at 90/s ≈ 11 s')
    expect(row.ok).toBe(true)
  })

  it('the mode is the server\'s environment: demo mocks both providers, UAT sends the email for real to the allowlist', () => {
    const demo = rows(base).mode!
    expect(demo.main).toBe('Demo · providers mocked')
    expect(demo.small).toBe('sms-service and email-service run in mock mode. Recipients are seeded at example.com; nothing reaches a real person.')
    const uat = rows({ ...base, app: appInfo({ environment: 'uat' }) }).mode!
    expect(uat.main).toBe('UAT · real email to the allowlisted inbox')
    expect(uat.small).toBe('email-service sends through the real provider, only to allowlisted recipients; sms-service stays in mock mode.')
  })

  it('without /v1/app the mode and the pacing are not claimed', () => {
    const r = rows({ ...base, app: null })
    expect(r.mode!.main).toBe('—')
    expect(r.pacing!.ok).toBeNull()
  })

  it('without the server\'s check there are no worst cases to claim: the rows say what they know and no more', () => {
    const r = rows({ ...base, check: null })
    expect(r.sms!.main).toBe('1,102 recipients')
    expect(r.sms!.ok).toBeNull()
    // The rule in words is the one the saved campaign carries (the server wrote it); no check, no fresher one.
    expect(r.audience!.small).toBe(`${savedCampaign().rule_description} · Rule checked, compiled to parameterised SQL.`)
  })

  it('a draft with nothing in it has nothing to show', () => {
    const r = rows({ ...base, campaign: campaignOf(), check: null })
    expect(r.audience!.main).toBe('No audience counted yet')
    expect(r.audience!.ok).toBeNull()
  })

  it('a copy with no variable says so', () => {
    const r = rows({ ...base, campaign: savedCampaign({ sms_body: 'Selam!', email_subject: 'Konu', email_body: 'Gövde' }) })
    expect(r.variables!.vars).toEqual([])
  })

  describe('scheduled (D-023)', () => {
    const now = new Date(2026, 10, 28, 12, 0, 0)
    const at = new Date(2026, 11, 1, 9, 5, 0).toISOString()
    const sched = { ...base, schedule: { at, now } }

    it('the When row says when it starts, in the viewer\'s clock, and that the audience is counted again then', () => {
      const row = rows(sched).when!
      expect(row.main).toBe('Scheduled for 1 Dec 09:05 (in 3 days)')
      expect(row.small).toBe('Signing now does not queue anything. When the time comes the audience is counted again and each person\'s consent is checked at that moment.')
      expect(row.ok).toBe(true)
    })

    it('Schedule chosen but no usable time yet: the row asks for one instead of claiming a time, and the numbers are still an estimate', () => {
      const r = rows({ ...base, schedule: { at: null, now } })
      expect(r.when!.main).toBe('Choose a time')
      expect(r.when!.ok).toBeNull()
      expect(r.audience!.main).toContain('· estimate')
    })

    it('send now keeps its row exactly as it was', () => {
      expect(rows(base).when!.main).toBe('Right after you sign')
      expect(rows({ ...base, schedule: null }).when!.main).toBe('Right after you sign')
    })

    it('the audience and the channels are labelled an estimate, counted again at start; send now has no such label', () => {
      const r = rows(sched)
      expect(r.audience!.main).toBe('1,284 people of 5,000 · estimate')
      expect(r.audience!.small.startsWith('An estimate, counted again when it starts. ')).toBe(true)
      expect(r.sms!.main).toBe('1,102 recipients (estimate) · worst case 121 / 160')
      expect(r.email!.main).toBe('968 recipients (estimate) · subject worst case 53 / 80')
      expect(rows(base).audience!.main).not.toMatch(/estimate/)
      expect(rows(base).sms!.main).not.toMatch(/estimate/)
    })

    it('the pacing says it is worked out from the estimate', () => {
      expect(rows(sched).pacing!.small.endsWith(' Worked out from the estimate of the audience.')).toBe(true)
      expect(rows(base).pacing!.small).not.toMatch(/Worked out/)
    })

    it('a channel that is not in the campaign is not called an estimate', () => {
      const r = rows({ ...sched, campaign: savedCampaign({ channels: ['sms'], email_subject: '', email_body: '' }) })
      expect(r.email!.main).toBe('Not in this campaign')
    })
  })
})
