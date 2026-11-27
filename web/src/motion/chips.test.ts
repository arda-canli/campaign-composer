import { describe, expect, it } from 'vitest'
import { punch, unpunch } from './chips'
import { expectParity } from '@/test/motionParity'
import { fragment, html, layout } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'

const env = useFrameClock()

const CHIP = `<span class="dp-chip" style="--dp-chip-r:-1.5deg"><span class="dp-chip__no" aria-hidden="true">1</span><span class="dp-chip__text" lang="tr">city = İstanbul</span><button class="dp-chip__x" type="button" aria-label="Remove rule: city = İstanbul"></button></span>`
const DIE = `<ul><li class="dp-die">${CHIP}</li></ul>`
const SYS = `<ul><li class="dp-die"><span class="dp-chip dp-chip--sys" style="--dp-chip-r:1.6deg"><span class="dp-chip__no">SYS</span><span class="dp-chip__text">consent: SMS / email</span><span class="dp-chip__lock"></span></span></li></ul>`

function chipIn(markup = DIE) {
  const host = html(markup)
  return {
    host,
    die: host.querySelector<HTMLElement>('.dp-die'),
    chip: host.querySelector<HTMLElement>('.dp-chip')!,
    x: host.querySelector<HTMLElement>('.dp-chip__x'),
  }
}

