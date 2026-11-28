import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { flap } from './flap'
import { format, group } from './format'

beforeEach(() => setLocale('tr'))

describe('format in Turkish', () => {
  it('groups with a dot', () => {
    expect(format(1284)).toBe('1.284')
    expect(format(-1234567)).toBe('-1.234.567')
    expect(group('0968')).toBe('0.968')
    expect(format(999)).toBe('999')
  })

  it('draws a flap counter with the dot as its separator tile', () => {
    const el = document.createElement('span')
    flap(el, 1284, { duration: 0 })
    expect(el.querySelector('.dp-flap__sep')?.textContent).toBe('.')
    expect(el.querySelector('.dp-sr')?.textContent).toBe('1.284')
  })
})
