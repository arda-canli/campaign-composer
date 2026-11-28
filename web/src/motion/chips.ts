import { accent, cssNum } from './dom'
import { ease } from './ease'
import { claim, done, tween, wait, type Job } from './job'
import { reduced } from './reduced'

/** The remove button's accessible names; the argument is the chip's text. Default English. */
export interface ChipLabels {
  remove: (rule: string) => string
  restore: (rule: string) => string
}

const CHIP_LABELS: ChipLabels = { remove: (t) => 'Remove rule: ' + t, restore: (t) => 'Add rule back: ' + t }

export interface PunchOptions {
  labels?: ChipLabels
  /** Seconds before the punch. */
  delay?: number
  /** Jump to the punched state. */
  instant?: boolean
}

export interface UnpunchOptions {
  labels?: ChipLabels
  /** Also collapse the die and remove it from the DOM. */
  remove?: boolean
  /** Skip the animation. */
  instant?: boolean
}

function chipDie(chip: HTMLElement): HTMLElement | null {
  const p = chip.parentElement
  return p && p.classList.contains('dp-die') ? p : null
}

function chipLift(chip: HTMLElement): { x: number; y: number; r: number } {
  return chipDie(chip) ? { x: -4, y: -5, r: cssNum(chip, '--dp-chip-r', 0) } : { x: 0, y: 0, r: 0 }
}

function chipText(chip: HTMLElement): string {
  const t = chip.querySelector('.dp-chip__text')
  return (t ? t.textContent : chip.textContent)?.trim() ?? ''
}

function chipLabel(chip: HTMLElement, inPlay: boolean, labels: ChipLabels = CHIP_LABELS): void {
  const x = chip.querySelector('.dp-chip__x')
  if (x) x.setAttribute('aria-label', (inPlay ? labels.remove : labels.restore)(chipText(chip)))
}

function place(el: HTMLElement, x: number, y: number, r: number, s: number): void {
  el.style.transform = 'translate(' + x.toFixed(2) + 'px,' + y.toFixed(2) + 'px) rotate(' + r.toFixed(2) + 'deg) scale(' + s.toFixed(3) + ')'
}

/**
 * Die-cut punch: the chip is pressed flat into its dashed die, then pops out to its lifted,
 * slightly rotated rest pose with a small overshoot (back.out(3), 0.2 s). Removes is-out.
 * With a delay, the chip shows as a flat dashed cut-out until its turn, so a row of chips can
 * punch one by one. Updates the remove button's aria-label to "Remove rule: ...".
 * @param chip A .dp-chip, normally inside a .dp-die (sets the lift and --dp-chip-r tilt).
 */
export function punch(chip: HTMLElement | null | undefined, opts: PunchOptions = {}): Promise<boolean> {
  if (!chip) return Promise.resolve(false)
  const j = claim(chip, 'chip')
  const delay = +(opts.delay ?? 0) || 0
  const rest = (): void => {
    chip.style.transform = ''
    chip.classList.remove('is-punching')
    chip.classList.remove('is-out')
    chipLabel(chip, true, opts.labels)
  }
  if (reduced() || opts.instant) {
    rest()
    done(j)
    return Promise.resolve(true)
  }
  const lift = chipLift(chip)
  const die = chipDie(chip)
  const pop = ease.back(3)
  j.cleanup.push(rest)
  if (delay > 0) {
    chip.style.transform = ''
    chip.classList.add('is-out')
  }
  return wait(j, delay)
    .then((ok) => {
      if (!ok) return false
      chip.classList.remove('is-out')
      chip.classList.add('is-punching')
      chipLabel(chip, true, opts.labels)
      place(chip, 0, 0, 0, 0.9)
      if (die) accent(die, [{ backgroundColor: 'rgba(242, 90, 29, .22)' }, { backgroundColor: 'rgba(242, 90, 29, 0)' }], { duration: 260, easing: 'steps(3, end)' })
      return tween(j, 0.2, (p) => {
        const e = pop(p)
        place(chip, lift.x * e, lift.y * e, lift.r * e, 0.9 + 0.1 * e)
      })
    })
    .then((ok) => {
      if (ok) {
        rest()
        done(j)
      }
      return ok
    })
}

function collapseDie(j: Job, chip: HTMLElement): Promise<boolean> {
  const die = chip.closest<HTMLElement>('.dp-die') || chip
  const width = die.offsetWidth
  die.style.overflow = 'hidden'
  return tween(j, 0.22, (p) => {
    const e = ease.inOut(p)
    die.style.maxWidth = (width * (1 - e)).toFixed(1) + 'px'
    die.style.opacity = String(1 - e)
  }).then((ok) => {
    if (ok) {
      die.remove()
      done(j)
    }
    return ok
  })
}

/**
 * Removal: the chip lifts a hair, then drops back flat into its die in four hard steps and
 * stays there as a dashed, struck-through cut-out (is-out; the x turns into a +), so it can
 * be punched back in with punch. A system chip (.dp-chip--sys, the consent rule) refuses
 * with a short mechanical shake and resolves false.
 * @returns false for a system chip or when cancelled.
 */
export function unpunch(chip: HTMLElement | null | undefined, opts: UnpunchOptions = {}): Promise<boolean> {
  if (!chip) return Promise.resolve(false)
  const j = claim(chip, 'chip')
  const lift = chipLift(chip)
  if (chip.classList.contains('dp-chip--sys')) {
    if (reduced()) {
      done(j)
      return Promise.resolve(false)
    }
    j.cleanup.push(() => {
      chip.style.transform = ''
    })
    return tween(j, 0.3, (p) => {
      const k = Math.floor(p * 6)
      const dx = p >= 1 ? 0 : (k % 2 ? -3 : 3) * (1 - p)
      place(chip, lift.x + dx, lift.y, lift.r, 1)
    }).then(() => {
      chip.style.transform = ''
      done(j)
      return false
    })
  }
  const flat = (): void => {
    chip.style.transform = ''
    chip.classList.remove('is-punching')
    chip.classList.add('is-out')
    chipLabel(chip, false, opts.labels)
  }
  if (reduced() || opts.instant) {
    flat()
    if (opts.remove) {
      const d = chip.closest('.dp-die')
      ;(d || chip).remove()
    }
    done(j)
    return Promise.resolve(true)
  }
  j.cleanup.push(() => {
    chip.style.transform = ''
    chip.classList.remove('is-punching')
  })
  const drop = ease.steps(4)
  return tween(j, 0.09, (p) => {
    const e = ease.out(p)
    place(chip, lift.x - 2 * e, lift.y - 4 * e, lift.r * (1 + 0.5 * e), 1 + 0.03 * e)
  })
    .then((ok) => {
      if (!ok) return false
      chip.classList.add('is-punching')
      return tween(j, 0.16, (p) => {
        const e = 1 - drop(p)
        place(chip, (lift.x - 2) * e, (lift.y - 4) * e, lift.r * 1.5 * e, 0.98 + 0.05 * e)
      })
    })
    .then((ok) => {
      if (!ok) return false
      flat()
      if (!opts.remove) {
        done(j)
        return true
      }
      return collapseDie(j, chip)
    })
}
