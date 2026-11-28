import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Campaign, Check } from '@/api'
import { BODY, campaignOf, CART_RULE, checkOf, SMS, SUBJECT, savedCampaign } from '@/test/composeFixtures'
import {
  conflict,
  CID,
  draftBackend,
  failingCheck,
  held,
  invalidDraft,
  NO_PROPOSAL,
  PATH,
  proposalAnswer,
  scheduledCampaign,
  TOO_LONG_SMS,
  UNSCHEDULE,
  type DraftBackend,
} from '@/test/draftFixtures'
import { jsonResponse, problemResponse } from '@/test/helpers'
import { bodyOf } from '@/test/serve'
import { CHECK_DEBOUNCE_MS, useDraftStore } from './draft'

// FE5 rows 1, 4, 5, 6 and 7 at the store: the check loop, the rule chips, the versioned save, the
// diff against Claude's proposal and the gate to the approval. No real timer and no network: the
// clock is the test's and fetch is an in-memory backend.

const CHECK = `POST ${PATH}/check`
const PATCH = `PATCH ${PATH}`

beforeEach(() => {
  setActivePinia(createPinia())
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-27T12:00:00Z'))
})
afterEach(() => vi.useRealTimers())

async function opened(extra: Parameters<typeof draftBackend>[0] = {}, o: { drop?: number; campaign?: Campaign } = {}) {
  const be = draftBackend(extra, o.campaign)
  const store = useDraftStore()
  await store.open(CID, o.drop === undefined ? {} : { drop: o.drop })
  await flushPromises()
  return { ...be, store }
}
const count = (be: Pick<DraftBackend, 'served'>, key: string) => be.served.asked.filter((a) => a.split('?')[0] === key.replace(' /', ' /')).length
const checks = (be: Pick<DraftBackend, 'served'>) => count(be, CHECK)
const waitForCheck = () => vi.advanceTimersByTimeAsync(CHECK_DEBOUNCE_MS)
const conditionsOf = (n: number) => ({ conditions: CART_RULE.conditions.slice(0, n) })

describe('opening the draft', () => {
  it('reads the campaign, then asks the server once for the numbers of what is saved, the sample and Claude\'s draft', async () => {
    const be = await opened()
    expect(be.store.loadStatus).toBe('ready')
    expect(be.store.working).toEqual({ name: savedCampaign().name, sms_body: SMS, email_subject: SUBJECT, email_body: BODY })
    expect(checks(be)).toBe(1)
    expect(bodyOf(be.served, CHECK)).toMatchObject({ sms_body: SMS, email_subject: SUBJECT, email_body: BODY, rule: CART_RULE })
    expect(be.store.check).toEqual(checkOf())
    expect(count(be, `GET ${PATH}/sample`)).toBe(1)
    expect(count(be, `GET ${PATH}/proposal`)).toBe(1)
    expect(be.store.dirty).toBe(false)
  })

  it('a campaign that is no longer a draft only says where to go: nothing is checked or sampled', async () => {
    for (const [status, where] of [['approving', 'live'], ['sending', 'live'], ['completed', 'report'], ['failed', 'report']] as const) {
      setActivePinia(createPinia())
      const be = await opened({}, { campaign: savedCampaign({ status }) })
      expect(be.store.redirect).toBe(where)
      expect(checks(be)).toBe(0)
      expect(count(be, `GET ${PATH}/sample`)).toBe(0)
    }
  })

  it('a campaign that does not exist is a load error, not an empty editor', async () => {
    const be = draftBackend({ [PATH]: () => problemResponse(404, { code: 'not_found', detail: 'no such campaign' }) })
    const store = useDraftStore()
    await store.open(CID)
    expect(store.loadStatus).toBe('error')
    expect(store.loadError?.status).toBe(404)
    expect(be.served.asked.some((a) => a.includes('/check'))).toBe(false)
  })
})

