import { describe, expect, it } from 'vitest'
import { BODY, campaignOf, CART_DESCRIPTION, CART_RULE, checkOf, ev, savedCampaign, SMS, SUBJECT } from '@/test/composeFixtures'
import { checksOf, chipsOf, fromProposal, fromSaved, warningTitle } from './proposal'

describe('fromProposal (FE4 row 4: the server\'s numbers, not recomputed)', () => {
  it('takes the rule, the description and the counters exactly as the event carries them', () => {
    const view = fromProposal(ev.proposal())
    expect(view).toMatchObject({
      source: 'run',
      name: 'Sepet hatırlatma (İstanbul) · %30',
      rule: CART_RULE,
      description: CART_DESCRIPTION,
      channels: ['sms', 'email'],
      copy: { sms_body: SMS, email_subject: SUBJECT, email_body: BODY },
      count: { total: 1284, sms: 1102, email: 968, longestName: { sms: 9, email: 9 } },
      worstCase: { sms_body: 121, email_subject: 53 },
      sms: { encoding: 'UCS-2', parts: 2, nonGsm: ['ü', 'ı'] },
      warnings: [],
      issues: [],
      version: 2,
    })
  })

  it('knows the language the copy is written in, so it can be marked up as Turkish or English', () => {
    expect(fromProposal(ev.proposal({ language: 'tr' })).language).toBe('tr')
    expect(fromSaved(savedCampaign(), checkOf())?.language).toBeNull()
  })

  it('keeps Claude\'s own summary apart, as Claude\'s words', () => {
    expect(fromProposal(ev.proposal({ audience_summary: 'About 1,284 people.' })).summary).toBe('About 1,284 people.')
  })

  it('has no SMS analysis for a campaign without an SMS', () => {
    const view = fromProposal(ev.proposal({ channels: ['email'], sms_body: '', sms: null, worst_case: { email_subject: 53 } }))
    expect(view.sms).toBeNull()
    expect(view.worstCase).toEqual({ email_subject: 53 })
  })
})

describe('fromSaved: what a reload shows (FE4 behaviour 3)', () => {
  it('is nothing for a campaign that has no draft yet', () => {
    expect(fromSaved(campaignOf(), null)).toBeNull()
    expect(fromSaved(campaignOf({ rule: { conditions: [] } }), null)).toBeNull()
  })

  it('shows the saved rule and copy with the server\'s own check of them', () => {
    const view = fromSaved(savedCampaign(), checkOf())
    expect(view).toMatchObject({
      source: 'saved',
      name: 'Sepet hatırlatma (İstanbul) · %30',
      rule: CART_RULE,
      description: CART_DESCRIPTION,
      summary: null,
      channels: ['sms', 'email'],
      count: { total: 1284, sms: 1102, email: 968, longestName: { sms: 9, email: 9 } },
      worstCase: { sms_body: 121, email_subject: 53 },
      sms: { encoding: 'UCS-2', parts: 2, nonGsm: [] },
      version: 2,
    })
  })

  it('carries the check\'s warnings and issues, so a hand-edited draft is not shown as clean', () => {
    const view = fromSaved(
      savedCampaign(),
      checkOf({ ok: false, issues: [{ field: 'sms_body', code: 'too_long_worst_case', message: 'x' }], warnings: [{ code: 'sms_multipart', message: 'This SMS needs 2 parts.' }] }),
    )
    expect(view?.issues).toHaveLength(1)
    expect(view?.warnings).toEqual([{ code: 'sms_multipart', message: 'This SMS needs 2 parts.' }])
  })

  it('without a check (the crm did not answer) it shows what is saved and claims no worst case', () => {
    const view = fromSaved(savedCampaign(), null)
    expect(view?.worstCase).toEqual({})
    expect(view?.sms).toBeNull()
    expect(view?.count.total).toBe(1284)
  })
})

