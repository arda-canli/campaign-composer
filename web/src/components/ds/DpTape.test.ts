import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { layout, useAnimationRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpTape from './DpTape.vue'

const env = useFrameClock()
const anim = useAnimationRecorder()
const mountDs = useMounts()

const FRAME = 16
const VARS = { first_name: 'Elif' }
const SMS = 'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.'
const lorem = (n: number) => Array.from({ length: n }, (_, i) => String.fromCharCode(97 + (i % 26))).join('')

function tape(props: Record<string, unknown> = {}) {
  return mountDs(DpTape, { props: { text: '', head: 'SMS · draft 1', channel: 'sms', vars: VARS, lang: 'tr', ...props } })
}
type W = ReturnType<typeof tape>
const paper = (w: W) => w.get('.dp-receipt__paper')
/** The printed rows, without the head, the label and the cut line. */
const bodyRows = (w: W) => paper(w).findAll('.dp-receipt__row:not(.dp-receipt__head):not(.dp-receipt__lab):not(.dp-receipt__cut)')
/** What is printed, as the customer would see it: variables as their tokens. */
const printed = (w: W) => bodyRows(w).map((r) => r.text()).join('\n')
const slot = (w: W) => w.get('.dp-slot')
const setText = (w: W, text: string, final = false) => w.setProps({ text, final })

describe('DpTape markup (FE2c row 2)', () => {
  it('is the mock\'s receipt: paper with a head line, over the slot with its label and light', () => {
    const w = tape()
    expect(w.classes()).toContain('dp-receipt-unit')
    expect(w.find('.dp-receipt > .dp-receipt__paper').exists()).toBe(true)
    expect(paper(w).attributes('lang')).toBe('tr')
    const head = w.get('.dp-receipt__head')
    expect(head.text()).toBe('SMS · draft 1')
    expect(head.attributes('lang')).toBe('en')
    expect(slot(w).attributes('aria-hidden')).toBe('true')
    expect(slot(w).get('span').text()).toBe('sms')
    expect(slot(w).find('i.dp-slot__led').exists()).toBe(true)
  })

  it('has a section label when it has one, and no slot without a channel', () => {
    const w = tape({ label: 'Subject', channel: undefined })
    expect(w.get('.dp-receipt__lab').text()).toBe('Subject')
    expect(w.find('.dp-slot').exists()).toBe(false)
  })

  it('shows text that is already there at once, finished, with the cut line and no motion', async () => {
    const w = tape({ text: SMS, final: true })
    await nextTick()
    expect(printed(w)).toBe('Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.')
    expect(w.find('.dp-receipt__cut').exists()).toBe(true)
    expect(w.get('.dp-receipt__cut').attributes('aria-hidden')).toBe('true')
    expect(slot(w).classes()).not.toContain('is-printing')
    expect(env.clock.pending).toBe(0)
    expect(anim.calls).toHaveLength(0)
  })

  it('a paper that was already there when it opened was not printed, so nothing is announced', async () => {
    const onPrinted = vi.fn()
    tape({ text: SMS, final: true, onPrinted })
    await nextTick()
    expect(onPrinted).not.toHaveBeenCalled()
  })

  it('breaks a body into its paragraphs, a blank line staying a blank row', async () => {
    const w = tape({ text: 'Merhaba,\n\nsepetin seni bekliyor', final: true })
    await nextTick()
    expect(bodyRows(w).map((r) => r.text())).toEqual(['Merhaba,', '', 'sepetin seni bekliyor'])
  })
})

describe('DpTape stream: prints the text as it arrives (FE2c row 2)', () => {
  it('prints a growing text a few characters a frame, as a prefix, with the light blinking while it does', async () => {
    const w = tape()
    await setText(w, SMS)
    expect(printed(w)).toBe('')
    await env.clock.advance(100, FRAME)
    const mid = printed(w)
    expect(mid.length).toBeGreaterThan(8)
    expect(mid.length).toBeLessThan(40)
    expect(SMS.startsWith(mid)).toBe(true)
    expect(slot(w).classes()).toContain('is-printing')
    expect(paper(w).attributes('aria-busy')).toBe('true')
    await env.clock.drain(FRAME)
    expect(printed(w)).toBe(SMS)
    expect(slot(w).classes()).not.toContain('is-printing') // caught up, so the light is off even before final
    expect(env.clock.pending).toBe(0)
  })

  it('never shows more than the server has said, whatever the stream does', async () => {
    const w = tape()
    let said = ''
    const feed = async (more: string) => {
      said += more
      await setText(w, said)
    }
    await feed(lorem(30))
    for (let i = 0; i < 20; i++) {
      await env.clock.frame(FRAME)
      expect(said.startsWith(printed(w))).toBe(true)
    }
    await env.clock.advance(1500, 100) // the server stalls
    expect(printed(w)).toBe(lorem(30))
    await feed(lorem(5).toUpperCase())
    for (let i = 0; i < 30; i++) {
      await env.clock.frame(FRAME)
      expect(said.startsWith(printed(w))).toBe(true)
    }
    expect(printed(w)).toBe(said)
  })

  it('stays within the lag bound against a fast stream: everything is there 1.5 s after the last delta', async () => {
    const w = tape()
    let said = ''
    for (let i = 0; i < 100; i++) {
      said += lorem(12)
      await setText(w, said)
      await env.clock.frame(FRAME)
    }
    // 1,200 characters arrived over 1.6 s. The last delta is 1.5 s old at most when it is printed.
    await env.clock.advance(1500 + FRAME, FRAME)
    expect(printed(w)).toBe(said)
  })

  it('a variable is a token with the sample value once it is whole; a partial one is plain text until it closes', async () => {
    const w = tape()
    await setText(w, 'Selam {{first_na')
    await env.clock.drain(FRAME)
    expect(printed(w)).toBe('Selam {{first_na')
    expect(paper(w).find('.dp-var').exists()).toBe(false)
    await setText(w, 'Selam {{first_name}')
    await env.clock.drain(FRAME)
    expect(paper(w).find('.dp-var').exists()).toBe(false)
    await setText(w, 'Selam {{first_name}}, sepetin')
    await env.clock.drain(FRAME)
    const token = paper(w).get('.dp-var')
    expect(token.text()).toBe('{{first_name}}')
    expect(token.attributes('data-value')).toBe('Elif')
    expect(token.classes()).not.toContain('dp-var--invalid')
    expect(printed(w)).toBe('Selam {{first_name}}, sepetin')
  })

  it('an unknown variable is shown in the error style as soon as it is whole', async () => {
    const w = tape({ text: 'Selam {{last_name}}', final: true })
    await nextTick()
    expect(paper(w).get('.dp-var').classes()).toContain('dp-var--invalid')
  })

  it('a variable is never printed in halves: the printed text is at every frame text or a whole token', async () => {
    const w = tape()
    await setText(w, 'a {{first_name}} b')
    for (let i = 0; i < 12; i++) {
      await env.clock.frame(FRAME)
      for (const t of paper(w).findAll('.dp-var')) expect(t.text()).toBe('{{first_name}}')
    }
  })

  it('without a sample value the token has no value, and the tape would count it as it is written', async () => {
    const w = tape({ text: 'Selam {{first_name}}', final: true, vars: {} })
    await nextTick()
    expect(paper(w).get('.dp-var').attributes('data-value')).toBeUndefined()
  })
})

describe('DpTape stream: a repair restarts the field (FE2c row 2)', () => {
  it('tears the paper off, with the cut line, and prints the new text from the start', async () => {
    const w = tape()
    await setText(w, 'Selam dünya, sepetin seni bekliyor')
    await env.clock.advance(120, FRAME)
    const before = printed(w)
    expect(before.length).toBeGreaterThan(5)
    await setText(w, 'Merhaba, sepetinde ürünler var')
    // The old paper is still there, torn: what was on it, a cut line, falling away.
    const scrap = w.get('.app-tape__scrap')
    expect(scrap.attributes('aria-hidden')).toBe('true')
    expect(scrap.text()).toContain(before)
    expect(scrap.find('.dp-receipt__cut').exists()).toBe(true)
    expect(anim.calls.some((c) => c.el === scrap.element)).toBe(true)
    // And the live paper starts again, empty.
    expect(printed(w)).toBe('')
    await env.clock.advance(400, FRAME)
    expect(w.find('.app-tape__scrap').exists()).toBe(false) // gone once it has fallen
    await env.clock.drain(FRAME)
    expect(printed(w)).toBe('Merhaba, sepetinde ürünler var')
  })

  it('a second restart while the first strip is still falling replaces it', async () => {
    const w = tape()
    await setText(w, 'aaaa aaaa aaaa')
    await env.clock.advance(150, FRAME)
    await setText(w, 'bbbb bbbb bbbb')
    await env.clock.advance(150, FRAME)
    await setText(w, 'cccc cccc cccc')
    expect(w.findAll('.app-tape__scrap').length).toBeLessThanOrEqual(2)
    await env.clock.advance(1000, FRAME)
    expect(w.findAll('.app-tape__scrap')).toHaveLength(0)
    expect(printed(w)).toBe('cccc cccc cccc')
  })

  it('under reduced motion the new text just replaces the old: no strip, no animation', async () => {
    const w = tape({ text: 'Selam dünya, sepetin', final: true })
    await nextTick()
    setReduced()
    await setText(w, 'Merhaba')
    expect(w.find('.app-tape__scrap').exists()).toBe(false)
    expect(printed(w)).toBe('Merhaba')
    expect(anim.calls).toHaveLength(0)
  })
})

describe('DpTape stream: final (FE2c row 2)', () => {
  it('finishes printing within 300 ms of final, puts the cut line on last, and says it is printed once', async () => {
    const onPrinted = vi.fn()
    const w = tape({ onPrinted })
    await setText(w, lorem(900))
    await env.clock.advance(200, FRAME)
    expect(printed(w).length).toBeLessThan(900)
    expect(w.find('.dp-receipt__cut').exists()).toBe(false) // the bottom edge arrives last
    await setText(w, lorem(900), true)
    await env.clock.advance(100, FRAME)
    expect(printed(w).length).toBeLessThan(900)
    expect(w.find('.dp-receipt__cut').exists()).toBe(false) // final is said, but the paper is still coming out
    expect(onPrinted).not.toHaveBeenCalled()
    await env.clock.advance(200 + FRAME, FRAME)
    expect(printed(w)).toBe(lorem(900))
    expect(w.find('.dp-receipt__cut').exists()).toBe(true)
    expect(slot(w).classes()).not.toContain('is-printing')
    expect(paper(w).attributes('aria-busy')).toBeUndefined()
    expect(onPrinted).toHaveBeenCalledTimes(1)
    expect(env.clock.pending).toBe(0)
  })

  it('a refinement that writes the field again takes the cut line off and prints again', async () => {
    const w = tape({ text: 'Selam', final: true })
    await nextTick()
    expect(w.find('.dp-receipt__cut').exists()).toBe(true)
    await setText(w, 'Selam dünya', false)
    expect(w.find('.dp-receipt__cut').exists()).toBe(false)
    await env.clock.drain(FRAME)
    await setText(w, 'Selam dünya', true)
    expect(w.find('.dp-receipt__cut').exists()).toBe(true)
  })

  it('under reduced motion the text appears as it arrives, without the print effect', async () => {
    setReduced()
    const w = tape()
    await setText(w, 'Selam {{first_name}}')
    expect(printed(w)).toBe('Selam {{first_name}}')
    expect(slot(w).classes()).not.toContain('is-printing')
    await setText(w, 'Selam {{first_name}}, sepetin', true)
    expect(printed(w)).toBe('Selam {{first_name}}, sepetin')
    expect(w.find('.dp-receipt__cut').exists()).toBe(true)
    expect(env.clock.pending).toBe(0)
    expect(anim.calls).toHaveLength(0)
  })
})

describe('DpTape replay (FE2c row 2)', () => {
  /** jsdom has no layout: rows sit 20 px apart from y = 10. */
  function lay(w: W) {
    const el = paper(w).element as HTMLElement
    const rows = [...el.children] as HTMLElement[]
    rows.forEach((r, i) => layout(r, { offsetTop: 10 + 20 * i, offsetHeight: 20 }))
    layout(el, { offsetHeight: 10 + 20 * rows.length + 20 })
    return el
  }
  const props = { mode: 'replay', text: SMS, lineDuration: 0.05 }

  it('shows the finished paper at rest: the mock\'s rows, wrapped at 30 characters, variables as tokens, and the cut line', async () => {
    const w = tape(props)
    await nextTick()
    const rows = bodyRows(w).map((r) => r.text())
    expect(rows.length).toBeGreaterThan(3)
    for (const r of rows) expect(r.length).toBeLessThanOrEqual(30)
    expect(rows[0]).toBe('Selam {{first_name}},')
    expect(paper(w).get('.dp-var').attributes('data-value')).toBe('Elif')
    expect(w.find('.dp-receipt__cut').exists()).toBe(true)
    expect(env.clock.pending).toBe(0)
  })

  it('play() feeds the paper out of the slot line by line with the light on, and ends at rest', async () => {
    const w = tape(props)
    const el = lay(w)
    const vm = w.vm as unknown as { play: () => Promise<boolean> }
    const run = vm.play()
    await env.clock.advance(60, 10)
    expect(el.style.clipPath).not.toBe('')
    expect(slot(w).classes()).toContain('is-printing')
    await env.clock.drain(10)
    expect(await run).toBe(true)
    expect(el.style.clipPath).toBe('')
    expect(slot(w).classes()).not.toContain('is-printing')
    expect(w.emitted('printed')).toHaveLength(1)
  })

  it('autoplay starts printing when it is mounted', async () => {
    // A paper with a height, as a browser gives it (jsdom has no layout, and a paper of no height is the instant one).
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(200)
    vi.spyOn(HTMLElement.prototype, 'offsetTop', 'get').mockReturnValue(10)
    const w = tape({ ...props, autoplay: true })
    await env.clock.advance(60, 10)
    expect(slot(w).classes()).toContain('is-printing')
    expect(w.emitted('printed')).toBeUndefined()
    await env.clock.drain(10)
    expect(slot(w).classes()).not.toContain('is-printing')
    expect(w.emitted('printed')).toHaveLength(1)
  })
})

describe('DpTape lifecycle (FE2c row 5)', () => {
  it('unmounting mid-print leaves no frame, shows nothing more, says nothing more, and breaks nothing', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const onPrinted = vi.fn()
    const w = tape({ onPrinted })
    await setText(w, lorem(900))
    await env.clock.advance(100, FRAME)
    expect(env.clock.pending).toBeGreaterThan(0)
    const el = w.element as HTMLElement
    w.unmount()
    expect(env.clock.pending).toBe(0)
    const frozen = el.outerHTML
    await env.clock.advance(5000, FRAME)
    expect(el.outerHTML).toBe(frozen)
    expect(onPrinted).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
    expect(warn).not.toHaveBeenCalled()
  })

  it('unmounting while a torn strip is falling leaves no frame and no error', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const w = tape()
    await setText(w, 'Selam dünya, sepetin seni bekliyor')
    await env.clock.advance(120, FRAME)
    await setText(w, 'Merhaba')
    expect(w.find('.app-tape__scrap').exists()).toBe(true)
    w.unmount()
    expect(env.clock.pending).toBe(0)
    await env.clock.advance(2000, FRAME)
    expect(error).not.toHaveBeenCalled()
  })

  it('unmounting mid-replay stops it, and nothing is reported afterwards', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const onPrinted = vi.fn()
    const w = tape({ mode: 'replay', text: SMS, lineDuration: 0.1, onPrinted })
    const el = paper(w).element as HTMLElement
    const rows = [...el.children] as HTMLElement[]
    rows.forEach((r, i) => layout(r, { offsetTop: 10 + 20 * i, offsetHeight: 20 }))
    layout(el, { offsetHeight: 10 + 20 * rows.length + 20 })
    void (w.vm as unknown as { play: () => Promise<boolean> }).play()
    await env.clock.advance(150, 10)
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    expect(env.clock.pending).toBe(0)
    await env.clock.advance(3000, 10)
    expect(onPrinted).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
  })
})
