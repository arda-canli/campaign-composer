import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpSmsCounter from './DpSmsCounter.vue'

const env = useFrameClock()
const mountDs = useMounts()

// The gallery's example texts, taken from the file the Go server is tested against, so
// "what the counter says" is checked against "what the server says" for the same text.
interface Golden {
  name: string
  text: string
  chars: number
  encoding: string
  units: number
  parts: number
}
const golden: Golden[] = JSON.parse(readFileSync(resolve(__dirname, '../../motion/testdata/sms-golden.json'), 'utf8'))
const byName = (name: string) => golden.find((g) => g.name === name)!
const UCS2 = byName('the gallery SMS (ı ç force UCS-2)')
const GSM7 = byName('the gallery SMS without the Turkish-only letters')

function counter(text: string, props: Record<string, unknown> = {}) {
  return mountDs(DpSmsCounter, { props: { text, ...props } })
}
/** What a stat says, by its label. */
function stat(w: ReturnType<typeof counter>, label: string): string {
  const dt = w.findAll('dt').find((d) => d.text() === label)
  if (!dt) throw new Error(`no stat labelled ${label}`)
  // The split-flap draws its tiles aria-hidden and keeps one screen-reader copy: count the copy only.
  const dd = (dt.element.nextElementSibling as HTMLElement).cloneNode(true) as HTMLElement
  dd.querySelectorAll('.dp-flap__cells').forEach((n) => n.remove())
  return dd.textContent!.replace(/\s+/g, ' ').trim()
}

// The characters sit in a split-flap padded to three digits, as in the gallery (data-pad="3"):
// the tiles keep their width while the number changes.
const chars = (n: number, limit = 160) => `${String(n).padStart(3, '0')} / ${limit}`

describe('DpSmsCounter on the gallery texts (FE2b row 4)', () => {
  it('UCS-2: 116 characters, 2 parts, UTF-16 units, and the letters that forced it', async () => {
    const w = counter(UCS2.text)
    expect(stat(w, 'Characters')).toBe(chars(UCS2.chars))
    expect(stat(w, 'Encoding')).toBe('UCS-2')
    expect(stat(w, 'Parts')).toBe(String(UCS2.parts))
    expect(stat(w, 'Units')).toBe('116 UTF-16 units')
    expect(stat(w, 'Not in GSM-7')).toBe('ç ı')
    expect(w.get('.app-sms-counter__why').text()).toBe('ç ı force UCS-2: 70 per SMS')
  })

  it('GSM-7: septets, one part, nothing listed, no explanation', () => {
    const w = counter(GSM7.text)
    expect(stat(w, 'Characters')).toBe(chars(GSM7.chars))
    expect(stat(w, 'Encoding')).toBe('GSM-7')
    expect(stat(w, 'Parts')).toBe(String(GSM7.parts))
    expect(stat(w, 'Units')).toBe('116 septets')
    expect(stat(w, 'Not in GSM-7')).toBe('none')
    expect(w.find('.app-sms-counter__why').exists()).toBe(false)
  })

  it('one letter is enough to switch the whole SMS, and the sentence is singular', () => {
    const w = counter('Merhaba ş')
    expect(stat(w, 'Encoding')).toBe('UCS-2')
    expect(w.get('.app-sms-counter__why').text()).toBe('ş forces UCS-2: 70 per SMS')
  })

  it('counts the way the server does on every golden text', () => {
    for (const g of golden.filter((x) => x.chars <= 400)) {
      const w = counter(g.text)
      expect(stat(w, 'Encoding'), g.name).toBe(g.encoding)
      expect(stat(w, 'Parts'), g.name).toBe(String(g.parts))
      expect(stat(w, 'Characters'), g.name).toBe(chars(g.chars))
      w.unmount()
    }
  })

  it('lists at most ten of the letters and says how many more there are', () => {
    const w = counter('абвгдежзийклмно')
    expect(stat(w, 'Not in GSM-7')).toBe('а б в г д е ж з и й +5 more')
    expect(w.get('.app-sms-counter__why').text()).toBe('а б в г д е ж з и й +5 more force UCS-2: 70 per SMS')
  })

  it('shows the characters in the split-flap, as the gallery does', () => {
    const w = counter(UCS2.text)
    const flap = w.get('.dp-flap')
    expect(flap.classes()).toContain('dp-flap--md')
    expect(flap.get('.dp-sr').text()).toBe('116')
  })

  it('follows the text: a new text recounts', async () => {
    const w = counter('hi')
    expect(stat(w, 'Characters')).toBe(chars(2))
    await w.setProps({ text: 'merhaba dünya' })
    await env.clock.drain(10)
    expect(stat(w, 'Characters')).toBe(chars(13))
  })

  it('empty text has no parts and nothing wrong', () => {
    const w = counter('')
    expect(stat(w, 'Characters')).toBe(chars(0))
    expect(stat(w, 'Parts')).toBe('0')
    expect(w.find('.dp-error').exists()).toBe(false)
  })
})