describe('row 1: the check loop', () => {
  it('waits 300 ms after the last keystroke, then asks once with the latest text', async () => {
    const be = await opened()
    be.store.edit('sms_body', 'Selam')
    await vi.advanceTimersByTimeAsync(200)
    be.store.edit('sms_body', 'Selam {{first_name}}')
    await vi.advanceTimersByTimeAsync(200)
    expect(checks(be)).toBe(1) // 400 ms after the first key, only 200 after the last: still the opening check
    await vi.advanceTimersByTimeAsync(100)
    expect(checks(be)).toBe(2)
    expect(bodyOf(be.served, CHECK, 1)).toMatchObject({ sms_body: 'Selam {{first_name}}', email_subject: SUBJECT })
  })

  it('aborts the check in flight when a newer one is asked, and an answer that comes late never wins', async () => {
    const gates: Array<ReturnType<typeof held<Check>>> = []
    const signals: Array<AbortSignal | null | undefined> = []
    let n = 0
    const be = await opened({
      [CHECK]: (_u, init) => {
        if (n++ === 0) return checkOf()
        signals.push(init?.signal)
        const gate = held<Check>(init)
        gates.push(gate)
        return gate.handler
      },
    })
    be.store.edit('sms_body', 'ilk')
    await waitForCheck()
    be.store.edit('sms_body', 'ikinci')
    await waitForCheck()
    expect(signals).toHaveLength(2)
    expect(signals[0]?.aborted).toBe(true)
    expect(signals[1]?.aborted).toBe(false)

    gates[1]!.release(checkOf({ worst_case: { sms_body: 100, email_subject: 53 } }))
    await flushPromises()
    gates[0]!.release(checkOf({ worst_case: { sms_body: 5, email_subject: 5 } })) // the first, late: it was abandoned
    await flushPromises()
    expect(be.store.check?.worst_case.sms_body).toBe(100)
    expect(be.store.fresh).toBe(true)
    expect(be.store.checkState).toBe('idle')
  })

  it('an answer that is still delivered after a newer one, by a request that was not abortable, is ignored too', async () => {
    const answers: Array<(c: Check) => void> = []
    let n = 0
    const be = await opened({
      [CHECK]: () => {
        if (n++ === 0) return checkOf()
        return new Promise<Response>((resolve) => answers.push((c) => resolve(jsonResponse(c))))
      },
    })
    be.store.edit('sms_body', 'ilk')
    await waitForCheck()
    be.store.edit('sms_body', 'ikinci')
    await waitForCheck()
    expect(answers).toHaveLength(2)
    answers[1]!(checkOf({ worst_case: { sms_body: 100, email_subject: 53 } }))
    await flushPromises()
    answers[0]!(checkOf({ worst_case: { sms_body: 5, email_subject: 5 } })) // delivered anyway, though its text is gone
    await flushPromises()
    expect(be.store.check?.worst_case.sms_body).toBe(100)
  })

  it('an answer counts only for the text it was asked about', async () => {
    const be = await opened()
    expect(be.store.fresh).toBe(true)
    be.store.edit('sms_body', 'başka bir metin')
    expect(be.store.fresh).toBe(false)
    expect(be.store.checkState).toBe('pending')
    await waitForCheck()
    expect(be.store.fresh).toBe(true)
    be.store.edit('sms_body', SMS)
    expect(be.store.fresh).toBe(false)
  })

  it('the issues and warnings of the check are the server\'s, kept for the field they name', async () => {
    const warn = { code: 'sms_ucs2', message: 'This SMS has characters outside the GSM alphabet' }
    const be = await opened({ [CHECK]: () => failingCheck([TOO_LONG_SMS], { warnings: [warn] }) })
    expect(be.store.check?.ok).toBe(false)
    expect(be.store.issues).toEqual([TOO_LONG_SMS])
    expect(be.store.check?.warnings).toEqual([warn])
  })

  it('a check the server could not answer keeps the last answer, stale, and can be asked again', async () => {
    let fail = false
    const be = await opened({ [CHECK]: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }) : checkOf()) })
    fail = true
    be.store.edit('sms_body', 'x')
    await waitForCheck()
    expect(be.store.checkState).toBe('error')
    expect(be.store.check?.ok).toBe(true) // the last answer is kept, and shown as stale
    expect(be.store.fresh).toBe(false)
    expect(be.store.canContinue).toBe(false)
    fail = false
    await be.store.retryCheck()
    expect(be.store.checkState).toBe('idle')
    expect(be.store.fresh).toBe(true)
  })

  it('a check refused because the campaign was approved elsewhere reads it again and says where to go', async () => {
    let n = 0
    const be = await opened({ [CHECK]: () => (n++ === 0 ? checkOf() : conflict()) })
    be.server.campaign = savedCampaign({ status: 'approving', version: 3 })
    be.store.edit('sms_body', 'x')
    await waitForCheck()
    await flushPromises()
    expect(be.store.redirect).toBe('live')
  })

  it('leaving the screen stops what is scheduled and what is in flight', async () => {
    const be = await opened()
    be.store.edit('sms_body', 'x')
    be.store.leave()
    await vi.advanceTimersByTimeAsync(1000)
    expect(checks(be)).toBe(1)
  })
})

