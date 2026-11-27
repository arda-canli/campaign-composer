import { describe, expect, it } from 'vitest'
import { useMounts } from '@/test/mounting'
import DpEmpty from './DpEmpty.vue'

const mountDs = useMounts()

describe('DpEmpty (FE2b row 1)', () => {
  it('renders the gallery structure: decorative art, title, text and an action', () => {
    const w = mountDs(DpEmpty, {
      props: { title: 'No campaigns yet', body: 'Write one sentence about who should hear from you and why.' },
      slots: { action: '<a class="dp-btn dp-btn--primary" href="#new">New campaign</a>' },
    })
    expect(w.classes()).toEqual(['dp-empty'])
    const art = w.get('.dp-empty__art')
    expect(art.attributes('aria-hidden')).toBe('true')
    expect(art.findAll('i')).toHaveLength(3)
    expect(w.get('p.dp-empty__title').text()).toBe('No campaigns yet')
    expect(w.get('p.dp-empty__text').text()).toBe('Write one sentence about who should hear from you and why.')
    expect(w.get('a.dp-btn').text()).toBe('New campaign')
  })

  it('takes the body from the default slot too, and leaves out what is not given', () => {
    const w = mountDs(DpEmpty, { props: { title: 'Nothing failed' }, slots: { default: 'Every message was <b>delivered</b>.' } })
    expect(w.get('.dp-empty__text b').text()).toBe('delivered')
    const bare = mountDs(DpEmpty, { props: { title: 'Nothing here' } })
    expect(bare.find('.dp-empty__text').exists()).toBe(false)
    expect(bare.find('a, button').exists()).toBe(false)
  })
})