describe('DpSmsCounter limit (FE2b row 4)', () => {
  it('exactly at the limit is fine', () => {
    const w = counter('a'.repeat(160))
    expect(w.find('.dp-error').exists()).toBe(false)
    expect(w.get('.dp-flap').classes()).not.toContain('dp-flap--alarm')
    expect(w.classes()).not.toContain('is-over')
  })

  it('one character over turns the number to the error style and adds an accessible message', () => {
    const w = counter('a'.repeat(161))
    expect(w.get('.dp-flap').classes()).toContain('dp-flap--alarm')
    expect(w.classes()).toContain('is-over')
    const err = w.get('p.dp-error')
    expect(err.attributes('role')).toBe('alert')
    expect(err.text()).toBe('Over the limit of 160 characters. Shorten the text before approving.')
  })

  it('the message does not change as the count does, so it is announced once, not on every keystroke', async () => {
    const w = counter('a'.repeat(161))
    const before = w.get('.dp-error').text()
    await w.setProps({ text: 'a'.repeat(190) })
    expect(w.get('.dp-error').text()).toBe(before)
  })

  it('the limit is on characters, as C1 says, not on septets: 100 euro signs are 100 characters', () => {
    const w = counter('€'.repeat(100)) // 200 septets, two parts, but only 100 characters
    expect(stat(w, 'Characters')).toBe(chars(100))
    expect(stat(w, 'Parts')).toBe('2')
    expect(w.find('.dp-error').exists()).toBe(false)
    expect(w.get('.dp-flap').classes()).not.toContain('dp-flap--alarm')
  })

  it('takes the limit from the prop', () => {
    const w = counter('a'.repeat(71), { limit: 70 })
    expect(stat(w, 'Characters')).toBe(chars(71, 70))
    expect(w.get('.dp-error').text()).toContain('70 characters')
  })

  it('goes back to normal when the text is shortened', async () => {
    const w = counter('a'.repeat(200))
    await w.setProps({ text: 'a'.repeat(100) })
    await env.clock.drain(10)
    expect(w.find('.dp-error').exists()).toBe(false)
    expect(w.get('.dp-flap').classes()).not.toContain('dp-flap--alarm')
  })

  it('counts characters, not parts: a long text that is over the limit in GSM-7 says so', () => {
    const w = counter('a'.repeat(300))
    expect(stat(w, 'Parts')).toBe('2')
    expect(w.find('.dp-error').exists()).toBe(true)
  })

  it('under reduced motion the new count is shown at once', async () => {
    setReduced()
    const w = counter('hi')
    await w.setProps({ text: 'a'.repeat(161) })
    expect(w.get('.dp-flap .dp-sr').text()).toBe('161')
    expect(env.clock.pending).toBe(0)
  })
})

describe('DpSmsCounter styles', () => {
  it('has a home in app.css, since the gallery kept its counter layout in the page, not in system.css', () => {
    const css = readFileSync(resolve(__dirname, '../../styles/app.css'), 'utf8')
    expect(css).toContain('.app-sms-counter')
    const system = readFileSync(resolve(__dirname, '../../styles/system.css'), 'utf8')
    expect(system).not.toContain('app-sms-counter')
  })
})
