import { describe, expectTypeOf, it } from 'vitest'
import type {
  Audience,
  AudienceEvent,
  AppInfo,
  Campaign,
  CampaignSummary,
  Channel,
  ComposeCancel,
  ComposeRun,
  ComposeRuns,
  Funnel,
  FunnelWithout,
  ProposalAnswer,
  ProposalEvent,
  Rule,
  Snapshot,
  StepEvent,
} from './types'

// T14: the four additions the backend made for the screens, and the cancel answer. The assertions
// are on types, so `npm run typecheck` is what fails when a wire shape drifts from the Go side
// (internal/campaign/api/shapes.go, app.go; internal/campaign/live/hub.go; internal/composer/events.go).
describe('wire types of T14', () => {
  it('a campaign in the list says why it failed, which channels it uses and whether it has a rule', () => {
    expectTypeOf<CampaignSummary['failure_reason']>().toEqualTypeOf<string | null>()
    // The same list as the detail view's channels, so a screen reads both alike.
    expectTypeOf<CampaignSummary['channels']>().toEqualTypeOf<Campaign['channels']>()
    expectTypeOf<CampaignSummary['channels']>().toEqualTypeOf<Channel[]>()
    expectTypeOf<CampaignSummary['has_rule']>().toEqualTypeOf<boolean>()
  })

  it('a step event carries the number of its tool call', () => {
    expectTypeOf<StepEvent['seq']>().toEqualTypeOf<number>()
  })

  it('a live snapshot carries each enabled channel throttle, or null', () => {
    expectTypeOf<Snapshot['pacing']>().toEqualTypeOf<Partial<Record<Channel, { paused: boolean; paused_until: string | null }>> | null>()
  })

  it('the app answer carries the CRM size, or null before the catalog is read', () => {
    expectTypeOf<AppInfo['customers']>().toEqualTypeOf<number | null>()
  })

  it('a cancelled compose run is answered with its id', () => {
    expectTypeOf<ComposeCancel>().toEqualTypeOf<{ run_id: string }>()
  })
})

// T15: the overlap of the two channels, counted by the CRM (internal/crm/contract, internal/campaign/domain,
// internal/composer/events.go, internal/campaign/api/funnel.go) and the two read routes.
describe('wire types of T15', () => {
  it('a stored audience says how many consented to both channels, or null when it was saved before that was counted', () => {
    expectTypeOf<Audience['both']>().toEqualTypeOf<number | null>()
    expectTypeOf<Campaign['audience']>().toEqualTypeOf<Audience | null>()
  })

  it('the numbers of a fresh count always carry the overlap', () => {
    expectTypeOf<AudienceEvent['both']>().toEqualTypeOf<number>()
    expectTypeOf<ProposalEvent['count']['both']>().toEqualTypeOf<number>()
  })

  it('a funnel step carries the overlap, null for everyone; the leave-one-outs do not', () => {
    expectTypeOf<Funnel['steps'][number]['both']>().toEqualTypeOf<number | null>()
    expectTypeOf<FunnelWithout>().not.toHaveProperty('both')
  })

  it('Claude\'s last proposal is the whole draft, or null; its rule is null when it was stored without one', () => {
    expectTypeOf<ProposalAnswer['proposal']>().toEqualTypeOf<{
      name: string
      rule: Rule | null
      rule_description: string
      sms_body: string
      email_subject: string
      email_body: string
    } | null>()
  })

  it('a compose run record says how it went and what it cost, and holds no text', () => {
    expectTypeOf<ComposeRun>().toEqualTypeOf<{
      kind: 'brief' | 'message' | 'answer'
      end: 'proposed' | 'question' | 'failed' | 'canceled'
      failure_code: string | null
      turns: number
      repairs: number
      tokens: { input: number; output: number; cache_read: number; cache_write: number }
      started_at: string
      finished_at: string
      user: string
    }>()
    expectTypeOf<ComposeRuns>().toEqualTypeOf<{ runs: ComposeRun[] }>()
  })
})
