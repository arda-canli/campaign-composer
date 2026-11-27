import { cssNum } from './dom'
import { ease } from './ease'
import { claim, done, tween, wait } from './job'
import { reduced } from './reduced'

export interface StampOptions {
  /** Element that takes the hit; default the closest .dp-signoff; null for none. */
  sheet?: HTMLElement | null
  /** Seconds for the landing (default 0.26). */
  duration?: number
  delay?: number
}

/**
 * Rubber stamp: lands big and tilted, settles to its resting angle (--dp-stamp-r, default -8deg)
 * with an overshoot, then the sheet under it takes the hit (a short jolt). Removes is-pending
 * and the hidden attribute. The landing is smooth (a person is stamping); the jolt is physical.
 * @param el The .dp-stamp.
 */
export function stamp(el: HTMLElement | null | undefined, opts: StampOptions = {}): Promise<boolean> {
  if (!el) return Promise.resolve(false)
  const j = claim(el, 'stamp')
  const sheet = opts.sheet === null ? null : (opts.sheet ?? el.closest<HTMLElement>('.dp-signoff'))
  const rest = cssNum(el, '--dp-stamp-r', -8)
  const clear = (): void => {
    el.style.transform = ''
    el.style.opacity = ''
    if (sheet) sheet.style.transform = ''
  }
  clear()
  el.hidden = false
  el.classList.remove('is-pending')
  if (reduced()) {
    done(j)
    return Promise.resolve(true)
  }
  j.cleanup.push(clear)
  el.style.opacity = '0'
  const pop = ease.back(1.8)
  const jolt: Array<[number, number]> = [
    [0, 0],
    [1.5, 5],
    [-1.2, -1.6],
    [0.6, 0.8],
    [0, 0],
  ]
  return wait(j, +(opts.delay ?? 0) || 0)
    .then((ok) => {
      if (!ok) return false
      return tween(j, opts.duration != null ? +opts.duration : 0.26, (p) => {
        const e = pop(p)
        el.style.transform = 'rotate(' + (rest - 10 * (1 - e)).toFixed(2) + 'deg) scale(' + (2.3 - 1.3 * e).toFixed(3) + ')'
        el.style.opacity = String(Math.min(1, p * 3))
      })
    })
    .then((ok) => {
      if (!ok) return false
      el.style.transform = ''
      el.style.opacity = ''
      if (!sheet) {
        done(j)
        return true
      }
      return tween(j, 0.22, (p) => {
        const f = p * (jolt.length - 1)
        const i = Math.min(jolt.length - 2, Math.floor(f))
        const u = f - i
        const [x0, y0] = jolt[i]!
        const [x1, y1] = jolt[i + 1]!
        sheet.style.transform = 'translate(' + (x0 + (x1 - x0) * u).toFixed(2) + 'px,' + (y0 + (y1 - y0) * u).toFixed(2) + 'px)'
      }).then((ok2) => {
        if (ok2) {
          sheet.style.transform = ''
          done(j)
        }
        return ok2
      })
    })
}
