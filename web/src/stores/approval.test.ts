import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Campaign, Snapshot } from '@/api'
import { campaignOf, checkOf, savedCampaign } from '@/test/composeFixtures'
import {
  APPROVE,
  approveBackend,
  approvedCampaign,
  CID,
  conflict,
  issue,
  notApprovable,
  PATH,
  scheduledCampaign,
  TOO_LONG_SMS,
  UNSCHEDULE,
  warning,
  type DraftBackend,
} from '@/test/draftFixtures'
import { channelCounts, snapshot } from '@/test/fixtures'
import { FakeEventSource, installFakeEventSource, jsonResponse, problemResponse } from '@/test/helpers'
import { bodyOf } from '@/test/serve'
import { useApprovalStore } from './approval'

// FE5 rows 8 to 10 at the store: what the sign-off opens with, what a signature does and every way
// the server can refuse it, and the live stream that feeds the press after it. No real network and no
// real EventSource.

const CHECK = `POST ${PATH}/check`
let sources: typeof FakeEventSource

beforeEach(() => {
  setActivePinia(createPinia())
  sources = installFakeEventSource()
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-27T12:00:00Z'))
})
afterEach(() => vi.useRealTimers())

async function opened(extra: Parameters<typeof approveBackend>[0] = {}, campaign?: Campaign) {
  const be = approveBackend(extra, campaign)
  const store = useApprovalStore()
  await store.open(CID)
  await flushPromises()
  return { ...be, store }
}
const count = (be: Pick<DraftBackend, 'served'>, key: string) => be.served.asked.filter((a) => a.split('?')[0] === key).length

describe('opening the sign-off', () => {
  it('reads the campaign and the server\'s check of it, and the signature can be given', async () => {
    const be = await opened()
    expect(be.store.loadStatus).toBe('ready')
    expect(be.store.campaign?.version).toBe(2)
    // "The last check": asked of the saved draft as it is now, so the sheet never shows a number from another visit.
    expect(count(be, CHECK)).toBe(1)
    expect(bodyOf(be.served, CHECK)).toEqual({})
    expect(be.store.check).toEqual(checkOf())
    expect(be.store.blockers).toEqual([])
    expect(be.store.canSign).toBe(true)
  })

  it('a campaign that is no longer a draft only says where to go: the send or its report', async () => {
    for (const [status, where] of [['approving', 'live'], ['sending', 'live'], ['completed', 'report'], ['failed', 'report']] as const) {
      setActivePinia(createPinia())
      const be = await opened({}, savedCampaign({ status }))
      expect(be.store.redirect).toBe(where)
      expect(count(be, CHECK)).toBe(0)
      expect(be.store.canSign).toBe(false)
    }
  })

  it('a campaign that cannot be read is a load error', async () => {
    approveBackend({ [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'no such campaign' }) })
    const store = useApprovalStore()
    await store.open(CID)
    expect(store.loadStatus).toBe('error')
    expect(store.loadError?.status).toBe(404)
  })

  it('a draft Claude is writing is not checked; the signature waits for the lease, and the sheet then fills in', async () => {
    const be = await opened({}, savedCampaign({ composing: true }))
    expect(be.store.composing).toBe(true)
    expect(be.store.canSign).toBe(false)
    expect(count(be, CHECK)).toBe(0)
    be.server.campaign = savedCampaign({ composing: false, version: 3, sms_body: 'Claude yazdı {{first_name}}' })
    await be.store.refresh()
    await flushPromises()
    expect(be.store.composing).toBe(false)
    expect(be.store.campaign?.version).toBe(3)
    expect(count(be, CHECK)).toBe(1)
    expect(be.store.canSign).toBe(true)
  })

  it('a check that finds problems locks the signature and names them in the server\'s own words', async () => {
    const be = await opened({ [CHECK]: () => checkOf({ ok: false, issues: [TOO_LONG_SMS, issue('email_subject', 'empty', 'email subject must not be empty')] }) })
    expect(be.store.blockers).toEqual([TOO_LONG_SMS.message, 'email subject must not be empty'])
    expect(be.store.canSign).toBe(false)
  })

  it('a campaign with no audience or no message yet is locked with the server\'s warning as the reason', async () => {
    const be = await opened({ [CHECK]: () => checkOf({ warnings: [warning('no_rule', 'No audience yet: describe who should receive this campaign.')] }) })
    expect(be.store.blockers).toEqual(['No audience yet: describe who should receive this campaign.'])
    expect(be.store.canSign).toBe(false)
  })

  it('a quiet warning is not a reason to lock', async () => {
    const be = await opened({ [CHECK]: () => checkOf({ warnings: [warning('sms_ucs2', 'This SMS has characters outside the GSM alphabet')] }) })
    expect(be.store.blockers).toEqual([])
    expect(be.store.canSign).toBe(true)
  })

  it('a check that could not run locks the signature too: nobody signs a sheet that is blank, and Try again asks again', async () => {
    let fail = true
    const be = await opened({ [CHECK]: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) : checkOf()) })
    expect(be.store.checkState).toBe('error')
    expect(be.store.check).toBeNull()
    expect(be.store.canSign).toBe(false)
    fail = false
    await be.store.retryCheck()
    expect(be.store.checkState).toBe('idle')
    expect(be.store.canSign).toBe(true)
  })
})

