import type { Condition } from '@/api'

// A condition in English, word for word as internal/segment/describe.go writes it. The server
// labels the funnel's steps with that function, so a chip made here and its funnel row read alike;
// rule.test.ts is the Go test table.

const orZero = (n: number | undefined) => n ?? 0

const bound = (op: string) => (op === 'lte' ? 'at most' : 'at least')
const lastDays = (d: number) => (d === 1 ? 'in the last day' : `in the last ${d} days`)

/** 5000 -> "5,000", 1234567.5 -> "1,234,567.50": grouped, never rounded, at least two decimals when there are any. */
function formatAmount(v: number): string {
  const [whole = '', frac] = Math.abs(v).toString().split('.')
  const grouped = whole.replace(/\B(?=(\d{3})+(?!\d))/g, ',')
  const decimals = frac === undefined ? '' : `.${frac.padEnd(2, '0')}`
  return `${v < 0 ? '-' : ''}${grouped}${decimals}`
}

function eventWording(event: string): { did: string; noun: string } {
  switch (event) {
    case 'cart_add':
      return { did: 'added to cart', noun: 'cart addition' }
    case 'purchase':
      return { did: 'purchased', noun: 'purchase' }
    case 'product_view':
      return { did: 'viewed a product', noun: 'product view' }
  }
  const name = event.replaceAll('_', ' ')
  return { did: name, noun: name }
}

function describeEvent(c: Condition): string {
  const { did, noun } = eventWording(c.event ?? '')
  const window = lastDays(orZero(c.days))
  if (c.op === 'not_occurred_within_days') return `no ${noun} ${window}`
  const n = orZero(c.min_count)
  return n > 1 ? `${did} at least ${n} times ${window}` : `${did} ${window}`
}

function describeAttribute(c: Condition): string {
  const values = c.values ?? []
  const neg = c.op === 'not_in' ? 'not ' : ''
  return values.length === 1 ? `${c.field} is ${neg}${values[0]}` : `${c.field} is ${neg}one of ${values.join(', ')}`
}

/**
 * One condition for people, as a chip's text. It never throws on a condition that was not
 * validated (a missing number reads as zero, as on the server), and says so when it does not know the kind.
 */
export function describeCondition(c: Condition): string {
  switch (c.type) {
    case 'attribute':
      return describeAttribute(c)
    case 'number':
      return `${c.field} ${bound(c.op)} ${orZero(c.value)}`
    case 'event':
      return describeEvent(c)
    case 'spend':
      return `spent ${bound(c.op)} ${formatAmount(orZero(c.amount))} TRY ${lastDays(orZero(c.days))}`
    case 'customer': {
      // How many, never which: an id means nothing to a marketer.
      const n = (c.ids ?? []).length
      return n === 1 ? 'customer is a specific customer' : `customer is one of ${n} specific customers`
    }
  }
  return 'an unrecognised condition'
}
