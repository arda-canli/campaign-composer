import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { scheduledAtText } from '@/utils/schedule'
import ScheduledBanner from './ScheduledBanner.vue'

const NOW = new Date(2026, 10, 28, 12, 0, 0)
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(NOW)
})
afterEach(() => vi.useRealTimers())

const AT = new Date(2026, 10, 28, 14, 0, 0).toISOString()
const squash = (s: string) => s.replace(/\s+/g, ' ').trim()

describe('ScheduledBanner', () => {
  it('says when it starts and how far off that is, and that cancelling the schedule is how to edit', () => {
    const w = mount(ScheduledBanner, { props: { sendAt: AT } })
    expect(squash(w.text())).toContain(`Scheduled for ${scheduledAtText(AT, NOW)} (in 2 h).`)
    expect(squash(w.text())).toContain('Cancel the schedule to edit.')
    expect(w.attributes('role')).toBe('status')
  })

  it('"in 2 h" moves with the clock of a page left open', async () => {
    const w = mount(ScheduledBanner, { props: { sendAt: AT } })
    vi.setSystemTime(new Date(2026, 10, 28, 13, 40, 0))
    vi.advanceTimersByTime(15_000)
    await w.vm.$nextTick()
    expect(squash(w.text())).toContain('(in 20 min)')
  })

  it('has a Cancel schedule button that asks to cancel, once, and is off while the cancel is out', async () => {
    const w = mount(ScheduledBanner, { props: { sendAt: AT } })
    await w.get('[data-sched="cancel"]').trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
    await w.setProps({ busy: true })
    await w.get('[data-sched="cancel"]').trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
  })

  it('without a time in the answer it still says scheduled, and names no time', () => {
    const w = mount(ScheduledBanner, { props: { sendAt: null } })
    expect(squash(w.text())).toContain('Scheduled. Cancel the schedule to edit.')
    expect(squash(w.text())).not.toContain('(in')
  })

  it('a cancel that did not go through says so beside the button', () => {
    const w = mount(ScheduledBanner, { props: { sendAt: AT, error: 'The database is busy.' } })
    expect(w.get('[data-sched="error"]').text()).toBe('The database is busy.')
  })
})
