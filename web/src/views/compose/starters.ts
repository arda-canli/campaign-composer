import { EXAMPLE_BRIEFS } from '../campaigns/examples'

const [cart = '', loyal = '', birthday = ''] = EXAMPLE_BRIEFS

/**
 * The three examples beside the brief (the approved mock's, the same briefs as the empty Campaigns
 * screen). The first is the spec's own brief, tone included: "friendly but short" is part of what
 * the marketer says, and the copy follows it.
 */
export const STARTERS: ReadonlyArray<{ kicker: string; text: string }> = [
  { kicker: 'Cart reminder · the example brief', text: `${cart} Samimi ama kısa olsun.` },
  { kicker: 'Thank loyal shoppers', text: loyal },
  { kicker: 'Birthday gift voucher', text: birthday },
]