describe('checksOf: derived from what the proposal carries (FE4 row 4)', () => {
  const texts = (items: ReturnType<typeof checksOf>) => items.map((c) => [c.key, c.ok, c.text])

  it('a valid proposal passes all six, with the worst case of each limited field', () => {
    expect(texts(checksOf(fromProposal(ev.proposal())))).toEqual([
      ['schema', true, 'Schema valid'],
      ['rule', true, 'Rule allow-listed'],
      ['sms', true, 'SMS ≤ 160 for every name · worst 121'],
      ['subject', true, 'Subject ≤ 80 · worst 53'],
      ['vars', true, 'Variables known'],
      ['consent', true, 'Consent filter on'],
    ])
  })

  it('a worst case over the limit fails its check (it cannot come from a validated proposal, but a saved draft can have it)', () => {
    const view = fromSaved(savedCampaign({ sms_body: 'x' }), checkOf({ worst_case: { sms_body: 171, email_subject: 53 } }))!
    const sms = checksOf(view).find((c) => c.key === 'sms')
    expect(sms).toEqual({ key: 'sms', ok: false, text: 'SMS ≤ 160 for every name · worst 171' })
  })

  it('a channel that is not in the campaign has no limit to check', () => {
    const view = fromProposal(ev.proposal({ channels: ['sms'], email_subject: '', email_body: '', worst_case: { sms_body: 121 } }))
    expect(texts(checksOf(view))).toContainEqual(['subject', null, 'No email in this campaign'])
    const emailOnly = fromProposal(ev.proposal({ channels: ['email'], sms_body: '', sms: null, worst_case: { email_subject: 53 } }))
    expect(texts(checksOf(emailOnly))).toContainEqual(['sms', null, 'No SMS in this campaign'])
  })

  it('a worst case the server did not send is not claimed', () => {
    const view = fromSaved(savedCampaign(), null)!
    expect(texts(checksOf(view))).toContainEqual(['sms', null, 'SMS length not re-checked'])
    expect(texts(checksOf(view))).toContainEqual(['subject', null, 'Subject length not re-checked'])
  })

  it('variables are checked against the allow-list in the copy that is shown', () => {
    const view = fromProposal(ev.proposal({ sms_body: 'Merhaba {{nickname}}' }))
    expect(checksOf(view).find((c) => c.key === 'vars')).toEqual({ key: 'vars', ok: false, text: 'Unknown variable: {{nickname}}' })
  })

  it('a rule with no condition is not an allow-listed audience', () => {
    const view = { ...fromProposal(ev.proposal()), rule: { conditions: [] } }
    expect(checksOf(view).find((c) => c.key === 'rule')?.ok).toBe(false)
  })

  it('issues the server found in a saved draft show on the check of their field', () => {
    const view = fromSaved(savedCampaign(), checkOf({ ok: false, issues: [{ field: 'sms_body', code: 'empty', message: 'x' }] }))!
    expect(checksOf(view).find((c) => c.key === 'schema')).toEqual({ key: 'schema', ok: false, text: 'Draft has 1 problem' })
  })
})

describe('warningTitle', () => {
  it.each([
    ['brief_city_not_in_rule', 'The rule may be wider than you asked'],
    ['tiny_audience', 'A very small audience'],
    ['sms_ucs2', 'The SMS goes out as UCS-2'],
    ['sms_multipart', 'The SMS takes several parts'],
    ['no_sms_audience', 'Nobody can get the SMS'],
    ['no_email_audience', 'Nobody can get the email'],
    ['no_rule', 'No audience yet'],
    ['no_copy', 'No message yet'],
    ['a_new_warning', 'Worth a look'],
  ])('%s', (code, title) => expect(warningTitle(code)).toBe(title))
})

describe('chipsOf (FE4 row 4: rule chips from the normalised rule)', () => {
  it('one chip per condition in the rule\'s own order, then the system\'s consent chip', () => {
    expect(chipsOf(CART_RULE)).toEqual([
      { key: '0:city is İstanbul', label: 'city is İstanbul', lang: 'tr' },
      { key: '1:added to cart in the last 30 days', label: 'added to cart in the last 30 days' },
      { key: '2:no purchase in the last 30 days', label: 'no purchase in the last 30 days' },
      { key: 'consent', label: 'consent: SMS / email', system: true },
    ])
  })

  it('marks Turkish text as Turkish and leaves English alone', () => {
    const chips = chipsOf({ conditions: [{ type: 'attribute', field: 'city', op: 'in', values: ['Şişli'] }, { type: 'number', field: 'age', op: 'gte', value: 25 }] })
    expect(chips.map((c) => c.lang)).toEqual(['tr', undefined, undefined])
  })

  it('a rule with no condition still shows the consent chip', () => {
    expect(chipsOf({ conditions: [] })).toEqual([{ key: 'consent', label: 'consent: SMS / email', system: true }])
  })
})
