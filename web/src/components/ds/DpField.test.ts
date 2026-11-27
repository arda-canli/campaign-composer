import { describe, expect, it } from 'vitest'
import { h } from 'vue'
import { useMounts } from '@/test/mounting'
import DpField from './DpField.vue'

const mountDs = useMounts()

describe('DpField markup (FE2b row 1)', () => {
  it('is the gallery field: a label tied to an input by for/id', () => {
    const w = mountDs(DpField, { props: { label: 'Campaign name', modelValue: 'Sepet hatırlatma · %30', lang: 'tr' } })
    expect(w.classes()).toEqual(['dp-field'])
    const input = w.get('input.dp-input')
    const label = w.get('label.dp-label')
    expect(label.text()).toBe('Campaign name')
    expect(label.attributes('for')).toBeTruthy()
    expect(label.attributes('for')).toBe(input.attributes('id'))
    expect(input.attributes('type')).toBe('text')
    expect((input.element as HTMLInputElement).value).toBe('Sepet hatırlatma · %30')
    expect(input.attributes('lang')).toBe('tr')
    expect(input.attributes('aria-invalid')).toBeUndefined()
    expect(input.attributes('aria-describedby')).toBeUndefined()
  })

  it('uses the id it is given, and an id of its own that two fields do not share', () => {
    const a = mountDs(DpField, { props: { label: 'A', modelValue: '', id: 'subject' } })
    expect(a.get('input').attributes('id')).toBe('subject')
    expect(a.get('label').attributes('for')).toBe('subject')
    // Two fields in one app, as on a screen: ids come from the app, so they are only unique within it.
    const both = mountDs({ render: () => h('div', [h(DpField, { label: 'B', modelValue: '' }), h(DpField, { label: 'C', modelValue: '' })]) })
    const [first, second] = both.findAll('input')
    expect(first!.attributes('id')).toBeTruthy()
    expect(first!.attributes('id')).not.toBe(second!.attributes('id'))
  })

  it('renders a textarea, the brief\'s voice textarea and a select with their own classes', () => {
    const t = mountDs(DpField, { props: { label: 'Ask Claude', modelValue: 'Shorter', as: 'textarea', rows: 2 } })
    expect(t.get('textarea.dp-textarea').attributes('rows')).toBe('2')
    expect(t.find('input').exists()).toBe(false)
    const v = mountDs(DpField, { props: { label: 'Brief', modelValue: 'x', as: 'textarea', voice: true } })
    expect(v.get('textarea').classes()).toEqual(['dp-voice'])
    const s = mountDs(DpField, { props: { label: 'Preview as', modelValue: 'b', as: 'select' }, slots: { default: '<option value="a">Elif</option><option value="b">Mert</option>' } })
    expect(s.get('select.dp-select').findAll('option')).toHaveLength(2)
    expect((s.get('select').element as HTMLSelectElement).value).toBe('b')
  })

  it('puts the counter slot in the label\'s aside', () => {
    const w = mountDs(DpField, { props: { label: 'Email subject', modelValue: 'x' }, slots: { counter: '48 / 80' } })
    expect(w.get('label .dp-label__aside').text()).toBe('48 / 80')
    expect(mountDs(DpField, { props: { label: 'x', modelValue: '' } }).find('.dp-label__aside').exists()).toBe(false)
  })

  it('passes other attributes (placeholder, maxlength) to the control and class to the root', () => {
    const w = mountDs(DpField, { props: { label: 'x', modelValue: '' }, attrs: { placeholder: 'Make the SMS shorter', maxlength: '200', class: 'app-wide' } })
    expect(w.get('input').attributes('placeholder')).toBe('Make the SMS shorter')
    expect(w.get('input').attributes('maxlength')).toBe('200')
    expect(w.classes()).toContain('app-wide')
    expect(w.get('input').classes()).toEqual(['dp-input'])
  })
})