describe('row 4: the rule chips', () => {
  const twoOrThree: Parameters<typeof draftBackend>[0] = {
    [CHECK]: (_u, init) => {
      const rule = (JSON.parse(String(init?.body)) as { rule?: { conditions: unknown[] } }).rule
      return rule?.conditions.length === 2 ? checkOf({ audience: { total: 1420, sms: 1200, email: 1050, both: 960, max_first_name_len: { sms: 9, email: 9 }, non_gsm_names: { sms: 0, email: 0 }, languages: null } }) : checkOf()
    },
  }

  it('removing a rule asks the server to check the rule without it, and shows its audience', async () => {
    const be = await opened(twoOrThree)
    be.store.removeCondition(2)
    expect(be.store.removed).toEqual([2])
    expect(be.store.dirty).toBe(true)
    await waitForCheck()
    expect(bodyOf(be.served, CHECK, 1)?.rule).toEqual(conditionsOf(2))
    expect(be.store.check?.audience?.total).toBe(1420)
    // The saved audience is not touched by a removal that is not saved yet.
    expect(be.store.campaign?.audience?.total).toBe(1284)
  })

  it('Save commits it: the PATCH carries the version and the shorter rule, nothing else', async () => {
    const be = await opened(twoOrThree)
    be.store.removeCondition(2)
    await waitForCheck()
    expect(await be.store.save()).toBe(true)
    expect(bodyOf(be.served, PATCH)).toEqual({ version: 2, rule: conditionsOf(2) })
    expect(be.store.removed).toEqual([])
    expect(be.store.campaign?.rule?.conditions).toHaveLength(2)
    expect(be.store.campaign?.version).toBe(3)
    expect(be.store.dirty).toBe(false)
    // The people the sample shows are drawn from the saved rule, so a new rule asks for new people.
    expect(count(be, `GET ${PATH}/sample`)).toBe(2)
  })

  it('putting a rule back before saving leaves nothing to save, and the next check carries the whole rule', async () => {
    const be = await opened(twoOrThree)
    be.store.removeCondition(1)
    await waitForCheck()
    be.store.restoreCondition(1)
    expect(be.store.removed).toEqual([])
    expect(be.store.dirty).toBe(false)
    await waitForCheck()
    expect(bodyOf(be.served, CHECK, 2)?.rule).toEqual(CART_RULE)
    expect(await be.store.save()).toBe(false) // nothing changed, so nothing is sent
    expect(count(be, PATCH)).toBe(0)
  })

  it('Undo puts every removed rule back at once, and the server checks the whole rule again', async () => {
    const be = await opened()
    be.store.removeCondition(0)
    be.store.removeCondition(2)
    expect(be.store.removed).toEqual([0, 2])
    await waitForCheck() // the shorter rule has been checked
    be.store.restoreAll()
    expect(be.store.removed).toEqual([])
    expect(be.store.dirty).toBe(false)
    expect(be.store.fresh).toBe(false) // the answer in hand is for the shorter rule
    await waitForCheck()
    expect(checks(be)).toBe(3)
    expect(bodyOf(be.served, CHECK, 2)?.rule).toEqual(CART_RULE)
    expect(be.store.fresh).toBe(true)
  })

  it('arriving with ?drop=1 starts in that pending state: the first check is already of the shorter rule', async () => {
    const be = await opened({}, { drop: 1 })
    expect(be.store.removed).toEqual([1])
    expect(be.store.dirty).toBe(true)
    expect(bodyOf(be.served, CHECK, 0)?.rule).toEqual({ conditions: [CART_RULE.conditions[0], CART_RULE.conditions[2]] })
    expect(be.store.conditions.map((c) => c.removed)).toEqual([false, true, false])
  })

  it.each([[7], [-1], [1.5], [Number.NaN]])('a drop of %s is not a condition of this rule and is ignored', async (drop) => {
    const be = await opened({}, { drop })
    expect(be.store.removed).toEqual([])
    expect(be.store.dirty).toBe(false)
  })

  it('every condition can be taken off: the server says what it makes of an empty rule', async () => {
    const be = await opened({
      [CHECK]: (_u, init) => {
        const rule = (JSON.parse(String(init?.body)) as { rule?: { conditions: unknown[] } }).rule
        return rule?.conditions.length === 0
          ? checkOf({ ok: false, issues: [{ field: 'rule.conditions', code: 'empty', message: 'a rule needs at least one condition' }], audience: null })
          : checkOf()
      },
    })
    ;[0, 1, 2].forEach((i) => be.store.removeCondition(i))
    await waitForCheck()
    expect(bodyOf(be.served, CHECK, 1)?.rule).toEqual({ conditions: [] })
    expect(be.store.issues.map((i) => i.field)).toEqual(['rule.conditions'])
    expect(be.store.canContinue).toBe(false)
  })
})

