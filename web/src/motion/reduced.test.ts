import { afterEach, describe, expect, it, vi } from 'vitest'
import { reduced } from './reduced'

afterEach(() => document.documentElement.removeAttribute('data-dp-reduced'))

describe('reduced', () => {
  it('is false when nothing asks for reduced motion', () => {
    expect(reduced()).toBe(false)
  })

  it('follows data-dp-reduced on <html>, the galleries\' preview switch', () => {
    document.documentElement.setAttribute('data-dp-reduced', '')
    expect(reduced()).toBe(true)
    document.documentElement.removeAttribute('data-dp-reduced')
    expect(reduced()).toBe(false)
  })

  it('follows the OS setting', () => {
    const matchMedia = vi.fn((q: string) => ({ matches: q === '(prefers-reduced-motion: reduce)' }))
    vi.stubGlobal('matchMedia', matchMedia)
    expect(reduced()).toBe(true)
    expect(matchMedia).toHaveBeenCalledWith('(prefers-reduced-motion: reduce)')
    vi.stubGlobal('matchMedia', () => ({ matches: false }))
    expect(reduced()).toBe(false)
  })

  it('reads a failing matchMedia as "not reduced"', () => {
    vi.stubGlobal('matchMedia', () => {
      throw new Error('blocked')
    })
    expect(reduced()).toBe(false)
  })
})
