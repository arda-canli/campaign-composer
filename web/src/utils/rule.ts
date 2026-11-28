import type { Condition } from '@/api'
import { defineMessages, groupDigits, locale } from '@/i18n'

// A condition in words. English is word for word what internal/segment/describe.go writes: the server
// labels the funnel's steps with that function, so a chip made here and its funnel row read alike
// (rule.test.ts is the Go test table). Turkish is the UI's own wording of the same conditions.

const m = defineMessages(
  {
    attribute: (field: string, values: readonly string[], negated: boolean) => {
      const neg = negated ? 'not ' : ''
      return values.length === 1 ? `${field} is ${neg}${values[0]}` : `${field} is ${neg}one of ${values.join(', ')}`
    },
    field: (name: string) => name,
    number: (field: string, atMost: boolean, value: number) => `${field} ${atMost ? 'at most' : 'at least'} ${value}`,
    lastDays: (d: number) => (d === 1 ? 'in the last day' : `in the last ${d} days`),
    noEvent: (noun: string, window: string) => `no ${noun} ${window}`,
    eventTimes: (did: string, n: number, window: string) => `${did} at least ${n} times ${window}`,
    eventOnce: (did: string, window: string) => `${did} ${window}`,
    events: {
      cart_add: { did: 'added to cart', noun: 'cart addition' },
      purchase: { did: 'purchased', noun: 'purchase' },
      product_view: { did: 'viewed a product', noun: 'product view' },
    },
    spend: (atMost: boolean, amount: string, window: string) => `spent ${atMost ? 'at most' : 'at least'} ${amount} TRY ${window}`,
    oneCustomer: 'customer is a specific customer',
    customers: (n: number) => `customer is one of ${n} specific customers`,
    unknown: 'an unrecognised condition',
  },
  {
    attribute: (field: string, values: readonly string[], negated: boolean) => `${field}: ${values.join(', ')}${negated ? ' hariç' : ''}`,
    field: (name: string) => ({ city: 'şehir', language: 'dil', age: 'yaş' })[name] ?? name,
    number: (field: string, atMost: boolean, value: number) => `${field} ${atMost ? 'en fazla' : 'en az'} ${value}`,
    lastDays: (d: number) => `son ${d} günde`,
    noEvent: (noun: string, window: string) => `${window} ${noun} yok`,
    eventTimes: (did: string, n: number, window: string) => `${window} en az ${n} kez ${did}`,
    eventOnce: (did: string, window: string) => `${window} ${did}`,
    events: {
      cart_add: { did: 'sepete ekledi', noun: 'sepete ekleme' },
      purchase: { did: 'satın aldı', noun: 'satın alma' },
      product_view: { did: 'ürün görüntüledi', noun: 'ürün görüntüleme' },
    },
    spend: (atMost: boolean, amount: string, window: string) => `${window} ${atMost ? 'en fazla' : 'en az'} ${amount} TRY harcadı`,
    oneCustomer: 'belirli bir müşteri',
    customers: (n: number) => `belirli müşteriler (${n})`,
    unknown: 'tanınmayan bir koşul',
  },
)

const orZero = (n: number | undefined) => n ?? 0

/** 5000 -> "5,000" ("5.000" in Turkish), 1234567.5 -> "1,234,567.50": grouped, never rounded, at least two decimals when there are any. */
function formatAmount(v: number): string {
  const [whole = '', frac] = Math.abs(v).toString().split('.')
  const point = locale() === 'tr' ? ',' : '.'
  const decimals = frac === undefined ? '' : `${point}${frac.padEnd(2, '0')}`
  return `${v < 0 ? '-' : ''}${groupDigits(whole)}${decimals}`
}

function eventWording(event: string): { did: string; noun: string } {
  const known: Record<string, { did: string; noun: string }> = m().events
  if (Object.hasOwn(known, event)) return known[event]!
  const name = event.replaceAll('_', ' ')
  return { did: name, noun: name }
}

function describeEvent(c: Condition): string {
  const { did, noun } = eventWording(c.event ?? '')
  const window = m().lastDays(orZero(c.days))
  if (c.op === 'not_occurred_within_days') return m().noEvent(noun, window)
  const n = orZero(c.min_count)
  return n > 1 ? m().eventTimes(did, n, window) : m().eventOnce(did, window)
}

/**
 * One condition for people, as a chip's text. It never throws on a condition that was not
 * validated (a missing number reads as zero, as on the server), and says so when it does not know the kind.
 */
export function describeCondition(c: Condition): string {
  switch (c.type) {
    case 'attribute':
      return m().attribute(m().field(c.field ?? ''), c.values ?? [], c.op === 'not_in')
    case 'number':
      return m().number(m().field(c.field ?? ''), c.op === 'lte', orZero(c.value))
    case 'event':
      return describeEvent(c)
    case 'spend':
      return m().spend(c.op === 'lte', formatAmount(orZero(c.amount)), m().lastDays(orZero(c.days)))
    case 'customer': {
      // How many, never which: an id means nothing to a marketer.
      const n = (c.ids ?? []).length
      return n === 1 ? m().oneCustomer : m().customers(n)
    }
  }
  return m().unknown
}
