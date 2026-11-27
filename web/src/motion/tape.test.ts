import { describe, expect, it } from 'vitest'
import { tape } from './tape'
import { expectParity } from '@/test/motionParity'
import { fragment, html, layout } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

const SMS_ROWS = `
  <span class="dp-receipt__row dp-receipt__head" lang="en">SMS · tape 01 · TR</span>
  <span class="dp-receipt__row">Selam <span class="dp-var" data-value="Elif">{{first_name}}</span>,</span>
  <span class="dp-receipt__row">sepetindeki ürünler seni</span>
  <span class="dp-receipt__row">bekliyor! Bugüne özel %30</span>
  <span class="dp-receipt__row">indirim kodun: SEPET30.</span>
  <span class="dp-receipt__row">Kaçırma, gece yarısı bitiyor.</span>
  <span class="dp-receipt__row dp-receipt__cut" aria-hidden="true">cut</span>`

const EMAIL_ROWS = `
  <span class="dp-receipt__row dp-receipt__head" lang="en">Email · tape 02 · TR</span>
  <span class="dp-receipt__row dp-receipt__lab" lang="en">Subject</span>
  <span class="dp-receipt__row"><span class="dp-var" data-value="Elif">{{first_name}}</span>, sepetin seni</span>
  <span class="dp-receipt__row">bekliyor: %30 indirim içeride</span>
  <span class="dp-receipt__row dp-receipt__lab" lang="en">Body</span>
  <span class="dp-receipt__row" data-dp-nocount>Merhaba <span class="dp-var" data-value="Elif">{{first_name}}</span>,</span>
  <span class="dp-receipt__row" data-dp-nocount>sepetine eklediğin ürünleri</span>
  <span class="dp-receipt__row dp-receipt__cut" aria-hidden="true">cut</span>`

const unit = (rows: string) =>
  `<div class="dp-receipt-unit"><div class="dp-receipt"><div class="dp-receipt__paper" lang="tr">${rows}</div></div><div class="dp-slot"></div></div>`

/** jsdom has no layout: rows sit 20 px apart from y = 10, and the paper is as tall as they are plus 20. */
function lay(root: HTMLElement): HTMLElement {
  const paper = root.querySelector<HTMLElement>('.dp-receipt__paper')!
  const rows = [...paper.children] as HTMLElement[]
  rows.forEach((r, i) => layout(r, { offsetTop: 10 + 20 * i, offsetHeight: 20 }))
  layout(paper, { offsetHeight: 10 + 20 * rows.length + 20 })
  return root
}

function printer(rows: string) {
  const host = lay(html(unit(rows)))
  return {
    host,
    paper: host.querySelector<HTMLElement>('.dp-receipt__paper')!,
    slot: host.querySelector<HTMLElement>('.dp-slot')!,
  }
}

describe('tape: counting (row 5)', () => {
  it('counts a line with a data-value variable as that value: {{first_name}} with "Elif" is 4, not 14', async () => {
    const { paper } = printer(SMS_ROWS)
    const seen: Array<[number, number]> = []
    const run = tape(paper, { onProgress: (c, l) => seen.push([c, l]) })
    await env.clock.drain(10)
    expect(await run).toBe(true)
    // "Selam Elif," is 11, and the last report is the total: 11 + 24 + 25 + 23 + 29, plus 4 soft wraps = 116.
    expect(seen.at(-1)).toEqual([116, 7])
  })

  it('reports (chars, lines) once before printing and once per line, with the final pair twice', async () => {
    const { paper } = printer(SMS_ROWS)
    const seen: Array<[number, number]> = []
    const run = tape(paper, { onProgress: (c, l) => seen.push([c, l]), lineDuration: 0.05 })
    await env.clock.drain(10)
    await run
    expect(seen).toEqual([
      [0, 0],
      [0, 1], // the head line counts nothing
      [11, 2],
      [36, 3],
      [62, 4],
      [86, 5],
      [116, 6],
      [116, 7], // the cut line adds nothing
      [116, 7], // and the end reports the total once more
    ])
  })

  it('leaves out the head, label, cut, aria-hidden and data-dp-nocount lines: the email subject is 48', async () => {
    const { paper } = printer(EMAIL_ROWS)
    const seen: Array<[number, number]> = []
    const run = tape(paper, { onProgress: (c, l) => seen.push([c, l]) })
    await env.clock.drain(10)
    await run
    // "Elif, sepetin seni" is 18, "bekliyor: %30 indirim içeride" is 29, plus one wrap.
    expect(seen.at(-1)).toEqual([48, 8])
  })

  it('counts code points after NFC, not UTF-16 units: a decomposed é is one, an emoji is one', async () => {
    const { paper } = printer(`<span class="dp-receipt__row">café 😀</span>`)
    const seen: number[] = []
    const run = tape(paper, { onProgress: (c) => seen.push(c) })
    await env.clock.drain(10)
    await run
    expect(seen.at(-1)).toBe(6) // c a f é space emoji
  })

  it('ignores the whitespace around a line', async () => {
    const { paper } = printer(`<span class="dp-receipt__row">   hi   </span><span class="dp-receipt__row">  yo </span>`)
    const seen: number[] = []
    const run = tape(paper, { onProgress: (c) => seen.push(c) })
    await env.clock.drain(10)
    await run
    expect(seen.at(-1)).toBe(2 + 1 + 2)
  })

  it('splits a paper that has no child elements on its newlines, one row each', async () => {
    const host = html(unit(''))
    const paper = host.querySelector<HTMLElement>('.dp-receipt__paper')!
    paper.textContent = '\nSelam\n  dünya \n'
    setReduced() // the split happens before the reduced shortcut
    const seen: Array<[number, number]> = []
    await tape(paper, { onProgress: (c, l) => seen.push([c, l]) })
    expect([...paper.children].map((c) => `${c.tagName.toLowerCase()}.${c.className}:${c.textContent}`)).toEqual([
      'span.dp-receipt__row:Selam',
      'span.dp-receipt__row:dünya',
    ])
    expect(seen).toEqual([[11, 2]])
  })

  it('takes the element that contains the paper as well as the paper itself', async () => {
    const { host, paper } = printer(SMS_ROWS)
    const seen: Array<[number, number]> = []
    const run = tape(host.querySelector<HTMLElement>('.dp-receipt')!, { onProgress: (c, l) => seen.push([c, l]) })
    await env.clock.drain(10)
    await run
    expect(seen.at(-1)).toEqual([116, 7])
    expect(paper.style.transform).toBe('')
  })
})