describe('row 9: the signature', () => {
  it('sends the version it read and nothing else: who signs is the signed-in user, decided by the server', async () => {
    const be = await opened()
    expect(await be.store.approve()).toBe(true)
    expect(bodyOf(be.served, APPROVE)).toEqual({ version: 2 })
  })

  it('keeps the server\'s campaign, approved by whom it says and when, and notes it in the log', async () => {
    const be = await opened({ [APPROVE]: () => jsonResponse(approvedCampaign({ approved_by: 'Elif K. (server)', approved_at: '2026-11-27T12:00:07Z' }), 202) })
    await be.store.approve()
    expect(be.store.approvedHere).toBe(true)
    expect(be.store.campaign?.status).toBe('approving')
    expect(be.store.campaign?.approved_by).toBe('Elif K. (server)')
    expect(be.store.log.map((l) => [l.kind, l.at, l.text])).toEqual([['human', '2026-11-27T12:00:07Z', 'campaign approved by Elif K. (server)']])
    expect(be.store.canSign).toBe(false) // signed: there is nothing left to sign
  })

  it('a second press while the first is in flight sends no second request', async () => {
    let release!: (r: Response) => void
    const be = await opened({ [APPROVE]: () => new Promise<Response>((resolve) => (release = resolve)) })
    const first = be.store.approve()
    expect(be.store.signing).toBe(true)
    expect(await be.store.approve()).toBe(false)
    release(jsonResponse(approvedCampaign(), 202))
    expect(await first).toBe(true)
    expect(count(be, APPROVE)).toBe(1)
    expect(be.store.signing).toBe(false)
  })

  it('does not ask when the signature is locked', async () => {
    const be = await opened({ [CHECK]: () => checkOf({ ok: false, issues: [TOO_LONG_SMS] }) })
    expect(await be.store.approve()).toBe(false)
    expect(count(be, APPROVE)).toBe(0)
  })
})