describe('the sample', () => {
  it('can be asked for again without losing what is being edited', async () => {
    let fail = true
    const be = await opened({ [`${PATH}/sample`]: () => (fail ? problemResponse(503, { code: 'unavailable', detail: 'try again' }) : { rule_version: 2, customers: [] }) })
    expect(be.store.sample.status).toBe('error')
    be.store.edit('sms_body', 'yarım kalan metin')
    fail = false
    await be.store.retrySample()
    expect(be.store.sample.status).toBe('ready')
    expect(be.store.working.sms_body).toBe('yarım kalan metin')
  })
})

describe('row 5: the versioned save', () => {
  it('sends the version it was opened at and only what changed, and then holds the version the server gave back', async () => {
    const be = await opened()
    be.store.edit('sms_body', 'Selam {{first_name}}, kısa ve öz.')
    expect(await be.store.save()).toBe(true)
    expect(bodyOf(be.served, PATCH, 0)).toEqual({ version: 2, sms_body: 'Selam {{first_name}}, kısa ve öz.' })
    expect(be.store.campaign?.version).toBe(3)
    expect(be.store.dirty).toBe(false)
    be.store.edit('email_subject', 'Yeni konu')
    expect(await be.store.save()).toBe(true)
    expect(bodyOf(be.served, PATCH, 1)).toEqual({ version: 3, email_subject: 'Yeni konu' })
  })

  it('a rename is a change like any other', async () => {
    const be = await opened()
    be.store.edit('name', 'Sepet hatırlatma')
    await be.store.save()
    expect(bodyOf(be.served, PATCH)).toEqual({ version: 2, name: 'Sepet hatırlatma' })
  })

  it('saves nothing twice: a second press while the first is in flight sends no second request', async () => {
    let gate: ReturnType<typeof held<Campaign>> | undefined
    const be = await opened({
      [PATCH]: (_u, init) => {
        gate = held<Campaign>(init)
        return gate.handler
      },
    })
    be.store.edit('sms_body', 'x')
    const first = be.store.save()
    expect(be.store.saving).toBe(true)
    expect(await be.store.save()).toBe(false)
    gate!.release(savedCampaign({ version: 3, sms_body: 'x' }))
    expect(await first).toBe(true)
    expect(count(be, PATCH)).toBe(1)
    expect(be.store.saving).toBe(false)
  })

  it('a conflict keeps the text on screen; Reload takes the server\'s version', async () => {
    const be = await opened({ [PATCH]: () => conflict() })
    be.store.edit('sms_body', 'benim metnim')
    be.server.campaign = savedCampaign({ version: 3, sms_body: 'başkasının metni' })
    expect(await be.store.save()).toBe(false)
    expect(be.store.notice).toBe('conflict')
    expect(be.store.working.sms_body).toBe('benim metnim')
    expect(be.store.dirty).toBe(true)

    await be.store.reload()
    expect(be.store.notice).toBeNull()
    expect(be.store.working.sms_body).toBe('başkasının metni')
    expect(be.store.campaign?.version).toBe(3)
    expect(be.store.dirty).toBe(false)
  })

  it('a refusal while Claude holds the draft (a 409 whose campaign says composing) disables editing and waits for the lease', async () => {
    const be = await opened({ [PATCH]: () => conflict() })
    be.store.edit('sms_body', 'benim metnim')
    be.server.campaign = savedCampaign({ composing: true })
    expect(await be.store.save()).toBe(false)
    expect(be.store.notice).toBe('composing')
    expect(be.store.composing).toBe(true)
    be.store.edit('sms_body', 'daha fazla')
    expect(be.store.working.sms_body).toBe('benim metnim') // editing is off until the lease ends

    await be.store.refresh()
    expect(be.store.composing).toBe(true) // still held: still waiting

    be.server.campaign = savedCampaign({ composing: false, version: 4, sms_body: 'Claude yazdı' })
    await be.store.refresh()
    // The marketer had an unsaved edit and the draft moved on under it: that is a conflict, text kept.
    expect(be.store.composing).toBe(false)
    expect(be.store.notice).toBe('conflict')
    expect(be.store.working.sms_body).toBe('benim metnim')
  })

  it('a lease that ends with the draft unchanged (the run was stopped) is no conflict: the unsaved text can be saved', async () => {
    const be = await opened({ [PATCH]: () => conflict() })
    be.store.edit('sms_body', 'benim metnim')
    be.server.campaign = savedCampaign({ composing: true })
    await be.store.save()
    expect(be.store.notice).toBe('composing')
    be.server.campaign = savedCampaign({ composing: false }) // the same version 2: nothing was written
    await be.store.refresh()
    expect(be.store.composing).toBe(false)
    expect(be.store.notice).toBeNull()
    expect(be.store.working.sms_body).toBe('benim metnim')
    expect(be.store.dirty).toBe(true)
  })

  it('the code `composing`, if the server says it, is believed as it is', async () => {
    const be = await opened({ [PATCH]: () => problemResponse(409, { code: 'composing', detail: 'Claude is already working on this campaign; wait for it to finish' }) })
    be.store.edit('sms_body', 'benim metnim')
    be.server.campaign = savedCampaign({ composing: true })
    await be.store.save()
    expect(be.store.notice).toBe('composing')
    expect(be.store.composing).toBe(true)
  })

  it('opening a draft that Claude is writing: editing is off, nothing is checked, and the lease ending adopts what Claude wrote', async () => {
    const be = await opened({}, { campaign: savedCampaign({ composing: true }) })
    expect(be.store.composing).toBe(true)
    expect(checks(be)).toBe(0)
    be.server.campaign = savedCampaign({ composing: false, version: 3, sms_body: 'Claude yazdı' })
    await be.store.refresh()
    await flushPromises()
    expect(be.store.composing).toBe(false)
    expect(be.store.working.sms_body).toBe('Claude yazdı')
    expect(be.store.notice).toBeNull()
    expect(checks(be)).toBe(1)
  })

  it('a refusal because the campaign has been approved meanwhile says where to go, not "conflict"', async () => {
    const be = await opened({ [PATCH]: () => conflict() })
    be.store.edit('sms_body', 'x')
    be.server.campaign = savedCampaign({ status: 'approving', version: 3 })
    await be.store.save()
    expect(be.store.redirect).toBe('live')
  })

  it('a refusal at the same version is neither a conflict nor a lease: the text stays and the save can be pressed again', async () => {
    const be = await opened({ [PATCH]: () => conflict() })
    be.store.edit('sms_body', 'x')
    await be.store.save() // the server still holds version 2, a draft, not composing: the lease lapsed between the two
    expect(be.store.notice).toBe('unavailable')
    expect(be.store.working.sms_body).toBe('x')
    expect(be.store.dirty).toBe(true)
  })

  it('a draft the server refuses (422) says nothing was saved and shows the issues on their fields', async () => {
    let n = 0
    const be = await opened({
      [PATCH]: () => invalidDraft([TOO_LONG_SMS]),
      [CHECK]: () => (n++ === 0 ? checkOf() : failingCheck()),
    })
    be.store.edit('sms_body', 'çok uzun '.repeat(30))
    expect(await be.store.save()).toBe(false)
    expect(be.store.notice).toBe('invalid')
    await flushPromises()
    expect(be.store.issues).toEqual([TOO_LONG_SMS])
    expect(be.store.dirty).toBe(true)
    expect(be.store.campaign?.version).toBe(2)
  })

  it('a save the server could not answer keeps the text and the unsaved state, and can be pressed again', async () => {
    let fail = true
    const be = await opened({
      [PATCH]: (_u, init) => {
        if (fail) return problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' })
        return savedCampaign({ version: 3, sms_body: JSON.parse(String(init?.body)).sms_body })
      },
    })
    be.store.edit('sms_body', 'x')
    expect(await be.store.save()).toBe(false)
    expect(be.store.notice).toBe('unavailable')
    expect(be.store.working.sms_body).toBe('x')
    expect(be.store.saving).toBe(false)
    fail = false
    expect(await be.store.save()).toBe(true)
    expect(be.store.notice).toBeNull()
  })

  it('a campaign deleted under the editor is a notice of its own', async () => {
    const be = await opened({ [PATCH]: () => problemResponse(404, { code: 'not_found', detail: 'no such campaign' }) })
    be.store.edit('sms_body', 'x')
    await be.store.save()
    expect(be.store.notice).toBe('missing')
  })

  it('an edit that clears the notice of a refused draft: the marketer is fixing it', async () => {
    const be = await opened({ [PATCH]: () => invalidDraft([TOO_LONG_SMS]), [CHECK]: () => failingCheck() })
    be.store.edit('sms_body', 'uzun')
    await be.store.save()
    expect(be.store.notice).toBe('invalid')
    be.store.edit('sms_body', 'kısa')
    expect(be.store.notice).toBeNull()
  })
})

