import { describe, expectTypeOf, it } from 'vitest'
import type { AppInfo, Campaign, CampaignSummary, Channel, ComposeCancel, Snapshot, StepEvent } from './types'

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
