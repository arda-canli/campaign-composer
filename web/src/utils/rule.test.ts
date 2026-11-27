import { describe, expect, it } from 'vitest'
import type { Condition } from '@/api'
import { describeCondition } from './rule'

// The table is internal/segment/describe_test.go (TestDescribeConditions) row for row: the funnel's
// step labels are made on the server with the same wording, so a chip and its funnel row must read alike.
const CASES: Array<[string, Condition, string]> = [
  ['one city', { type: 'attribute', field: 'city', op: 'in', values: ['İstanbul'] }, 'city is İstanbul'],
  ['several cities', { type: 'attribute', field: 'city', op: 'in', values: ['İstanbul', 'Ankara'] }, 'city is one of İstanbul, Ankara'],
  ['one city excluded', { type: 'attribute', field: 'city', op: 'not_in', values: ['İzmir'] }, 'city is not İzmir'],
  ['several cities excluded', { type: 'attribute', field: 'city', op: 'not_in', values: ['İzmir', 'Ankara'] }, 'city is not one of İzmir, Ankara'],
  ['age at least', { type: 'number', field: 'age', op: 'gte', value: 25 }, 'age at least 25'],
  ['age at most', { type: 'number', field: 'age', op: 'lte', value: 40 }, 'age at most 40'],
  ['cart add', { type: 'event', event: 'cart_add', op: 'occurred_within_days', days: 30, min_count: 1 }, 'added to cart in the last 30 days'],
  ['cart add without min_count', { type: 'event', event: 'cart_add', op: 'occurred_within_days', days: 30 }, 'added to cart in the last 30 days'],
  ['cart add several times', { type: 'event', event: 'cart_add', op: 'occurred_within_days', days: 14, min_count: 2 }, 'added to cart at least 2 times in the last 14 days'],
  ['no cart add', { type: 'event', event: 'cart_add', op: 'not_occurred_within_days', days: 30 }, 'no cart addition in the last 30 days'],
  ['purchase', { type: 'event', event: 'purchase', op: 'occurred_within_days', days: 7, min_count: 1 }, 'purchased in the last 7 days'],
  ['purchase several times', { type: 'event', event: 'purchase', op: 'occurred_within_days', days: 90, min_count: 3 }, 'purchased at least 3 times in the last 90 days'],
  ['no purchase', { type: 'event', event: 'purchase', op: 'not_occurred_within_days', days: 30 }, 'no purchase in the last 30 days'],
  ['product view', { type: 'event', event: 'product_view', op: 'occurred_within_days', days: 7, min_count: 1 }, 'viewed a product in the last 7 days'],
  ['no product view', { type: 'event', event: 'product_view', op: 'not_occurred_within_days', days: 7 }, 'no product view in the last 7 days'],
  ['a single day', { type: 'event', event: 'purchase', op: 'occurred_within_days', days: 1, min_count: 1 }, 'purchased in the last day'],
  ['an event with no wording', { type: 'event', event: 'wishlist_add', op: 'occurred_within_days', days: 10, min_count: 1 }, 'wishlist add in the last 10 days'],
  ['no event with no wording', { type: 'event', event: 'wishlist_add', op: 'not_occurred_within_days', days: 10 }, 'no wishlist add in the last 10 days'],
  ['spend at least', { type: 'spend', op: 'gte', amount: 5000, days: 90 }, 'spent at least 5,000 TRY in the last 90 days'],
  ['spend at most', { type: 'spend', op: 'lte', amount: 250, days: 30 }, 'spent at most 250 TRY in the last 30 days'],
  ['spend with thousands groups', { type: 'spend', op: 'gte', amount: 10_000_000, days: 365 }, 'spent at least 10,000,000 TRY in the last 365 days'],
  ['spend with kuruş', { type: 'spend', op: 'gte', amount: 1234567.5, days: 30 }, 'spent at least 1,234,567.50 TRY in the last 30 days'],
  ['spend of zero', { type: 'spend', op: 'lte', amount: 0, days: 30 }, 'spent at most 0 TRY in the last 30 days'],
  ['one customer', { type: 'customer', op: 'in', ids: ['a'] }, 'customer is a specific customer'],
  ['two customers', { type: 'customer', op: 'in', ids: ['a', 'b'] }, 'customer is one of 2 specific customers'],
  ['several customers', { type: 'customer', op: 'in', ids: ['a', 'b', 'c'] }, 'customer is one of 3 specific customers'],
]

describe('describeCondition (FE4 row 4: the rule chips)', () => {
  it.each(CASES)('%s', (_name, condition, want) => {
    expect(describeCondition(condition)).toBe(want)
  })

  it('never throws on a condition that is missing its numbers (the server takes them as zero)', () => {
    expect(describeCondition({ type: 'event', event: 'purchase', op: 'occurred_within_days' })).toBe('purchased in the last 0 days')
    expect(describeCondition({ type: 'number', field: 'age', op: 'gte' })).toBe('age at least 0')
    expect(describeCondition({ type: 'attribute', field: 'city', op: 'in' })).toBe('city is one of ')
  })

  it('says so when it does not know the kind, instead of showing nothing', () => {
    expect(describeCondition({ type: 'future' as Condition['type'], op: 'in' })).toBe('an unrecognised condition')
  })
})
