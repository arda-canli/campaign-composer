import { describe, expect, it } from 'vitest'
import { useMounts } from '@/test/mounting'
import DpVar from './DpVar.vue'

const mountDs = useMounts()

describe('DpVar (FE2b row 1)', () => {
  it('is the inline variable token: .dp-var with the braces around the name', () => {
    const w = mountDs(DpVar, { props: { name: 'first_name' } })
    expect(w.element.tagName).toBe('SPAN')
    expect(w.classes()).toEqual(['dp-var'])
    expect(w.text()).toBe('{{first_name}}')
    expect(w.attributes('data-value')).toBeUndefined()
  })

  it('carries the rendered value for previews in data-value, which the receipt tape counts by', () => {
    const w = mountDs(DpVar, { props: { name: 'first_name', value: 'Elif' } })
    expect(w.attributes('data-value')).toBe('Elif')
    expect(w.text()).toBe('{{first_name}}')
    expect(w.classes()).toEqual(['dp-var'])
  })

  it('an unknown variable is in the error style and says why', () => {
    const w = mountDs(DpVar, { props: { name: 'last_name' } })
    expect(w.classes()).toEqual(['dp-var', 'dp-var--invalid'])
    expect(w.text()).toBe('{{last_name}}')
    expect(w.attributes('title')).toContain('Unknown variable')
    expect(w.attributes('data-value')).toBeUndefined()
  })

  it('a value does not make an unknown variable known', () => {
    const w = mountDs(DpVar, { props: { name: 'last_name', value: 'Y.' } })
    expect(w.classes()).toContain('dp-var--invalid')
  })
})