describe('row 6: what changed, and Reset to Claude\'s draft', () => {
  it('reads Claude\'s last proposal and diffs every field of the copy against what is in the editor', async () => {
    const be = await opened()
    expect(be.store.proposal?.sms_body).toBe(SMS)
    expect(be.store.diffs?.sms_body).toEqual([{ kind: 'same', text: SMS }]) // not yet edited
    be.store.edit('sms_body', SMS.replace('seni bekliyor', 'seni çağırıyor'))
    const parts = be.store.diffs!.sms_body
    expect(parts.filter((p) => p.kind === 'del').map((p) => p.text.trim())).toEqual(['bekliyor!'])
    expect(parts.filter((p) => p.kind === 'ins').map((p) => p.text.trim())).toEqual(['çağırıyor!'])
    expect(be.store.diffs?.email_subject).toEqual([{ kind: 'same', text: SUBJECT }])
  })

  it('without a proposal there is nothing to compare with: no diffs at all', async () => {
    const be = await opened({ [`${PATH}/proposal`]: () => NO_PROPOSAL })
    expect(be.store.proposal).toBeNull()
    expect(be.store.diffs).toBeNull()
    be.store.resetToProposal()
    expect(be.store.working.sms_body).toBe(SMS) // nothing to reset to
  })

  it('a proposal that could not be read is the same as none: the editor still works', async () => {
    const be = await opened({ [`${PATH}/proposal`]: () => problemResponse(503, { code: 'unavailable', detail: 'try again' }) })
    expect(be.store.proposal).toBeNull()
    expect(be.store.loadStatus).toBe('ready')
  })

  it('Reset puts Claude\'s text back in the editor and saves nothing: it is saved when the marketer saves', async () => {
    const be = await opened({ [`${PATH}/proposal`]: () => proposalAnswer({ sms_body: 'Claude\'un ilk taslağı {{first_name}}' }) })
    // The draft on the server was edited since Claude proposed it: the saved text differs from the proposal.
    expect(be.store.dirty).toBe(false)
    be.store.resetToProposal()
    expect(be.store.working.sms_body).toBe('Claude\'un ilk taslağı {{first_name}}')
    expect(be.store.dirty).toBe(true)
    expect(count(be, PATCH)).toBe(0)
    await waitForCheck()
    expect(bodyOf(be.served, CHECK, 1)).toMatchObject({ sms_body: 'Claude\'un ilk taslağı {{first_name}}' })
    expect(be.store.diffs?.sms_body).toEqual([{ kind: 'same', text: 'Claude\'un ilk taslağı {{first_name}}' }])
  })

  it('knows whether the editor differs from Claude\'s draft, so Reset has something to do', async () => {
    const be = await opened()
    expect(be.store.differsFromProposal).toBe(false)
    be.store.edit('email_body', BODY + ' Ek not.')
    expect(be.store.differsFromProposal).toBe(true)
    be.store.resetToProposal()
    expect(be.store.differsFromProposal).toBe(false)
  })

  it('does not reset the name or the rule: they have their own controls', async () => {
    const be = await opened({ [`${PATH}/proposal`]: () => proposalAnswer({ name: 'Claude\'un adı' }) })
    be.store.edit('name', 'Benim adım')
    be.store.edit('sms_body', 'başka bir metin') // so that there is something to reset
    be.store.removeCondition(0)
    be.store.resetToProposal()
    expect(be.store.working.sms_body).toBe(SMS)
    expect(be.store.working.name).toBe('Benim adım')
    expect(be.store.removed).toEqual([0])
  })
})

