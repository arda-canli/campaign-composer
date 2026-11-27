import { accent, callback, mk, nfc } from './dom'
import { cancelFrame, claim, done, frame, now, wait } from './job'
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

// ---------------------------------------------------------------------------------------------
// Stream mode (FE2c). The replay above prints a finished paper line by line on its own clock.
// This prints text that is still being written: the server sends the whole value so far, again
// and again, and the tape shows a growing prefix of it. It is never ahead of what the server
// said (the printed text is always a prefix of the latest text), and never more than `maxLag`
// behind it.
// ---------------------------------------------------------------------------------------------

export interface TapeStreamOptions {
  /** Characters a second at the tape's own pace (default 160: the mock's lines are ~25 characters per 0.15 s). */
  pace?: number
  /** The longest a character may wait between arriving and being printed, in ms (default 1500). */
  maxLag?: number
  /** After `final`, how long the rest of the print may take, in ms (default 300). */
  finishWithin?: number
  /** What is on the tape, each time it changes. `printing` is true while characters are still waiting. */
  onShown: (shown: string, info: { printing: boolean }) => void
  /** A repair restarted the field: the paper is torn off. Gets the text that was on it. Not called under reduced motion. */
  onTear?: (torn: string) => void
  /** The final text is completely printed. */
  onDone?: () => void
}

export interface TapeStream {
  /**
   * The whole value so far. A text that extends the last one is printed from where the tape is;
   * any other text (a repair, or a shorter one) tears the tape off and prints from the start.
   * `final` says the field is complete. `instant` shows it at once, for text that was already there.
   */
  update(text: string, final?: boolean, opts?: { instant?: boolean }): void
  /** What is on the tape now. */
  shown(): string
  /** Stops printing: nothing is shown, torn or finished afterwards. */
  destroy(): void
}

/**
 * Prints streamed text at `pace` characters a second, faster when it would otherwise fall more
 * than `maxLag` behind. Each arrival sets a deadline (`maxLag` after it) for every character it
 * brought; the speed is the pace, or whatever the tightest deadline needs, so a backlog is
 * worked off at a steady speed that reaches the deadline instead of jumping to it. A frame that
 * comes late (a hidden tab) shows whatever is overdue. Idle (no frame requested) once caught up.
 */
export function tapeStream(opts: TapeStreamOptions): TapeStream {
  const pace = Number(opts.pace) > 0 ? Number(opts.pace) : 160
  const maxLag = Number(opts.maxLag) > 0 ? Number(opts.maxLag) : 1500
  const finishWithin = opts.finishWithin != null ? Math.max(0, +opts.finishWithin) : 300
  const onShown = callback(opts.onShown)
  const onTear = callback(opts.onTear)
  const onDone = callback(opts.onDone)

  let text = ''
  // Code points, so an emoji is never printed in halves.
  let chars: string[] = []
  // Characters printed: fractional between frames, the tape shows its floor.
  let pos = 0
  let shownN = 0
  let isFinal = false
  let doneSaid = false
  let deadlines: Array<{ by: number; len: number }> = []
  let raf = 0
  let last = 0
  let destroyed = false

  const shownText = (): string => chars.slice(0, shownN).join('')
  const show = (n: number): void => {
    if (n === shownN) return
    shownN = n
    onShown(shownText(), { printing: shownN < chars.length })
  }
  const showAll = (): void => {
    pos = chars.length
    deadlines = []
    show(chars.length)
  }
  const finishIfDone = (): void => {
    if (isFinal && !doneSaid && shownN >= chars.length) {
      doneSaid = true
      onDone()
    }
  }
  const step = (ts: number): void => {
    raf = 0
    if (destroyed) return
    if (reduced()) {
      showAll()
      finishIfDone()
      return
    }
    const dt = Math.max(0, ts - last)
    last = ts
    let need = 0
    let overdue = 0
    for (const g of deadlines) {
      if (g.len <= pos) continue
      const left = g.by - ts
      if (left <= 0) overdue = Math.max(overdue, g.len)
      else need = Math.max(need, ((g.len - pos) * 1000) / left)
    }
    pos = Math.min(chars.length, Math.max(pos + (Math.max(pace, need) * dt) / 1000, overdue))
    deadlines = deadlines.filter((g) => g.len > pos)
    show(Math.floor(pos))
    finishIfDone()
    if (shownN < chars.length) raf = frame(step)
  }
  const kick = (): void => {
    if (raf || destroyed || shownN >= chars.length) return
    last = now()
    raf = frame(step)
  }

  return {
    update(next, final = false, o = {}) {
      if (destroyed) return
      const t = now()
      const instant = reduced() || !!o.instant
      const changed = next !== text
      if (changed) {
        if (!next.startsWith(text)) {
          const printed = shownN
          if (printed > 0 && !instant) onTear(shownText())
          pos = 0
          shownN = 0
          deadlines = []
          text = next
          chars = Array.from(next)
          if (printed > 0) onShown('', { printing: chars.length > 0 })
        } else {
          text = next
          chars = Array.from(next)
        }
        doneSaid = false
        if (chars.length > pos) deadlines.push({ by: t + maxLag, len: chars.length })
      }
      if (final && (changed || !isFinal)) deadlines.push({ by: t + finishWithin, len: chars.length })
      isFinal = final
      if (instant) showAll()
      kick()
      finishIfDone()
    },
    shown: shownText,
    destroy() {
      destroyed = true
      if (raf) cancelFrame(raf)
      raf = 0
    },
  }
}

/**
 * A torn-off strip of paper falls away and fades, in hard steps like everything the machine does,
 * and resolves true when it is gone, so the owner can remove it. Taking the slot 'tear' on the
 * element cancels it (false). Under reduced motion it is gone at once.
 * @param el The strip.
 */
export function tearOff(el: HTMLElement | null | undefined): Promise<boolean> {
  if (!el || typeof document === 'undefined') return Promise.resolve(false)
  const j = claim(el, 'tear')
  if (reduced()) return Promise.resolve(done(j))
  accent(el, [{ opacity: 1, transform: 'none' }, { opacity: 0, transform: 'translateY(18px) rotate(3deg)' }], { duration: 360, easing: 'steps(4, end)', fill: 'forwards' })
  return wait(j, 0.36).then((ok) => {
    if (ok) done(j)
    return ok
  })
}
