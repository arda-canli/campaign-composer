import { accent, callback, mk, nfc } from './dom'
import { claim, done, wait } from './job'
import { reduced } from './reduced'

export interface TapeOptions {
  /** Called with (charsShown, linesShown) per line; drive a flap with it. */
  onProgress?: (chars: number, lines: number) => void
  /** Seconds per line (default 0.12). */
  lineDuration?: number
  /** Seconds before the first line. */
  delay?: number
}

const NOCOUNT = /\bdp-receipt__(head|lab|cut)\b/

// Safari still wants the prefixed property; lib.dom does not declare it.
function setClip(style: CSSStyleDeclaration, value: string): void {
  style.clipPath = value
  ;(style as CSSStyleDeclaration & { webkitClipPath: string }).webkitClipPath = value
}

function lineText(line: Element): string {
  let out = ''
  const walk = (node: Node): void => {
    for (let c = node.firstChild; c; c = c.nextSibling) {
      if (c.nodeType === 3) out += c.nodeValue
      else if (c.nodeType === 1) {
        const el = c as Element
        if (el.hasAttribute('data-value')) out += el.getAttribute('data-value')
        else walk(el)
      }
    }
  }
  walk(line)
  return out.trim()
}

function lineCount(line: Element): number {
  if (line.hasAttribute('data-dp-nocount') || line.getAttribute('aria-hidden') === 'true' || NOCOUNT.test(line.className)) return 0
  return Array.from(nfc(lineText(line))).length
}

function splitText(paper: HTMLElement): void {
  const lines = (paper.textContent ?? '').replace(/^\n+|\n+$/g, '').split('\n')
  paper.textContent = ''
  for (const t of lines) paper.appendChild(mk('span', 'dp-receipt__row', t.trim()))
}

/**
 * Receipt-tape print of the element's existing content, one line per step, feeding up out
 * of the slot below it (clip + translate, so layout never jumps). The torn top edge shows
 * first; the bottom edge and cut line arrive last. Adds is-printing to a sibling .dp-slot.
 *
 * Lines are the paper's child elements. A paper with no child elements is split on newlines.
 * Counting: each counted line adds its code points (NFC), plus 1 for the soft wrap between
 * counted lines. An element with data-value counts as that value, so
 * <span class="dp-var" data-value="Elif">{{first_name}}</span> counts 4, not 14.
 * Lines with data-dp-nocount, aria-hidden="true", or the head / lab / cut classes count 0.
 * @param el A .dp-receipt__paper, or an element that contains one.
 */
export function tape(el: HTMLElement | null | undefined, opts: TapeOptions = {}): Promise<boolean> {
  if (!el || typeof document === 'undefined') return Promise.resolve(false)
  const paper = el.classList.contains('dp-receipt__paper') ? el : (el.querySelector<HTMLElement>('.dp-receipt__paper') ?? el)
  const j = claim(paper, 'tape')
  const report = callback(opts.onProgress)
  const unit = paper.closest('.dp-receipt-unit')
  const slot = unit ? unit.querySelector('.dp-slot') : null
  const clear = (): void => {
    setClip(paper.style, '')
    paper.style.transform = ''
    if (slot) slot.classList.remove('is-printing')
  }
  clear()
  if (!paper.children.length && (paper.textContent ?? '').trim()) splitText(paper)
  const lines = Array.from(paper.children) as HTMLElement[]
  const cum: number[] = []
  let acc = 0
  let counted = 0
  lines.forEach((ln, i) => {
    const c = lineCount(ln)
    if (c > 0) {
      acc += c + (counted ? 1 : 0)
      counted++
    }
    cum[i] = acc
  })
  const total = acc
  if (getComputedStyle(paper).position === 'static') paper.style.position = 'relative'
  const H = paper.offsetHeight
  if (reduced() || !H || !lines.length) {
    report(total, lines.length)
    done(j)
    return Promise.resolve(true)
  }
  j.cleanup.push(clear)
  const top0 = lines[0]!.offsetTop
  const bottoms = lines.map((ln) => ln.offsetTop + ln.offsetHeight)
  const per = opts.lineDuration != null ? Math.max(0, +opts.lineDuration) : 0.12
  const show = (k: number): void => {
    const visible = k >= lines.length ? H : k === 0 ? top0 : bottoms[k - 1]!
    const hide = Math.max(0, H - visible)
    const clip = 'inset(0 0 ' + hide.toFixed(1) + 'px 0)'
    setClip(paper.style, clip)
    paper.style.transform = hide ? 'translateY(' + hide.toFixed(1) + 'px)' : ''
    report(k ? cum[Math.min(k, lines.length) - 1]! : 0, k)
  }
  show(0)
  if (slot) slot.classList.add('is-printing')
  let k = 0
  const next = (ok: boolean): Promise<boolean> | boolean => {
    if (!ok) return false
    k++
    show(k)
    accent(lines[k - 1], [{ opacity: 0.35 }, { opacity: 1 }], { duration: Math.max(60, per * 900), easing: 'steps(2, end)' })
    if (k >= lines.length) {
      clear()
      report(total, lines.length)
      done(j)
      return true
    }
    return wait(j, per).then(next)
  }
  return wait(j, +(opts.delay ?? 0) || 0).then(next)
}