describe('row 10: every way the server can refuse', () => {
  it('422: the copy has a problem. Each of the server\'s reasons is listed, issues first, then the rule\'s, then the reason', async () => {
    const be = await opened({
      [APPROVE]: () => notApprovable([TOO_LONG_SMS], [issue('rule.conditions[0].values', 'unknown_value', 'city is not one of the known cities')], 'the audience is empty'),
    })
    expect(await be.store.approve()).toBe(false)
    expect(be.store.problem).toEqual({ kind: 'invalid', items: [TOO_LONG_SMS.message, 'city is not one of the known cities', 'the audience is empty'] })
    expect(be.store.campaign?.status).toBe('draft')
    expect(be.store.approvedHere).toBe(false)
    expect(be.store.canSign).toBe(false) // until the draft is fixed in Review, the same press would be refused again
  })

  it('409 conflict, the draft has a newer version: tells to reload', async () => {
    const be = await opened({ [APPROVE]: () => conflict() })
    be.server.campaign = savedCampaign({ version: 3 })
    expect(await be.store.approve()).toBe(false)
    expect(be.store.problem).toEqual({ kind: 'conflict' })
  })

  it('409 while Claude holds the draft: says so', async () => {
    const be = await opened({ [APPROVE]: () => conflict() })
    be.server.campaign = savedCampaign({ composing: true })
    await be.store.approve()
    expect(be.store.problem).toEqual({ kind: 'composing' })
    expect(be.store.composing).toBe(true)
  })

  it('the code `composing`, if the server says it, is believed as it is', async () => {
    const be = await opened({ [APPROVE]: () => problemResponse(409, { code: 'composing', detail: 'Claude is already working on this campaign; wait for it to finish' }) })
    await be.store.approve()
    expect(be.store.problem).toEqual({ kind: 'composing' })
  })

  it('409 because the campaign is already approved (this press, or another tab, got there first): to its send', async () => {
    const be = await opened({ [APPROVE]: () => conflict() })
    be.server.campaign = approvedCampaign()
    await be.store.approve()
    expect(be.store.redirect).toBe('live')
    expect(be.store.problem).toBeNull()
  })

  it('a 409 at the same version is a lease that lapsed between two statements: try again', async () => {
    const be = await opened({ [APPROVE]: () => conflict() })
    await be.store.approve()
    expect(be.store.problem?.kind).toBe('unavailable')
    expect(be.store.canSign).toBe(true)
  })

  it('503: nothing was approved, in the server\'s words, and the signature can be given again', async () => {
    let fail = true
    const be = await opened({ [APPROVE]: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) : jsonResponse(approvedCampaign(), 202)) })
    expect(await be.store.approve()).toBe(false)
    expect(be.store.problem).toEqual({ kind: 'unavailable', message: 'the audience service could not answer; try again in a moment' })
    expect(be.store.canSign).toBe(true)
    fail = false
    expect(await be.store.approve()).toBe(true)
    expect(be.store.problem).toBeNull()
  })

  it('no answer at all is the same: nothing is known to have been approved, so it can be tried again', async () => {
    let fail = true
    const be = await opened({
      [APPROVE]: () => {
        if (fail) throw new TypeError('network down')
        return jsonResponse(approvedCampaign(), 202)
      },
    })
    expect(await be.store.approve()).toBe(false)
    expect(be.store.problem?.kind).toBe('unavailable')
    fail = false
    expect(await be.store.approve()).toBe(true)
  })

  it('a campaign deleted under the sheet is a problem of its own', async () => {
    const be = await opened({ [APPROVE]: () => problemResponse(404, { code: 'not_found', detail: 'no such campaign' }) })
    await be.store.approve()
    expect(be.store.problem).toEqual({ kind: 'missing' })
  })

  it('Reload takes the campaign as it is now, checks it again and clears the problem', async () => {
    const be = await opened({ [APPROVE]: () => conflict() })
    be.server.campaign = savedCampaign({ version: 3, sms_body: 'yeni metin {{first_name}}' })
    await be.store.approve()
    expect(be.store.problem?.kind).toBe('conflict')
    await be.store.reload()
    expect(be.store.problem).toBeNull()
    expect(be.store.campaign?.version).toBe(3)
    expect(count(be, CHECK)).toBe(2)
    expect(be.store.canSign).toBe(true)
  })

  it('a campaign that is a draft with nothing else saved still asks the server; the server decides what is approvable', async () => {
    const be = await opened({}, campaignOf())
    expect(await be.store.approve()).toBe(true)
  })
})

