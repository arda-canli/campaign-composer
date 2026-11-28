import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLocale } from '@/i18n'
import { englishLeftovers } from '@/test/i18n'
import ScheduledBanner from './ScheduledBanner.vue'

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date(2026, 10, 28, 12, 0, 0))
  setLocale('tr')
})
afterEach(() => vi.useRealTimers())

describe('ScheduledBanner in Turkish', () => {
  it('says when it starts, how far off that is, and how to edit', () => {
    const at = new Date(2026, 10, 28, 14, 0, 0).toISOString()
    const w = mount(ScheduledBanner, { props: { sendAt: at, error: 'Zamanlama iptal edilemedi.' } })
    const text = w.text().replace(/\s+/g, ' ')
    expect(text).toContain('28 Kas 14:00 için zamanlandı (2 sa sonra).')
    expect(text).toContain('Düzenlemek için zamanlamayı iptal edin.')
    expect(w.get('[data-sched="cancel"]').text()).toBe('Zamanlamayı iptal et')
    expect(englishLeftovers(text)).toEqual([])
  })

  it('has a bare title without a time', () => {
    expect(mount(ScheduledBanner, { props: { sendAt: null } }).text()).toContain('Zamanlandı.')
  })
})
