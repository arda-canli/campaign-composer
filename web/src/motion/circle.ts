import { ease } from './ease'
import { claim, done, tween, wait } from './job'
import { reduced } from './reduced'

export interface CircleOptions {
  /** Seconds (default 0.55). */
  duration?: number
  delay?: number
  /** Draw it complete now. */
  instant?: boolean
}

const SVGNS = 'http://www.w3.org/2000/svg'

// A loose hand-drawn loop that overshoots its start, in a 100 x 60 box (stretched to fit).
const RING_D = 'M74 9C56 -1 14 4 7 27C0 51 46 60 78 49C97 42 99 19 66 8'
const RING_PTS: Array<[string, string]> = (() => {
  const segs = [
    [74, 9, 56, -1, 14, 4, 7, 27],
    [7, 27, 0, 51, 46, 60, 78, 49],
    [78, 49, 97, 42, 99, 19, 66, 8],
  ] as const
  const pts: Array<[string, string]> = []
  segs.forEach((s, si) => {
    for (let k = si ? 1 : 0; k <= 30; k++) {
      const t = k / 30
      const u = 1 - t
      pts.push([
        (u * u * u * s[0] + 3 * u * u * t * s[2] + 3 * u * t * t * s[4] + t * t * t * s[6]).toFixed(2),
        (u * u * u * s[1] + 3 * u * u * t * s[3] + 3 * u * t * t * s[5] + t * t * t * s[7]).toFixed(2),
      ])
    }
  })
  return pts
})()

/**
 * Hand-drawn circle around a number ("Duplicates 0"). Injects an SVG ring into the element
 * (class dp-circle is added) and draws it in one stroke. The ring colour is
 * --dp-circle-color (default Signal). Drawn by growing the path, so it works with
 * non-scaling strokes in every browser.
 * @param el The element holding the number.
 */
export function circle(el: HTMLElement | null | undefined, opts: CircleOptions = {}): Promise<boolean> {
  if (!el || typeof document === 'undefined') return Promise.resolve(false)
  const j = claim(el, 'circle')
  el.classList.add('dp-circle')
  let svg = el.querySelector(':scope > .dp-circle__ring')
  if (!svg) {
    svg = document.createElementNS(SVGNS, 'svg')
    svg.setAttribute('class', 'dp-circle__ring')
    svg.setAttribute('viewBox', '0 0 100 60')
    svg.setAttribute('preserveAspectRatio', 'none')
    svg.setAttribute('aria-hidden', 'true')
    svg.setAttribute('focusable', 'false')
    svg.appendChild(document.createElementNS(SVGNS, 'path'))
    el.appendChild(svg)
  }
  const path = svg.querySelector('path')!
  const full = (): void => path.setAttribute('d', RING_D)
  if (reduced() || opts.instant) {
    full()
    done(j)
    return Promise.resolve(true)
  }
  j.cleanup.push(full)
  path.setAttribute('d', 'M74 9')
  const n = RING_PTS.length
  return wait(j, +(opts.delay ?? 0) || 0)
    .then((ok) => {
      if (!ok) return false
      return tween(j, opts.duration != null ? +opts.duration : 0.55, (p) => {
        const k = Math.max(2, Math.round(ease.quad(p) * n))
        let d = 'M' + RING_PTS[0]!.join(' ')
        for (let i = 1; i < k; i++) d += 'L' + RING_PTS[i]!.join(' ')
        path.setAttribute('d', d)
      })
    })
    .then((ok) => {
      if (ok) {
        full()
        done(j)
      }
      return ok
    })
}
