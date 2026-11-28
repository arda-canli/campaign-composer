import { EXAMPLE_BRIEFS } from '../campaigns/examples'
import { m } from './messages'

const [cart = '', loyal = '', birthday = ''] = EXAMPLE_BRIEFS

/**
 * The three examples beside the brief (the kickers are chrome and follow the language; the briefs are Turkish data) (the approved mock's, the same briefs as the empty Campaigns
 * screen). The first is the spec's own brief, tone included: "friendly but short" is part of what
 * the marketer says, and the copy follows it.
 */
export function starters(): ReadonlyArray<{ kicker: string; text: string }> {
  const k = m().starters
  return [
    { kicker: k.cart, text: `${cart} Samimi ama kısa olsun.` },
    { kicker: k.loyal, text: loyal },
    { kicker: k.birthday, text: birthday },
  ]
}
