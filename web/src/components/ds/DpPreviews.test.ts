import { describe, expect, it } from 'vitest'
import { useMounts } from '@/test/mounting'
import DpMail from './DpMail.vue'
import DpPhone from './DpPhone.vue'

const mountDs = useMounts()

const SMS = 'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.'
const SUBJECT = '{{first_name}}, sepetin seni bekliyor: %30 indirim içeride'
const BODY = 'Merhaba {{first_name}},\n\nsepetine eklediğin ürünleri unutmadık. Bugün gece yarısına kadar SEPET30 koduyla %30 indirimli tamamlayabilirsin.\n\nKeyifli alışverişler!'

describe('DpPhone (FE2b row 1)', () => {
  function phone(props: Record<string, unknown> = {}) {
    return mountDs(DpPhone, { props: { text: SMS, vars: { first_name: 'Elif' }, lang: 'tr', ...props } })
  }

  it('is the gallery phone: status bar, header, thread with the bubble, input bar', () => {
    const w = phone({ sender: 'DEMOSHOP', time: '14:02' })
    expect(w.classes()).toEqual(['dp-phone', 'dp-phone--tilt'])
    const screen = w.get('.dp-phone__screen')
    expect(screen.get('.dp-phone__status').text()).toContain('14:02')
    expect(screen.get('.dp-phone__notch').attributes('aria-hidden')).toBe('true')
    const head = screen.get('.dp-phone__head')
    expect(head.get('.dp-avatar').text()).toBe('D')
    expect(head.get('.dp-avatar').attributes('aria-hidden')).toBe('true')
    expect(head.get('b').text()).toBe('DEMOSHOP')
    expect(head.get('small').text()).toBe('Text message · today')
    expect(screen.get('.dp-phone__day').text()).toBe('Today 14:02')
    expect(screen.get('.dp-phone__bar').attributes('aria-hidden')).toBe('true')
  })

  it('shows the SMS rendered for the customer: the variable is replaced by the value', () => {
    const w = phone()
    const bubble = w.get('p.dp-bubble')
    expect(bubble.text()).toBe('Selam Elif, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.')
    expect(bubble.attributes('lang')).toBe('tr')
    expect(bubble.find('.dp-var').exists()).toBe(false)
  })

  it('says the encoding and the parts of what is shown', () => {
    expect(phone().get('.dp-phone__meta').text()).toBe('UCS-2 · 2 parts')
    expect(phone({ text: 'Merhaba {{first_name}}' }).get('.dp-phone__meta').text()).toBe('GSM-7 · 1 part')
  })

  it('follows another customer: a new value re-renders the bubble and the meta', async () => {
    const w = phone()
    await w.setProps({ vars: { first_name: 'Gülşahnur' } })
    expect(w.get('.dp-bubble').text()).toContain('Selam Gülşahnur,')
  })

  it('a variable with no value stays visible as a token, and an unknown one in the error style', () => {
    const w = phone({ text: 'Selam {{first_name}} {{last_name}}', vars: {} })
    const tokens = w.findAll('.dp-bubble .dp-var')
    expect(tokens.map((t) => [t.text(), t.classes().includes('dp-var--invalid')])).toEqual([
      ['{{first_name}}', false],
      ['{{last_name}}', true],
    ])
  })

  it('can be flat instead of tilted', () => {
    expect(phone({ tilt: false }).classes()).toEqual(['dp-phone'])
  })

  it('writes the text as text, never as markup', () => {
    const w = phone({ text: '<img src=x onerror=alert(1)> {{first_name}}' })
    expect(w.find('img').exists()).toBe(false)
  })
})

describe('DpMail (FE2b row 1)', () => {
  function mail(props: Record<string, unknown> = {}) {
    return mountDs(DpMail, {
      props: { subject: SUBJECT, body: BODY, vars: { first_name: 'Elif' }, from: 'DEMOSHOP', fromAddress: 'kampanya@example.com', to: 'e***@example.com', lang: 'tr', ...props },
    })
  }

  it('is the gallery mail: bar, subject and sender row, body, footer', () => {
    const w = mail()
    expect(w.classes()).toEqual(['dp-mail', 'dp-panel--tilt-r'])
    expect(w.get('.dp-mail__bar .dp-mail__dots').attributes('aria-hidden')).toBe('true')
    expect(w.get('.dp-mail__bar').text()).toContain('Inbox')
    const from = w.get('.dp-mail__meta .dp-mail__from')
    expect(from.get('.dp-avatar.dp-avatar--sm').text()).toBe('D')
    expect(from.get('.dp-avatar').attributes('aria-hidden')).toBe('true')
    expect(from.get('b').text()).toBe('DEMOSHOP')
    expect(from.findAll('.dp-mask').map((m) => m.text())).toEqual(['kampanya@example.com', 'e***@example.com'])
    expect(w.get('.dp-mail__foot').text()).toContain('List-Unsubscribe')
  })

  it('shows the subject and the body rendered for the customer', () => {
    const w = mail()
    const subject = w.get('p.dp-mail__subject')
    expect(subject.text()).toBe('Elif, sepetin seni bekliyor: %30 indirim içeride')
    expect(subject.attributes('lang')).toBe('tr')
    const body = w.get('.dp-mail__body')
    expect(body.attributes('lang')).toBe('tr')
    expect(body.findAll('p').map((p) => p.text())).toEqual([
      'Merhaba Elif,',
      'sepetine eklediğin ürünleri unutmadık. Bugün gece yarısına kadar SEPET30 koduyla %30 indirimli tamamlayabilirsin.',
      'Keyifli alışverişler!',
    ])
  })

  it('flags an unknown variable in the subject or body, and shows a missing value as a token', () => {
    const w = mail({ subject: 'Merhaba {{last_name}}', body: 'Selam {{first_name}}', vars: {} })
    expect(w.get('.dp-mail__subject .dp-var--invalid').text()).toBe('{{last_name}}')
    expect(w.get('.dp-mail__body .dp-var').classes()).toEqual(['dp-var'])
  })

  it('takes the footer text from the prop, and can be flat', () => {
    const w = mail({ foot: 'List-Unsubscribe · one click · example data', tilt: false })
    expect(w.get('.dp-mail__foot').text()).toBe('List-Unsubscribe · one click · example data')
    expect(w.classes()).toEqual(['dp-mail'])
  })

  it('writes the content as text, never as markup', () => {
    const w = mail({ subject: '<b>x</b>', body: '<img src=x onerror=alert(1)>' })
    expect(w.find('.dp-mail__subject b').exists()).toBe(false)
    expect(w.find('img').exists()).toBe(false)
  })
})