describe('row 9: the live stream that feeds the press', () => {
  const sourceFor = () => sources.instances.find((s) => s.url === `/v1/campaigns/${CID}/live`)

  async function pressed() {
    const be = await opened()
    await be.store.approve()
    be.store.follow()
    const source = sourceFor()
    expect(source, 'a live stream of this campaign').toBeDefined()
    source!.open()
    return { ...be, source: source! }
  }
  const push = (source: InstanceType<typeof FakeEventSource>, s: Snapshot) => source.emit('status', JSON.stringify(s))

  it('opens the campaign\'s own stream, once', async () => {
    const be = await pressed()
    be.store.follow()
    expect(sources.instances.filter((s) => s.url.endsWith('/live'))).toHaveLength(1)
    expect(be.store.liveState).toBe('open')
  })

  it('before the first snapshot the press shows the reach the server counted and nothing sent', async () => {
    const be = await pressed()
    expect(be.store.press.sms).toEqual({ total: 1102, sent: 0, paused: false, pausedUntil: null, done: false })
    expect(be.store.press.email).toEqual({ total: 968, sent: 0, paused: false, pausedUntil: null, done: false })
  })

  it('each snapshot moves the meters: everything not still waiting is handled, per channel', async () => {
    const be = await pressed()
    push(be.source, snapshot(CID, { counts: channelCounts({ queued: 1000, sending: 10, accepted: 80, delivered: 12 }, { queued: 965, skipped: 3 }) }))
    expect(be.store.press.sms).toMatchObject({ total: 1102, sent: 92, done: false })
    expect(be.store.press.email).toMatchObject({ total: 968, sent: 3 })
    push(be.source, snapshot(CID, { status: 'completed', counts: channelCounts({ delivered: 1100, failed: 2 }, { delivered: 968 }) }))
    expect(be.store.press.sms).toMatchObject({ total: 1102, sent: 1102, done: true })
    expect(be.store.press.email).toMatchObject({ total: 968, sent: 968, done: true })
  })

  it('a pause the pacer holds is the conveyor\'s jam, and ends when the snapshot says it has', async () => {
    const be = await pressed()
    push(be.source, snapshot(CID, { counts: channelCounts({ queued: 1000, accepted: 102 }, { queued: 968 }), pacing: { sms: { paused: true, paused_until: '2026-11-27T12:00:09Z' }, email: { paused: false, paused_until: null } } }))
    expect(be.store.press.sms).toMatchObject({ paused: true, pausedUntil: '2026-11-27T12:00:09Z' })
    expect(be.store.press.email.paused).toBe(false)
    push(be.source, snapshot(CID, { counts: channelCounts({ queued: 900, accepted: 202 }, { queued: 968 }) }))
    expect(be.store.press.sms.paused).toBe(false)
  })

  it('the log tells what happened, newest first: signed, queued, a pause, its end, the end of the run', async () => {
    const be = await pressed()
    push(be.source, snapshot(CID, { counts: channelCounts({ queued: 1102 }, { queued: 968 }), materialized_at: '2026-11-27T12:00:06Z' }))
    push(be.source, snapshot(CID, { counts: channelCounts({ queued: 1000, accepted: 102 }, { queued: 968 }), pacing: { sms: { paused: true, paused_until: '2026-11-27T12:00:09Z' }, email: { paused: false, paused_until: null } } }))
    push(be.source, snapshot(CID, { counts: channelCounts({ queued: 900, accepted: 202 }, { queued: 968 }) }))
    push(be.source, snapshot(CID, { status: 'completed', counts: channelCounts({ delivered: 1102 }, { delivered: 968 }), completed_at: '2026-11-27T12:00:20Z' }))
    expect(be.store.log.map((l) => [l.kind, l.text])).toEqual([
      ['ok', 'all 2,070 messages handled'],
      ['ok', 'SMS resumed'],
      ['err', 'SMS paused: the provider asked us to slow down (429)'],
      ['ok', '2,070 messages queued, each with its own idempotency key'],
      ['human', 'campaign approved by Elif K.'],
    ])
  })

  it('says each thing once, however often the same state is pushed (a heartbeat repeats it)', async () => {
    const be = await pressed()
    const s = snapshot(CID, { counts: channelCounts({ queued: 1102 }, { queued: 968 }), materialized_at: '2026-11-27T12:00:06Z' })
    push(be.source, s)
    push(be.source, s)
    push(be.source, { ...s, at: '2026-11-27T12:00:08Z' })
    expect(be.store.log.filter((l) => l.text.includes('queued'))).toHaveLength(1)
  })

  it('a campaign that fails while materialising says why', async () => {
    const be = await pressed()
    push(be.source, snapshot(CID, { status: 'failed', counts: channelCounts(), failure_reason: 'the audience service went away' }))
    expect(be.store.log[0]).toMatchObject({ kind: 'err', text: 'campaign failed: the audience service went away' })
  })

  it('stops following when the screen goes', async () => {
    const be = await pressed()
    be.store.leave()
    expect(be.source.closed).toBe(true)
  })
})


