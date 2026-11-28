import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import type { MessageDetail } from '@/api'
import { messageDetail } from '@/test/liveFixtures'
import MessageView from './MessageView.vue'

// D-024 on the message inspector: which language the person speaks, which language their copy was in, and, when
// they differ, that the person was sent the main copy for want of one of their own.

const view = (over: Partial<MessageDetail>) => mount(MessageView, { props: { detail: messageDetail(over) }, global: { plugins: [createPinia()] } })
const line = (w: ReturnType<typeof view>) => w.get('[data-lv="language-line"]').text().replace(/\s+/g, ' ').trim()

describe('the language of a message', () => {
  it('a person who speaks the language of the copy they were sent', () => {
    const w = view({ language: 'en', copy_language: 'en' })
    expect(line(w)).toBe('Speaks English · sent the English copy')
    expect(w.get('[data-lv="language-line"]').attributes('data-fallback')).toBeUndefined()
  })

  it('a person with no copy of their own says so: the main copy was the fallback, and in which language', () => {
    const w = view({ language: 'en', copy_language: 'tr' })
    expect(line(w)).toBe('Speaks English · there was no English copy for this channel, so they were sent the Turkish copy')
    expect(w.get('[data-lv="language-line"]').attributes('data-fallback')).toBe('true')
  })

  it('a person with no recorded language got the main copy, and that is not called a fallback for a language they do not have', () => {
    const w = view({ language: null, copy_language: 'tr' })
    expect(line(w)).toBe('No language recorded · sent the Turkish copy')
    expect(w.get('[data-lv="language-line"]').attributes('data-fallback')).toBeUndefined()
  })

  it('when the language of the copy is not known either, it says so and guesses nothing', () => {
    expect(line(view({ language: 'en', copy_language: null }))).toBe('Speaks English · the language of the copy sent is not known')
    expect(line(view({ language: null, copy_language: null }))).toBe('No language recorded · the language of the copy sent is not known')
  })

  it('the drawer\'s compact receipt shows it too', () => {
    const w = mount(MessageView, { props: { detail: messageDetail({ language: 'tr', copy_language: 'tr' }), compact: true }, global: { plugins: [createPinia()] } })
    expect(w.get('[data-lv="language-line"]').text()).toContain('Speaks Turkish')
  })
})
