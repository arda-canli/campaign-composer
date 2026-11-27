import { accent, mk } from './dom'
import { ease } from './ease'
import { group, pad } from './format'
import { claim, done, now, tween } from './job'
import { reduced } from './reduced'

export interface FlapOptions {
  /** Minimum digits, zero-padded (default: the element's data-pad, or 0). pad 4 shows 968 as 0,968. */
  pad?: number
  /** Seconds to count from the current value (numbers only). 0 cuts now. */
  duration?: number
  /** Discrete stops while counting (default 20 per second): mechanical, not smooth. */
  steps?: number
  /** Start value; the default is the current value. */
  from?: number
  /** Group thousands with commas (default true). */
  comma?: boolean
  /** Flick the tiles that changed (default true). */
  cut?: boolean
}

const CELL = /[0-9A-Za-z]/

// The time a tile last flicked, kept on the tile itself so it goes when the tile does.
const FLICKED = Symbol('dp.flicked')
type Tile = HTMLElement & { [FLICKED]?: number }

function flapParts(el: HTMLElement): { cells: HTMLElement; sr: HTMLElement | null } {
  let cells: HTMLElement | null = null
  let sr: HTMLElement | null = null
  for (const c of Array.from(el.children) as HTMLElement[]) {
    if (c.classList.contains('dp-flap__cells')) cells = c
    else if (c.classList.contains('dp-sr')) sr = c
  }
  if (!cells) {
    el.textContent = ''
    cells = mk('span', 'dp-flap__cells')
    cells.setAttribute('aria-hidden', 'true')
    sr = mk('span', 'dp-sr')
    el.appendChild(cells)
    el.appendChild(sr)
  }
  return { cells, sr }
}

// At most one flick per tile every 220 ms: a counter fed every frame (100 sends a second)
// stays readable instead of being permanently folded.
function flick(cell: Tile): void {
  const t = now()
  const last = cell[FLICKED]
  if (last && t - last < 220) return
  cell[FLICKED] = t
  accent(cell, [{ transform: 'perspective(3em) rotateX(-70deg)', filter: 'brightness(.9)' }, { transform: 'none', filter: 'none' }], {
    duration: 100,
    easing: 'steps(2, end)',
  })
}

function flapPaint(el: HTMLElement, str: string, cut: boolean): void {
  const parts = flapParts(el)
  const cells = parts.cells
  const chars = Array.from(str)
  const shape = chars.map((c) => (CELL.test(c) ? '#' : c)).join('')
  if (cells.getAttribute('data-shape') !== shape) {
    cells.textContent = ''
    for (const c of chars) {
      const isCell = CELL.test(c)
      cells.appendChild(mk(isCell ? 'b' : 'i', isCell ? 'dp-flap__d' : 'dp-flap__sep', c))
    }
    cells.setAttribute('data-shape', shape)
  } else {
    for (let i = 0; i < chars.length; i++) {
      const node = cells.children[i] as Tile
      if (node.textContent !== chars[i]) {
        node.textContent = chars[i] as string
        if (cut) flick(node)
      }
    }
  }
  if (parts.sr) parts.sr.textContent = str
}

function flapText(v: number, w: number, comma: boolean): string {
  const s = pad(Math.max(0, Math.round(v)), w)
  return comma ? group(s) : s
}

function flapValue(el: HTMLElement): number | null {
  const v = el.getAttribute('data-value')
  if (v !== null && v !== '' && Number.isFinite(+v)) return +v
  if (el.querySelector('.dp-flap__cells')) return null
  const digits = (el.textContent || '').replace(/[^0-9]/g, '')
  return digits ? +digits : null
}

/**
 * Split-flap counter. Numbers get comma grouping and one tile per digit; each change is a
 * hard cut with a short mechanical flick on the tiles that changed. Strings (clocks such as
 * "14:02:11") get one tile per letter or digit and a hard cut per change.
 * The element keeps the value in data-value and a visually hidden copy for screen readers.
 * @param el Any inline element; it gets the class dp-flap.
 * @param value Target. Numbers are rounded and clamped at 0.
 */
export function flap(el: HTMLElement | null | undefined, value: number | string, opts: FlapOptions = {}): Promise<boolean> {
  if (!el || typeof document === 'undefined') return Promise.resolve(false)
  const j = claim(el, 'flap')
  el.classList.add('dp-flap')
  const w = opts.pad != null ? +opts.pad : +(el.getAttribute('data-pad') || 0)
  const comma = opts.comma !== false
  const numeric = typeof value === 'number' && Number.isFinite(value)
  const paint = (v: number | string, cut: boolean): void => {
    flapPaint(el, numeric ? flapText(v as number, w, comma) : String(v), cut)
    el.setAttribute('data-value', numeric ? String(Math.max(0, Math.round(v as number))) : String(v))
  }
  let from = opts.from != null ? +opts.from : flapValue(el)
  const seconds = reduced() ? 0 : +(opts.duration || 0)
  if (!numeric || !(seconds > 0)) {
    paint(value, opts.cut !== false)
    done(j)
    return Promise.resolve(true)
  }
  if (from === null || !Number.isFinite(from)) from = 0
  const start = from
  const stepper = ease.steps(opts.steps || Math.max(4, Math.round(seconds * 20)))
  let last: number | null = null
  return tween(j, seconds, (p) => {
    const v = Math.round(start + (value - start) * stepper(p))
    if (v !== last) {
      last = v
      paint(v, true)
    }
  }).then((ok) => {
    if (ok) done(j)
    return ok
  })
}
