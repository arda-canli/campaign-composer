import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import WhenChoice from './WhenChoice.vue'

const NOW = new Date(2026, 10, 28, 12, 0, 0)
type Props = InstanceType<typeof WhenChoice>['$props']
const base: Props = { mode: 'now', local: '', error: null, preview: null, now: NOW, zone: 'Europe/Istanbul', disabled: false }
const mountIt = (over: Partial<Props> = {}) => mount(WhenChoice, { props: { ...base, ...over } })
const squash = (s: string) => s.replace(/\s+/g, ' ').trim()

describe('WhenChoice', () => {
  it('offers Send now and Schedule for later, with Send now as the one pressed when it is the mode', () => {
    const w = mountIt()
    const radios = w.findAll('input[type="radio"]')
    expect(radios.map((r) => r.attributes('value'))).toEqual(['now', 'later'])
    expect((radios[0]!.element as HTMLInputElement).checked).toBe(true)
    expect((radios[1]!.element as HTMLInputElement).checked).toBe(false)
    expect(squash(w.text())).toContain('Send now')
    expect(squash(w.text())).toContain('Schedule for later')
  })

  it('shows no date field for Send now: the flow is as it always was', () => {
    expect(mountIt().find('input[type="datetime-local"]').exists()).toBe(false)
  })

  it('choosing Schedule asks the parent to switch the mode', async () => {
    const w = mountIt()
    await w.get('input[value="later"]').setValue(true)
    expect(w.emitted('update:mode')).toEqual([['later']])
  })

  it('in Schedule it shows the date-time input in local time, bounded to the server\'s window, and names the zone', () => {
    const w = mountIt({ mode: 'later', local: '2026-11-28T14:00', zone: 'Europe/Istanbul' })
    const input = w.get('input[type="datetime-local"]')
    expect((input.element as HTMLInputElement).value).toBe('2026-11-28T14:00')
    expect(input.attributes('min')).toBe('2026-11-28T12:01')
    expect(input.attributes('max')).toBe('2026-12-28T12:00')
    expect(squash(w.text())).toContain('Times are in your browser\'s time zone: Europe/Istanbul.')
  })

  it('typing a time tells the parent, as typed', async () => {
    const w = mountIt({ mode: 'later' })
    await w.get('input[type="datetime-local"]').setValue('2026-12-01T09:30')
    expect(w.emitted('update:local')).toEqual([['2026-12-01T09:30']])
  })

  it('a message is shown beside the input as an alert, and the input is marked invalid', () => {
    const w = mountIt({ mode: 'later', local: '2026-11-28T12:00:30', error: 'Pick a time at least 1 minute from now.' })
    expect(w.get('[role="alert"]').text()).toContain('Pick a time at least 1 minute from now.')
    expect(w.get('input[type="datetime-local"]').attributes('aria-invalid')).toBe('true')
  })

  it('a valid time shows its preview, and no error', () => {
    const w = mountIt({ mode: 'later', local: '2026-11-28T14:00', preview: 'Starts 28 Nov 14:00 (in 2 h)' })
    expect(squash(w.text())).toContain('Starts 28 Nov 14:00 (in 2 h)')
    expect(w.find('[role="alert"]').exists()).toBe(false)
  })

  it('says the audience is counted again when it starts, so today\'s numbers are an estimate', () => {
    expect(squash(mountIt({ mode: 'later' }).text())).toContain('counted again')
  })

  it('every control is off while the signature is going through', () => {
    const w = mountIt({ mode: 'later', disabled: true })
    for (const el of w.findAll('input')) expect(el.attributes('disabled')).toBeDefined()
  })
})