describe('row 7: the way on', () => {
  it('opens only when the latest check is ok, it answers the text on screen and the text is saved', async () => {
    const be = await opened()
    expect(be.store.canContinue).toBe(true)

    be.store.edit('sms_body', 'yeni metin')
    expect(be.store.canContinue).toBe(false) // unsaved, and the check is stale
    await waitForCheck()
    expect(be.store.fresh).toBe(true)
    expect(be.store.canContinue).toBe(false) // checked, but not saved
    await be.store.save()
    expect(be.store.canContinue).toBe(true)
  })

  it('stays shut for a draft that has just been loaded until the server has checked it: saved text is not yet checked text', async () => {
    let gate: ReturnType<typeof held<Check>> | undefined
    let n = 0
    const be = await opened({
      [CHECK]: (_u, init) => {
        if (n++ < 1) return checkOf()
        gate = held<Check>(init)
        return gate.handler
      },
      [PATCH]: () => conflict(),
    })
    be.store.edit('sms_body', 'benim metnim')
    be.server.campaign = savedCampaign({ version: 3, sms_body: 'başkasının metni' })
    await be.store.save()
    const reloading = be.store.reload()
    await flushPromises()
    expect(be.store.dirty).toBe(false) // the server's text is the saved text
    expect(be.store.canContinue).toBe(false) // ... and nobody has checked it yet
    gate!.release(checkOf())
    await reloading
    expect(be.store.canContinue).toBe(true)
  })

  it('stays shut while the check says there is a problem', async () => {
    const be = await opened({ [CHECK]: () => failingCheck() })
    expect(be.store.fresh).toBe(true)
    expect(be.store.canContinue).toBe(false)
  })

  it('stays shut for a campaign with no audience or no message yet, whatever else the check says: there is nothing to approve', async () => {
    const warns = (code: string) => ({ [CHECK]: () => checkOf({ warnings: [{ code, message: 'The server\'s words' }] }) })
    for (const code of ['no_rule', 'no_copy']) {
      setActivePinia(createPinia())
      const be = await opened(warns(code))
      expect(be.store.check?.ok).toBe(true)
      expect(be.store.canContinue).toBe(false)
      expect(be.store.incomplete).toBe(true)
    }
    setActivePinia(createPinia())
    const fine = await opened({ [CHECK]: () => checkOf({ warnings: [{ code: 'sms_ucs2', message: 'a quiet note' }] }) })
    expect(fine.store.incomplete).toBe(false)
    expect(fine.store.canContinue).toBe(true)
  })

  it('stays shut while a save is in flight and while Claude holds the draft', async () => {
    const be = await opened()
    be.store.edit('sms_body', 'x')
    await waitForCheck()
    const saving = be.store.save()
    expect(be.store.canContinue).toBe(false)
    await saving

    be.server.campaign = campaignOf({ ...be.server.campaign, composing: true })
    await be.store.refresh()
    expect(be.store.canContinue).toBe(false)
  })
})