describe('DpField help and error (FE2b row 2)', () => {
  it('wires the help text to the control with aria-describedby', () => {
    const w = mountDs(DpField, { props: { label: 'Ask Claude', modelValue: '', help: 'Refinements go through the same checks.' } })
    const help = w.get('p.dp-help')
    expect(help.text()).toBe('Refinements go through the same checks.')
    expect(help.attributes('id')).toBeTruthy()
    expect(w.get('input').attributes('aria-describedby')).toBe(help.attributes('id'))
    expect(w.get('input').attributes('aria-invalid')).toBeUndefined()
  })

  it('an error marks the control invalid and is described first, then the help', () => {
    const w = mountDs(DpField, { props: { label: 'SMS text', modelValue: 'Selam {{last_name}}', error: 'Unknown variable.', help: 'Try {{first_name}}.' } })
    const err = w.get('p.dp-error')
    expect(err.text()).toBe('Unknown variable.')
    expect(err.find('span').exists()).toBe(true) // the gallery wraps the message in a span
    const input = w.get('input')
    expect(input.attributes('aria-invalid')).toBe('true')
    expect(input.attributes('aria-describedby')).toBe(`${err.attributes('id')} ${w.get('p.dp-help').attributes('id')}`)
  })

  it('takes rich help and error content from slots', () => {
    const w = mountDs(DpField, {
      props: { label: 'x', modelValue: '' },
      // Render functions: in a string slot the braces would be read as interpolation.
      slots: {
        error: () => [h('span', { class: 'dp-mono' }, '{{last_name}}'), ' is not a known variable.'],
        help: () => ['Use ', h('span', { class: 'dp-mono' }, '{{first_name}}')],
      },
    })
    expect(w.get('.dp-error .dp-mono').text()).toBe('{{last_name}}')
    expect(w.get('.dp-help .dp-mono').text()).toBe('{{first_name}}')
    expect(w.get('input').attributes('aria-invalid')).toBe('true')
  })

  it('drops the description and the invalid mark when the error goes away', async () => {
    const w = mountDs(DpField, { props: { label: 'x', modelValue: '', error: 'Bad' } })
    await w.setProps({ error: undefined })
    expect(w.find('.dp-error').exists()).toBe(false)
    expect(w.get('input').attributes('aria-invalid')).toBeUndefined()
    expect(w.get('input').attributes('aria-describedby')).toBeUndefined()
  })

  it('works for a textarea as well', () => {
    const w = mountDs(DpField, { props: { label: 'x', modelValue: '', as: 'textarea', error: 'Bad' } })
    expect(w.get('textarea').attributes('aria-invalid')).toBe('true')
    expect(w.get('textarea').attributes('aria-describedby')).toBe(w.get('.dp-error').attributes('id'))
  })
})

describe('DpField v-model (FE2b row 2)', () => {
  it('emits update:modelValue with what was typed', async () => {
    const w = mountDs(DpField, { props: { label: 'x', modelValue: 'a' } })
    await w.get('input').setValue('ab')
    expect(w.emitted('update:modelValue')).toEqual([['ab']])
    const t = mountDs(DpField, { props: { label: 'x', modelValue: '', as: 'textarea' } })
    await t.get('textarea').setValue('two\nlines')
    expect(t.emitted('update:modelValue')).toEqual([['two\nlines']])
  })

  it('emits the chosen option of a select', async () => {
    const w = mountDs(DpField, { props: { label: 'x', modelValue: 'a', as: 'select' }, slots: { default: '<option value="a">A</option><option value="b">B</option>' } })
    await w.get('select').setValue('b')
    expect(w.emitted('update:modelValue')).toEqual([['b']])
  })

  it('shows a new modelValue from the parent', async () => {
    const w = mountDs(DpField, { props: { label: 'x', modelValue: 'a' } })
    await w.setProps({ modelValue: 'z' })
    expect((w.get('input').element as HTMLInputElement).value).toBe('z')
  })
})
