import { describe, expect, it } from 'vitest'
import { useMounts } from '@/test/mounting'
import DpStatusPill from './DpStatusPill.vue'

const mountDs = useMounts()

describe('DpStatusPill (FE2b row 1)', () => {
  it.each(['draft', 'approving', 'sending', 'completed', 'failed', 'scheduled'])('campaign status %s is a round .dp-status with its word', (status) => {
    const w = mountDs(DpStatusPill, { props: { status } })
    expect(w.element.tagName).toBe('SPAN')
    expect(w.classes()).toEqual(['dp-status', `dp-status--${status}`])
    expect(w.text()).toBe(status)
  })

  it.each(['queued', 'sending', 'accepted', 'delivered', 'undelivered', 'failed', 'skipped'])('message state %s is a square .dp-state with its word', (status) => {
    const w = mountDs(DpStatusPill, { props: { status, kind: 'message' } })
    expect(w.classes()).toEqual(['dp-state', `dp-state--${status}`])
    expect(w.text()).toBe(status)
  })

  it('the two families never share a class even for the names they share (sending, failed)', () => {
    const campaign = mountDs(DpStatusPill, { props: { status: 'sending' } })
    const message = mountDs(DpStatusPill, { props: { status: 'sending', kind: 'message' } })
    expect(campaign.classes()).not.toContain('dp-state')
    expect(message.classes()).not.toContain('dp-status')
  })

  it('a status the map does not know is neutral and still says what it is', () => {
    const w = mountDs(DpStatusPill, { props: { status: 'paused' } })
    expect(w.classes()).toEqual(['dp-status'])
    expect(w.text()).toBe('paused')
    const m = mountDs(DpStatusPill, { props: { status: 'bounced', kind: 'message' } })
    expect(m.classes()).toEqual(['dp-state', 'app-state--unknown'])
    expect(m.text()).toBe('bounced')
  })

  it('an unknown name is shown as text, never as markup or as a class', () => {
    const w = mountDs(DpStatusPill, { props: { status: '<b class="x">hi</b>' } })
    expect(w.find('b').exists()).toBe(false)
    expect(w.classes()).toEqual(['dp-status'])
  })
})