describe('FE9: a scheduled campaign is read-only (D-023)', () => {
  it('opens as scheduled with no redirect and no check, sample or proposal (the server would refuse them), and nothing can be saved or continued', async () => {
    const be = await opened({}, { campaign: scheduledCampaign() })
    expect(be.store.redirect).toBeNull()
    expect(be.store.loadStatus).toBe('ready')
    expect(be.store.scheduled).toBe(true)
    expect(be.store.sendAt).toBe('2026-11-27T14:00:00Z')
    expect(be.store.locked).toBe(true)
    expect(checks(be)).toBe(0)
    expect(count(be, `GET ${PATH}/sample`)).toBe(0)
    expect(count(be, `GET ${PATH}/proposal`)).toBe(0)
    expect(be.store.canContinue).toBe(false)
  })

  it('a link that asks to take a rule off (?drop) changes nothing on a scheduled campaign: it is not dirty, and cannot be saved', async () => {
    const be = await opened({}, { campaign: scheduledCampaign(), drop: 0 })
    expect(be.store.removed).toEqual([])
    expect(be.store.dirty).toBe(false)
  })

  it('a draft is not locked by it, and Claude holding the draft still locks', async () => {
    const be = await opened()
    expect(be.store.scheduled).toBe(false)
    expect(be.store.locked).toBe(false)
    const held = await opened({}, { campaign: savedCampaign({ composing: true }) })
    expect(held.store.locked).toBe(true)
    expect(held.store.scheduled).toBe(false)
  })

  it('a save that meets a 409 `scheduled` reads the campaign and shows it as scheduled, with no conflict notice', async () => {
    const be = await opened({ [PATCH]: () => problemResponse(409, { code: 'scheduled', detail: 'the campaign is scheduled; unschedule it to change it' }) })
    be.store.working.sms_body = 'Yeni metin {{first_name}}'
    be.server.campaign = scheduledCampaign()
    await be.store.save()
    expect(be.store.scheduled).toBe(true)
    expect(be.store.notice).toBeNull()
    expect(be.store.locked).toBe(true)
  })

  it('a check that meets a 409 `scheduled` does the same', async () => {
    const be = await opened({ [CHECK]: () => problemResponse(409, { code: 'scheduled' }) })
    be.server.campaign = scheduledCampaign()
    be.store.edit('sms_body', 'Yeni metin {{first_name}}')
    await vi.advanceTimersByTimeAsync(CHECK_DEBOUNCE_MS)
    await flushPromises()
    expect(be.store.scheduled).toBe(true)
    expect(be.store.notice).toBeNull()
  })

  it('cancelling the schedule sends the scheduled version, and the draft comes back editable and is checked again', async () => {
    const be = await opened({ [UNSCHEDULE]: () => savedCampaign({ version: 4, status: 'draft', send_at: null }) }, { campaign: scheduledCampaign() })
    await be.store.cancelSchedule()
    await flushPromises()
    expect(bodyOf(be.served, `POST ${PATH}/unschedule`)).toEqual({ version: 3 })
    expect(be.store.scheduled).toBe(false)
    expect(be.store.locked).toBe(false)
    expect(be.store.campaign?.version).toBe(4)
    expect(checks(be)).toBe(1)
    expect(be.store.cancelling).toBe(false)
  })

  it('a cancel that lost to the start goes to the live send', async () => {
    const be = await opened({ [UNSCHEDULE]: () => problemResponse(409, { code: 'conflict' }) }, { campaign: scheduledCampaign() })
    be.server.campaign = savedCampaign({ status: 'approving', send_at: null })
    await be.store.cancelSchedule()
    expect(be.store.redirect).toBe('live')
  })

  it('a cancel that failed leaves it scheduled and says why, so the button can be pressed again', async () => {
    const be = await opened({ [UNSCHEDULE]: () => problemResponse(503, { code: 'unavailable', detail: 'try later' }) }, { campaign: scheduledCampaign() })
    await be.store.cancelSchedule()
    expect(be.store.scheduled).toBe(true)
    expect(be.store.notice).toBe('unavailable')
    expect(be.store.noticeError?.problem.detail).toBe('try later')
    expect(be.store.cancelling).toBe(false)
  })
})