describe('FE9: scheduling the send (D-023)', () => {
  const AT = '2026-11-27T14:00:00.000Z'
  const gotScheduled = (over = {}) => jsonResponse(scheduledCampaign(over), 202)

  it('approve with a time sends it beside the version, and the campaign that comes back is scheduled, not approving', async () => {
    const be = await opened({ [APPROVE]: () => gotScheduled() })
    expect(await be.store.approve(AT)).toBe(true)
    expect(bodyOf(be.served, APPROVE)).toEqual({ version: 2, send_at: AT })
    expect(be.store.campaign?.status).toBe('scheduled')
    expect(be.store.scheduledHere).toBe(true)
    expect(be.store.approvedHere).toBe(false)
    expect(be.store.canSign).toBe(false)
  })

  it('a schedule opens no live stream: nothing is queued yet, so there is no press to feed', async () => {
    const be = await opened({ [APPROVE]: () => gotScheduled() })
    await be.store.approve(AT)
    be.store.follow()
    expect(sources.instances).toHaveLength(0)
  })

  it('the log says it was scheduled, with who signed and when', async () => {
    const be = await opened({ [APPROVE]: () => gotScheduled() })
    await be.store.approve(AT)
    expect(be.store.log.map((l) => [l.kind, l.text])).toEqual([['human', 'campaign scheduled, signed by Elif K.']])
  })

  it('send now is unchanged: no send_at key at all', async () => {
    const be = await opened()
    await be.store.approve()
    expect(bodyOf(be.served, APPROVE)).toEqual({ version: 2 })
    expect(be.store.scheduledHere).toBe(false)
  })

  it('422 send_at_out_of_range is the server\'s word on the time, shown as it wrote it; nothing was scheduled and it can be tried again', async () => {
    const be = await opened({
      [APPROVE]: () => problemResponse(422, { code: 'send_at_out_of_range', detail: 'the send time must be from 1m0s to 720h0m0s from now', errors: [{ field: 'send_at', code: 'send_at_out_of_range', message: 'x' }] }),
    })
    expect(await be.store.approve(AT)).toBe(false)
    expect(be.store.problem).toEqual({ kind: 'send_at', message: 'the send time must be from 1m0s to 720h0m0s from now' })
    expect(be.store.canSign).toBe(true)
  })

  it('a malformed send_at (400) is the same kind of problem', async () => {
    const be = await opened({ [APPROVE]: () => problemResponse(400, { code: 'invalid_request', detail: 'send_at must be an RFC 3339 time with an offset' }) })
    await be.store.approve(AT)
    expect(be.store.problem).toEqual({ kind: 'send_at', message: 'send_at must be an RFC 3339 time with an offset' })
  })

  it('a send now that gets a 400 is not a time problem', async () => {
    const be = await opened({ [APPROVE]: () => problemResponse(400, { code: 'invalid_request', detail: 'bad' }) })
    await be.store.approve()
    expect(be.store.problem?.kind).toBe('unavailable')
  })

  it('a campaign opened while scheduled is not redirected and not checked (the server would refuse): it waits, read-only', async () => {
    const be = await opened({}, scheduledCampaign())
    expect(be.store.redirect).toBeNull()
    expect(count(be, CHECK)).toBe(0)
    expect(be.store.scheduled).toBe(true)
    expect(be.store.sendAt).toBe('2026-11-27T14:00:00Z')
    expect(be.store.canSign).toBe(false)
    // Not "signed here": this page did not do it.
    expect(be.store.scheduledHere).toBe(false)
  })

  it('a 409 `scheduled` (another tab scheduled it first) reads the campaign and shows it as scheduled, with no error', async () => {
    const be = await opened({ [APPROVE]: () => problemResponse(409, { code: 'scheduled', detail: 'the campaign is scheduled; unschedule it to change it' }) })
    be.server.campaign = scheduledCampaign()
    await be.store.approve()
    expect(be.store.campaign?.status).toBe('scheduled')
    expect(be.store.problem).toBeNull()
    expect(be.store.scheduled).toBe(true)
  })

  it('a 409 `scheduled` on the check does the same', async () => {
    const be = await opened({ [`POST ${PATH}/check`]: () => problemResponse(409, { code: 'scheduled' }) })
    be.server.campaign = scheduledCampaign()
    await be.store.retryCheck()
    expect(be.store.scheduled).toBe(true)
    expect(be.store.problem).toBeNull()
  })

  it('cancelling the schedule sends the version of the scheduled campaign, and the draft is back, checked again, and can be signed', async () => {
    const be = await opened({ [UNSCHEDULE]: () => savedCampaign({ version: 4, status: 'draft', send_at: null }) }, scheduledCampaign())
    await be.store.cancelSchedule()
    expect(bodyOf(be.served, UNSCHEDULE)).toEqual({ version: 3 })
    expect(be.store.campaign?.status).toBe('draft')
    expect(be.store.scheduled).toBe(false)
    expect(count(be, CHECK)).toBe(1)
    expect(be.store.canSign).toBe(true)
    expect(be.store.scheduledHere).toBe(false)
  })

  it('a cancel that lost to the start goes to the live send, with no error', async () => {
    const be = await opened({ [UNSCHEDULE]: () => problemResponse(409, { code: 'conflict' }) }, scheduledCampaign())
    be.server.campaign = approvedCampaign()
    await be.store.cancelSchedule()
    expect(be.store.redirect).toBe('live')
    expect(be.store.problem).toBeNull()
  })

  it('a cancel that failed says so and leaves it scheduled, so it can be pressed again', async () => {
    const be = await opened({ [UNSCHEDULE]: () => problemResponse(503, { code: 'unavailable', detail: 'try later' }) }, scheduledCampaign())
    await be.store.cancelSchedule()
    expect(be.store.problem).toEqual({ kind: 'unavailable', message: 'try later' })
    expect(be.store.scheduled).toBe(true)
    expect(be.store.cancelling).toBe(false)
  })
})
