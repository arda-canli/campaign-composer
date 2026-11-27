import { clamp } from './dom'
import { ease } from './ease'
import { claim, done, tween, wait } from './job'
import { reduced } from './reduced'

export interface SignatureOptions {
  /** Seconds for the whole signature (default 1.2). */
  duration?: number
  delay?: number
}

function pathsOf(el: SVGPathElement | SVGSVGElement | null | undefined): SVGPathElement[] {
  if (!el) return []
  if (el.tagName && el.tagName.toLowerCase() === 'path') return [el as SVGPathElement]
  return Array.from(el.querySelectorAll('path'))
}

/**
 * Smooth signature: draws the stroke(s) like a pen (sine in-out), the human counterpart to the
 * mechanical system motion. The path is fully drawn at rest; this hides and redraws it.
 * Several paths draw one after another, timed by length.
 * @param el A <path>, or an <svg> whose paths form the signature.
 */
export function signature(el: SVGPathElement | SVGSVGElement | null | undefined, opts: SignatureOptions = {}): Promise<boolean> {
  const paths = pathsOf(el)
  if (!paths.length) return Promise.resolve(false)
  const j = claim(el, 'sig')
  const lens = paths.map((p) => {
    try {
      return p.getTotalLength()
    } catch {
      return 0
    }
  })
  const sum = lens.reduce((a, b) => a + b, 0)
  const clear = (): void => {
    paths.forEach((p) => {
      p.style.strokeDasharray = ''
      p.style.strokeDashoffset = ''
    })
  }
  clear()
  if (reduced() || !sum) {
    done(j)
    return Promise.resolve(true)
  }
  j.cleanup.push(clear)
  paths.forEach((p, i) => {
    p.style.strokeDasharray = lens[i] + ' ' + (lens[i]! + 2)
    p.style.strokeDashoffset = String(lens[i])
  })
  const seconds = opts.duration != null ? +opts.duration : 1.2
  return wait(j, +(opts.delay ?? 0) || 0)
    .then((ok) => {
      if (!ok) return false
      return tween(j, seconds, (p) => {
        let drawn = ease.human(p) * sum
        for (let i = 0; i < paths.length; i++) {
          const take = clamp(drawn, 0, lens[i]!)
          paths[i]!.style.strokeDashoffset = String(lens[i]! - take)
          drawn -= lens[i]!
        }
      })
    })
    .then((ok) => {
      if (ok) {
        clear()
        done(j)
      }
      return !!ok
    })
}