describe('tape: printing (row 5)', () => {
  it('feeds up out of the slot: clip and translate move together, the slot is printing, and it all clears at the end', async () => {
    const { paper, slot } = printer(SMS_ROWS)
    const run = tape(paper, { lineDuration: 0.05 })
    expect(slot.classList.contains('is-printing')).toBe(true)
    // The paper is 170 px tall; the torn top edge (y = 10) shows first, before any frame.
    expect(paper.style.clipPath).toBe('inset(0 0 160.0px 0)')
    expect(paper.style.transform).toBe('translateY(160.0px)')
    await env.clock.frame(5)
    expect(paper.style.clipPath).toBe('inset(0 0 140.0px 0)') // the first line (its bottom is at y = 30) is out
    expect(paper.style.transform).toBe('translateY(140.0px)')
    const clips = new Set<string>()
    for (let i = 0; i < 40; i++) {
      await env.clock.frame(10)
      clips.add(paper.style.clipPath)
    }
    expect(clips.size).toBeGreaterThan(3) // it advanced line by line
    await env.clock.drain(10)
    expect(await run).toBe(true)
    expect(paper.style.clipPath).toBe('')
    expect(paper.style.transform).toBe('')
    expect(slot.classList.contains('is-printing')).toBe(false)
  })

  it('a line appears every lineDuration, after the delay', async () => {
    const { paper } = printer(SMS_ROWS)
    const at: number[] = []
    const run = tape(paper, { lineDuration: 0.1, delay: 0.2, onProgress: () => at.push(env.clock.t) })
    await env.clock.drain(10)
    await run
    expect(at[1]! - at[0]!).toBeGreaterThanOrEqual(200) // the delay
    for (let i = 2; i < 7; i++) {
      const gap = at[i]! - at[i - 1]!
      expect(gap).toBeGreaterThanOrEqual(100)
      expect(gap).toBeLessThanOrEqual(120)
    }
  })

  it('flicks each line as it lands: a two-step fade-in from 35%, as long as the line takes (at least 60 ms)', async () => {
    const calls: Array<{ el: Element; frames: unknown; options: unknown }> = []
    Object.defineProperty(Element.prototype, 'animate', {
      configurable: true,
      writable: true,
      value(this: Element, frames: unknown, options: unknown) {
        calls.push({ el: this, frames, options })
        return null
      },
    })
    try {
      const { paper } = printer(SMS_ROWS)
      const run = tape(paper, { lineDuration: 0.2 })
      await env.clock.drain(10)
      await run
      expect(calls).toHaveLength(7) // one per line, the head and the cut included
      expect(calls.map((c) => c.el)).toEqual([...paper.children])
      expect(calls[1]!.frames).toEqual([{ opacity: 0.35 }, { opacity: 1 }])
      expect(calls[1]!.options).toEqual({ duration: 180, easing: 'steps(2, end)' }) // 0.2 s x 900
      const quick = printer(SMS_ROWS)
      calls.length = 0
      const run2 = tape(quick.paper, { lineDuration: 0.01 })
      await env.clock.drain(10)
      await run2
      expect(calls[0]!.options).toEqual({ duration: 60, easing: 'steps(2, end)' })
      calls.length = 0
      setReduced()
      await tape(printer(SMS_ROWS).paper)
      expect(calls).toHaveLength(0)
    } finally {
      delete (Element.prototype as { animate?: unknown }).animate
    }
  })

  it('makes a static paper positioned, so the clip and translate have a box to work in', async () => {
    const { paper } = printer(SMS_ROWS)
    const run = tape(paper)
    expect(paper.style.position).toBe('relative')
    await env.clock.drain(10)
    await run
  })

  it('clears the clip and the slot when a second call cancels the first, and the first resolves false', async () => {
    const { paper, slot } = printer(SMS_ROWS)
    const first = tape(paper, { lineDuration: 0.1 })
    await env.clock.advance(250, 10)
    expect(paper.style.clipPath).not.toBe('')
    setReduced()
    const second = tape(paper)
    expect(await first).toBe(false)
    expect(await second).toBe(true)
    expect(paper.style.clipPath).toBe('')
    expect(paper.style.transform).toBe('')
    expect(slot.classList.contains('is-printing')).toBe(false)
    await env.clock.advance(500, 10) // and the cancelled print stays cancelled
    expect(paper.style.clipPath).toBe('')
  })

  it('reduced motion reports the total at once and prints nothing', async () => {
    setReduced()
    const { paper, slot } = printer(SMS_ROWS)
    const seen: Array<[number, number]> = []
    expect(await tape(paper, { onProgress: (c, l) => seen.push([c, l]) })).toBe(true)
    expect(seen).toEqual([[116, 7]])
    expect(paper.style.clipPath).toBe('')
    expect(slot.classList.contains('is-printing')).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('without layout (a paper of no height) it is the same as reduced: the total now', async () => {
    const host = html(unit(SMS_ROWS)) // jsdom: offsetHeight is 0
    const seen: Array<[number, number]> = []
    expect(await tape(host.querySelector<HTMLElement>('.dp-receipt__paper')!, { onProgress: (c, l) => seen.push([c, l]) })).toBe(true)
    expect(seen).toEqual([[116, 7]])
    expect(env.clock.pending).toBe(0)
  })

  it('resolves false for a missing element', async () => {
    expect(await tape(null)).toBe(false)
  })
})

describe('tape: frame by frame, the same as the approved source (row 5)', () => {
  it('the SMS tape and the email tape', async () => {
    for (const rows of [SMS_ROWS, EMAIL_ROWS]) {
      const t = await expectParity(
        () => lay(fragment(unit(rows))),
        (api, root, log, clock) => {
          const paper = root.querySelector<HTMLElement>('.dp-receipt__paper')!
          void api.tape(paper, { delay: 0.05, lineDuration: 0.06, onProgress: (c, l) => log(`${clock.t - 1000} ${c}/${l} ${paper.style.clipPath} ${paper.style.transform}`) }).then((ok) => log('tape ' + ok))
        },
        { frames: 80, step: 10 },
      )
      expect(t.log.at(-1)).toBe('tape true')
    }
  })

  it('cancelled by a replay', async () => {
    await expectParity(
      () => lay(fragment(unit(SMS_ROWS))),
      async (api, root, log, clock) => {
        const paper = root.querySelector<HTMLElement>('.dp-receipt__paper')!
        void api.tape(paper, { onProgress: (c, l) => log(`a ${c}/${l}`) }).then((ok) => log('first ' + ok))
        await clock.advance(200, 10)
        void api.tape(paper, { delay: 0.1, onProgress: (c, l) => log(`b ${c}/${l}`) }).then((ok) => log('second ' + ok))
      },
      { frames: 90, step: 10 },
    )
  })

  it('reduced, and a paper with no rows', async () => {
    await expectParity(
      () => lay(fragment(unit(SMS_ROWS))),
      (api, root, log) => void api.tape(root.querySelector<HTMLElement>('.dp-receipt__paper')!, { onProgress: (c, l) => log(`${c}/${l}`) }).then((ok) => log('tape ' + ok)),
      { frames: 3, reduced: true },
    )
    await expectParity(
      () => fragment(unit('')),
      (api, root, log) => void api.tape(root.querySelector<HTMLElement>('.dp-receipt__paper')!, { onProgress: (c, l) => log(`${c}/${l}`) }).then((ok) => log('tape ' + ok)),
      { frames: 3 },
    )
  })
})