describe('unpunch (row 4)', () => {
  it('lifts a hair, drops flat in hard steps, and stays as a struck-through cut-out: is-out, no is-punching, label "Add rule back"', async () => {
    const { chip, x } = chipIn()
    const run = unpunch(chip)
    await env.clock.frame(10)
    expect(chip.classList.contains('is-out')).toBe(false) // still in play while it lifts
    await env.clock.advance(120, 10) // past the 0.09 s lift: the drop phase has begun
    expect(chip.classList.contains('is-punching')).toBe(true)
    await env.clock.advance(300, 10)
    expect(await run).toBe(true)
    expect(chip.classList.contains('is-out')).toBe(true)
    expect(chip.classList.contains('is-punching')).toBe(false)
    expect(chip.style.transform).toBe('')
    expect(x!.getAttribute('aria-label')).toBe('Add rule back: city = İstanbul')
  })

  it('refuses a system chip: it shakes, then resolves false and never becomes is-out', async () => {
    const { chip } = chipIn(SYS)
    const run = unpunch(chip)
    await env.clock.frame(10)
    await env.clock.frame(10)
    expect(chip.style.transform).toMatch(/^translate\(/) // the shake
    await env.clock.advance(400, 10)
    expect(await run).toBe(false)
    expect(chip.classList.contains('is-out')).toBe(false)
    expect(chip.style.transform).toBe('')
  })

  it('refuses a system chip at once under reduced motion, with no shake', async () => {
    setReduced()
    const { chip } = chipIn(SYS)
    expect(await unpunch(chip)).toBe(false)
    expect(chip.style.transform).toBe('')
    expect(env.clock.pending).toBe(0)
  })

  it('instant: flat cut-out now, resolves true, no frames', async () => {
    const { chip, x } = chipIn()
    chip.classList.add('is-punching')
    expect(await unpunch(chip, { instant: true })).toBe(true)
    expect(chip.classList.contains('is-out')).toBe(true)
    expect(chip.classList.contains('is-punching')).toBe(false)
    expect(x!.getAttribute('aria-label')).toBe('Add rule back: city = İstanbul')
    expect(env.clock.pending).toBe(0)
  })

  it('instant with remove takes the whole die out of the DOM, and the chip alone when it has no die', async () => {
    const { host, chip } = chipIn()
    expect(await unpunch(chip, { instant: true, remove: true })).toBe(true)
    expect(host.querySelector('.dp-die')).toBeNull()

    const bare = html(CHIP)
    expect(await unpunch(bare.querySelector<HTMLElement>('.dp-chip')!, { instant: true, remove: true })).toBe(true)
    expect(bare.querySelector('.dp-chip')).toBeNull()
  })

  it('reduced motion is the instant path', async () => {
    setReduced()
    const { chip } = chipIn()
    expect(await unpunch(chip)).toBe(true)
    expect(chip.classList.contains('is-out')).toBe(true)
    expect(env.clock.pending).toBe(0)
  })

  it('remove: collapses the die, then takes it out of the DOM', async () => {
    const { host, die, chip } = chipIn()
    layout(die!, { offsetWidth: 180 })
    const run = unpunch(chip, { remove: true })
    await env.clock.advance(350, 10) // the lift and drop are 0.25 s
    expect(host.contains(die)).toBe(true)
    expect(die!.style.overflow).toBe('hidden')
    expect(Number.parseFloat(die!.style.maxWidth)).toBeLessThan(180)
    await env.clock.advance(400, 10)
    expect(await run).toBe(true)
    expect(host.querySelector('.dp-die')).toBeNull()
  })

  it('does nothing for a missing chip', async () => {
    expect(await unpunch(null)).toBe(false)
  })
})

describe('punch (row 4)', () => {
  it('presses flat into the die, pops out with an overshoot, and rests: no is-out, no is-punching, label "Remove rule"', async () => {
    const { chip, x } = chipIn()
    chip.classList.add('is-out')
    x!.setAttribute('aria-label', 'Add rule back: city = İstanbul')
    const run = punch(chip)
    await env.clock.frame(10)
    expect(chip.classList.contains('is-out')).toBe(false)
    expect(chip.classList.contains('is-punching')).toBe(true)
    expect(chip.style.transform).toBe('translate(0.00px,0.00px) rotate(0.00deg) scale(0.900)')
    expect(x!.getAttribute('aria-label')).toBe('Remove rule: city = İstanbul')
    await env.clock.advance(110, 10) // halfway through the 0.2 s pop: back.out(3) is at 1.25, past the rest pose
    expect(chip.style.transform).toBe('translate(-5.00px,-6.25px) rotate(-1.88deg) scale(1.025)')
    await env.clock.advance(200, 10)
    expect(await run).toBe(true)
    expect(chip.classList.contains('is-punching')).toBe(false)
    expect(chip.classList.contains('is-out')).toBe(false)
    expect(chip.style.transform).toBe('')
  })

  it('with a delay the chip waits as a flat dashed cut-out until its turn', async () => {
    const { chip } = chipIn()
    const run = punch(chip, { delay: 0.3 })
    expect(chip.classList.contains('is-out')).toBe(true)
    await env.clock.advance(200, 10)
    expect(chip.classList.contains('is-out')).toBe(true)
    expect(chip.classList.contains('is-punching')).toBe(false)
    await env.clock.advance(200, 10)
    expect(chip.classList.contains('is-out')).toBe(false)
    expect(chip.classList.contains('is-punching')).toBe(true)
    await env.clock.advance(300, 10)
    expect(await run).toBe(true)
  })

  it('instant: rests now, resolves true, no frames, label updated', async () => {
    const { chip, x } = chipIn()
    chip.classList.add('is-out')
    x!.setAttribute('aria-label', 'Add rule back: city = İstanbul')
    expect(await punch(chip, { instant: true })).toBe(true)
    expect(chip.classList.contains('is-out')).toBe(false)
    expect(x!.getAttribute('aria-label')).toBe('Remove rule: city = İstanbul')
    expect(env.clock.pending).toBe(0)
  })

  it('reduced motion is the instant path, even with a delay', async () => {
    setReduced()
    const { chip } = chipIn()
    chip.classList.add('is-out')
    expect(await punch(chip, { delay: 5 })).toBe(true)
    expect(chip.classList.contains('is-out')).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('does nothing for a missing chip', async () => {
    expect(await punch(null)).toBe(false)
  })
})

describe('chips: cancellation leaves a readable state (row 4)', () => {
  it('a punch superseded by an unpunch resolves false, and the unpunch decides the end state', async () => {
    const { chip } = chipIn()
    const first = punch(chip, { delay: 0.2 })
    await env.clock.advance(100, 10)
    const second = unpunch(chip, { instant: true })
    expect(await first).toBe(false)
    expect(await second).toBe(true)
    await env.clock.advance(500, 10)
    expect(chip.classList.contains('is-out')).toBe(true)
    expect(chip.classList.contains('is-punching')).toBe(false)
  })

  it('a punch cancelled mid-pop rests: no half-scaled chip is left behind', async () => {
    const { chip } = chipIn()
    const run = punch(chip)
    await env.clock.advance(60, 10)
    expect(chip.style.transform).not.toBe('')
    setReduced()
    void punch(chip) // the next call claims the slot and cancels the pop
    expect(await run).toBe(false)
    expect(chip.style.transform).toBe('')
    expect(chip.classList.contains('is-punching')).toBe(false)
    expect(chip.classList.contains('is-out')).toBe(false)
  })

  it('an unpunch cancelled mid-drop clears the pose and the pressing class', async () => {
    const { chip } = chipIn()
    const run = unpunch(chip)
    await env.clock.advance(150, 10)
    expect(chip.classList.contains('is-punching')).toBe(true)
    setReduced()
    void punch(chip)
    expect(await run).toBe(false)
    expect(chip.style.transform).toBe('')
    expect(chip.classList.contains('is-punching')).toBe(false)
  })

  it('a punch cancelled during its delay is not left as a cut-out', async () => {
    const { chip } = chipIn()
    const run = punch(chip, { delay: 1 })
    expect(chip.classList.contains('is-out')).toBe(true)
    setReduced()
    void punch(chip)
    expect(await run).toBe(false)
    expect(chip.classList.contains('is-out')).toBe(false)
  })
})

describe('chips: frame by frame, the same as the approved source (row 4)', () => {
  const fixture = () => fragment(DIE)
  const chipOf = (root: HTMLElement) => root.querySelector<HTMLElement>('.dp-chip')!

  it('unpunch, then punch back', async () => {
    const t = await expectParity(
      fixture,
      (api, root, log) => {
        const chip = chipOf(root)
        void api.unpunch(chip).then((ok) => {
          log('unpunch ' + ok)
          return api.punch(chip).then((ok2) => log('punch ' + ok2))
        })
      },
      { frames: 90, step: 10 },
    )
    expect(t.log.filter((l) => !l.startsWith('animate'))).toEqual(['unpunch true', 'punch true'])
    // The die takes a short orange flash when a chip is punched back in.
    expect(t.log.filter((l) => l.startsWith('animate') && l.includes('dp-die') && l.includes('rgba(242, 90, 29, .22)') && l.includes('steps(3, end)'))).toHaveLength(1)
  })

  it('punch with a delay', async () => {
    await expectParity(fixture, (api, root, log) => void api.punch(chipOf(root), { delay: 0.15 }).then((ok) => log('punch ' + ok)), { frames: 40, step: 10 })
  })

  it('unpunch with remove', async () => {
    await expectParity(
      () => {
        const root = fragment(DIE)
        layout(root.querySelector<HTMLElement>('.dp-die')!, { offsetWidth: 160 })
        return root
      },
      (api, root, log) => void api.unpunch(chipOf(root), { remove: true }).then((ok) => log('unpunch ' + ok)),
      { frames: 80, step: 10 },
    )
  })

  it('a system chip refusing', async () => {
    const t = await expectParity(
      () => fragment(SYS),
      (api, root, log) => void api.unpunch(chipOf(root)).then((ok) => log('unpunch ' + ok)),
      { frames: 40, step: 10 },
    )
    expect(t.log).toEqual(['unpunch false']) // the shake is a transform, not an animation
  })

  it('the instant and reduced paths', async () => {
    await expectParity(fixture, (api, root, log) => void api.unpunch(chipOf(root), { instant: true }).then((ok) => log('instant ' + ok)), { frames: 2 })
    await expectParity(fixture, (api, root, log) => void api.unpunch(chipOf(root)).then((ok) => log('reduced ' + ok)), { frames: 2, reduced: true })
  })
})
