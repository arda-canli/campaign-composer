import { describe, expect, it } from 'vitest'
import { shortId, shortKey } from './ids'

describe('ids (FE6 row 8)', () => {
  it('a message id is written as # and the first group of its uuid', () => {
    expect(shortId('9b2e6c1d-3f4a-5c8e-a1b2-7d4e0f6a9c35')).toBe('#9b2e6c1d')
  })

  it('a key is written as its first and last groups, and a short one as it is', () => {
    expect(shortKey('9b2e6c1d-3f4a-5c8e-a1b2-7d4e0f6a9c35')).toBe('9b2e6c1d-…-7d4e0f6a9c35')
    expect(shortKey('abc')).toBe('abc')
  })
})
