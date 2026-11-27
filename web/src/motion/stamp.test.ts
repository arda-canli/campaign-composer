import { describe, expect, it } from 'vitest'
import { stamp } from './stamp'
import { expectParity } from '@/test/motionParity'
import { fragment, html } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

const SIGNOFF = (style = '') =>
  `<article class="dp-signoff"><div class="dp-stamp is-pending" hidden ${style} role="img" aria-label="Approved"><span class="dp-stamp__big">Approved</span></div></article>`

function stamped(style?: string) {
  const host = html(SIGNOFF(style))
  return { sheet: host.querySelector<HTMLElement>('.dp-signoff')!, el: host.querySelector<HTMLElement>('.dp-stamp')! }
}

describe('stamp (row 7)', () => {
  it('removes is-pending and the hidden attribute as soon as it is called', () => {
    const { el } = stamped()
    void stamp(el)
    expect(el.classList.contains('is-pending')).toBe(false)
    expect(el.hidden).toBe(false)
  })

  it('lands big, tilted and transparent, then settles at its resting angle with an overshoot', async () => {
    const { el } = stamped()
    const run = stamp(el, { duration: 1 })
    expect(el.style.opacity).toBe('0')
    await env.clock.frame(100) // the delay of 0 settles
    await env.clock.frame(100) // p = 0: back.out(1.8)(0) = 0, so 10 degrees off the -8 rest and 2.3 times the size
    expect(el.style.transform).toBe('rotate(-18.00deg) scale(2.300)')
    expect(el.style.opacity).toBe('0')
    await env.clock.advance(500, 100) // p = 0.5
    expect(el.style.opacity).toBe('1') // fades in over the first third
    await env.clock.drain(100)
    expect(await run).toBe(true)
  })

  it('rests at --dp-stamp-r when the stamp sets one', async () => {
    const { el } = stamped('style="--dp-stamp-r:-6deg"')
    void stamp(el, { duration: 1 })
    await env.clock.frame(100)
    await env.clock.frame(100)
    expect(el.style.transform).toBe('rotate(-16.00deg) scale(2.300)')
  })

  it('ends clean: no inline transform or opacity on the stamp, none on the sheet', async () => {
    const { el, sheet } = stamped()
    const run = stamp(el)
    await env.clock.drain(10)
    expect(await run).toBe(true)
    expect(el.style.transform).toBe('')
    expect(el.style.opacity).toBe('')
    expect(sheet.style.transform).toBe('')
  })

  it('the sheet under the stamp takes a short jolt, after the landing', async () => {
    const { el, sheet } = stamped()
    void stamp(el, { duration: 0.2 })
    const seen = new Set<string>()
    for (let i = 0; i < 80; i++) {
      await env.clock.frame(10)
      seen.add(sheet.style.transform)
    }
    expect([...seen].filter((t) => t.startsWith('translate(')).length).toBeGreaterThan(3)
    expect(sheet.style.transform).toBe('')
  })

  it('takes the sheet from the options, and null means no jolt (it ends after the landing alone)', async () => {
    const { el, sheet } = stamped()
    const other = document.createElement('div')
    document.body.appendChild(other)
    const run = stamp(el, { sheet: other, duration: 0.1 })
    let joltOnOther = false
    for (let i = 0; i < 60; i++) {
      await env.clock.frame(10)
      if (other.style.transform.startsWith('translate(')) joltOnOther = true
      expect(sheet.style.transform).toBe('')
    }
    await run
    expect(joltOnOther).toBe(true)

    const bare = stamped()
    const t0 = env.clock.t
    let done = 0
    void stamp(bare.el, { sheet: null, duration: 0.1 }).then(() => (done = env.clock.t))
    await env.clock.drain(10)
    expect(done - t0).toBeLessThan(150) // 0.1 s, no 0.22 s jolt
  })

  it('waits for the delay', async () => {
    const { el } = stamped()
    void stamp(el, { delay: 0.5, duration: 0.2 })
    await env.clock.advance(400, 10)
    expect(el.style.transform).toBe('') // still waiting, hidden by its opacity
    expect(el.style.opacity).toBe('0')
    await env.clock.advance(250, 10)
    expect(el.style.transform).not.toBe('')
  })

  it('reduced motion: final state at once, no frames', async () => {
    setReduced()
    const { el } = stamped()
    expect(await stamp(el)).toBe(true)
    expect(el.classList.contains('is-pending')).toBe(false)
    expect(el.hidden).toBe(false)
    expect(el.style.opacity).toBe('')
    expect(env.clock.pending).toBe(0)
  })

  it('a second call cancels the first: it resolves false and nothing is left half-way', async () => {
    const { el, sheet } = stamped()
    const first = stamp(el, { duration: 1 })
    await env.clock.advance(300, 10)
    expect(el.style.transform).not.toBe('')
    setReduced()
    void stamp(el)
    expect(await first).toBe(false)
    expect(el.style.transform).toBe('')
    expect(el.style.opacity).toBe('')
    expect(sheet.style.transform).toBe('')
  })

  it('resolves false for a missing stamp', async () => {
    expect(await stamp(null)).toBe(false)
  })

  it('frame by frame, the same as the approved source', async () => {
    const t = await expectParity(
      () => fragment(SIGNOFF('style="--dp-stamp-r:-7deg"')),
      (api, root, log) => void api.stamp(root.querySelector<HTMLElement>('.dp-stamp')!, { delay: 0.1 }).then((ok) => log('stamp ' + ok)),
      { frames: 70, step: 10 },
    )
    expect(t.log).toEqual(['stamp true'])
    await expectParity(
      () => fragment(SIGNOFF()),
      (api, root, log) => void api.stamp(root.querySelector<HTMLElement>('.dp-stamp')!, { sheet: null, duration: 0.15 }).then((ok) => log('nosheet ' + ok)),
      { frames: 40, step: 10 },
    )
    await expectParity(
      () => fragment(SIGNOFF()),
      async (api, root, log, clock) => {
        const el = root.querySelector<HTMLElement>('.dp-stamp')!
        void api.stamp(el, { duration: 0.5 }).then((ok) => log('first ' + ok))
        await clock.advance(200, 10)
        void api.stamp(el, { duration: 0.2 }).then((ok) => log('second ' + ok))
      },
      { frames: 60, step: 10 },
    )
    await expectParity(() => fragment(SIGNOFF()), (api, root, log) => void api.stamp(root.querySelector<HTMLElement>('.dp-stamp')!).then((ok) => log('r ' + ok)), { frames: 2, reduced: true })
  })
})
