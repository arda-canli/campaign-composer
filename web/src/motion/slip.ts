import { accent, callback, clamp, mk } from './dom'
import { claim, done, tween, wait } from './job'
import { reduced } from './reduced'

export interface SlipStep {
  tool: string
  label: string
  /**
   * The real duration, shown as the row's time. Optional: a tool call whose duration is not
   * known (yet) plays for the slip's minimum (`min`) and shows no time.
   */
  ms?: number
  stamp?: string
  state?: 'done' | 'error'
}

export type SlipPhase = 'start' | 'done'

/** The words the slip writes itself. The default is English; a screen passes its own. */
export interface SlipLabels {
  /** The stamp of a finished row. */
  done: string
  /** The stamp of a failed row. */
  failed: string
  /** What a screen reader hears after a row that has not started. */
  waiting: string
  running: string
}

export const SLIP_LABELS: SlipLabels = { done: 'done', failed: 'failed', waiting: 'waiting', running: 'running' }

export interface SlipOptions {
  /** The words the replay's stamps use (default English). */
  labels?: Partial<SlipLabels>
  /** Playback seconds per real second (default 1). */
  timeScale?: number
  /** Shortest step on screen, seconds (default 0.25). */
  min?: number
  /** Longest step on screen, seconds (default 2.4). */
  max?: number
  /** Pause between rows, seconds (default 0.14). */
  gap?: number
  /** Seconds before the first row. */
  delay?: number
  /** Show the final state now. */
  instant?: boolean
  /**
   * (index, 'start' | 'done', step). Under reduced motion or instant, only 'done' fires, for
   * every row, so pages still reach their final state. When replaying rows already in the list
   * (steps = null) the step is just {ms}.
   */
  onStep?: (index: number, phase: SlipPhase, step: Partial<SlipStep>) => void
}

interface Row {
  li: HTMLElement
  /** null when the step has no duration: it plays for `min` and has no time to count up. */
  ms: number | null
  time: HTMLElement | null
  stamp: Element | null
  final: string
  finalTime: string
  step: Partial<SlipStep>
}

function fmtMs(ms: number): string {
  return ms < 1000 ? Math.round(ms) + ' ms' : (ms / 1000).toFixed(1) + ' s'
}

function slipRow(step: SlipStep, words: SlipLabels = SLIP_LABELS): HTMLElement {
  const li = mk('li', 'dp-slip__row')
  li.setAttribute('data-state', step.state || 'done')
  if (step.ms != null) li.setAttribute('data-ms', String(step.ms))
  const hole = mk('span', 'dp-slip__hole')
  hole.setAttribute('aria-hidden', 'true')
  const body = mk('span', 'dp-slip__body')
  if (step.tool) body.appendChild(mk('code', 'dp-slip__tool', step.tool))
  body.appendChild(mk('span', 'dp-slip__label', step.label || step.tool || ''))
  const time = mk('span', 'dp-slip__time', step.ms != null ? fmtMs(+step.ms) : '')
  const stamp = mk('span', 'dp-slip__stamp', step.stamp || (step.state === 'error' ? words.failed : words.done))
  stamp.setAttribute('aria-hidden', 'true')
  li.appendChild(hole)
  li.appendChild(body)
  li.appendChild(time)
  li.appendChild(stamp)
  return li
}

/**
 * Routing slip: Claude's tool calls fill one by one. Each row goes pending -> running (its
 * timer counts up to the step's real duration) -> done (the hole is punched and a small
 * "done" stamp lands in two hard steps). Display times are the real ones; playback time is
 * scaled with timeScale and clamped to [min, max] so a 6.1 s step does not stall a demo.
 * @param list The <ol class="dp-slip__rows">.
 * @param steps Rows to render (replaces the list's content). Pass null to replay the rows
 *   already in the list; they are read from .dp-slip__row with data-ms, and their current time
 *   text is kept.
 */
export function slip(list: HTMLElement | null | undefined, steps: readonly SlipStep[] | null, opts: SlipOptions = {}): Promise<boolean> {
  if (!list || typeof document === 'undefined') return Promise.resolve(false)
  const j = claim(list, 'slip')
  const given = Array.isArray(steps)
  if (given) {
    list.textContent = ''
    steps.forEach((s) => list.appendChild(slipRow(s, { ...SLIP_LABELS, ...opts.labels })))
  }
  const rows = (Array.from(list.children) as HTMLElement[]).filter((c) => c.classList.contains('dp-slip__row'))
  const model: Row[] = rows.map((li, i) => {
    const s: Partial<SlipStep> = given ? steps[i]! : {}
    const time = li.querySelector<HTMLElement>('.dp-slip__time')
    const dataMs = li.getAttribute('data-ms')
    const ms = s.ms != null ? +s.ms : dataMs ? +dataMs : null
    const finalState = s.state || (given ? 'done' : li.getAttribute('data-final') || li.getAttribute('data-state') || 'done')
    if (!given && !li.hasAttribute('data-final')) li.setAttribute('data-final', finalState)
    const finalTime = given ? (ms != null ? fmtMs(ms) : '') : li.getAttribute('data-time') || (time ? time.textContent : '') || ''
    if (!given && time && !li.hasAttribute('data-time')) li.setAttribute('data-time', finalTime)
    return { li, ms, time, stamp: li.querySelector('.dp-slip__stamp'), final: finalState, finalTime, step: given ? s : ms == null ? {} : { ms } }
  })
  const onStep = callback(opts.onStep)
  const settle = (m: Row): void => {
    m.li.setAttribute('data-state', m.final)
    if (m.time) m.time.textContent = m.finalTime
  }
  j.cleanup.push(() => {
    model.forEach(settle)
    list.removeAttribute('aria-busy')
  })
  if (reduced() || opts.instant) {
    model.forEach((m, i) => {
      settle(m)
      onStep(i, 'done', m.step)
    })
    done(j)
    return Promise.resolve(true)
  }
  model.forEach((m) => {
    m.li.setAttribute('data-state', 'pending')
    if (m.time) m.time.textContent = ''
  })
  list.setAttribute('aria-busy', 'true')
  const scale = opts.timeScale != null ? +opts.timeScale : 1
  const lo = opts.min != null ? +opts.min : 0.25
  const hi = opts.max != null ? +opts.max : 2.4
  const gap = opts.gap != null ? +opts.gap : 0.14
  let i = 0
  const next = (ok: boolean): Promise<boolean> | boolean => {
    if (!ok) return false
    if (i >= model.length) {
      list.removeAttribute('aria-busy')
      done(j)
      return true
    }
    const m = model[i]!
    const idx = i
    m.li.setAttribute('data-state', 'running')
    onStep(idx, 'start', m.step)
    const ms = m.ms
    return tween(j, ms == null ? lo : clamp((ms / 1000) * scale, lo, hi), (p) => {
      if (m.time && ms != null) m.time.textContent = fmtMs(ms * p)
    }).then((ok2) => {
      if (!ok2) return false
      settle(m)
      accent(m.stamp, [{ scale: '1.7', opacity: 0 }, { scale: '1', opacity: 0.9 }], { duration: 140, easing: 'steps(2, end)' })
      onStep(idx, 'done', m.step)
      i++
      return wait(j, gap).then(next)
    })
  }
  return wait(j, +(opts.delay ?? 0) || 0).then(next)
}

// ---------------------------------------------------------------------------------------------
// Follow mode (FE2c). The replay above plays a script on its own clock. This one plays nothing:
// the rows are the server's `step` events, and a row changes the moment its state is given a
// new value, never before. It has no timers and waits for no frame, so it cannot run ahead of
// the stream; it only draws what it is told, with the replay's own motion on each change.
// ---------------------------------------------------------------------------------------------

export type SlipRowState = 'pending' | 'running' | 'done' | 'error'

export interface SlipRow {
  /** Identity of the row across updates (a tool call's turn and index). */
  key: string
  tool: string
  /** The event's summary: ours, built from the tool's input. */
  label: string
  state: SlipRowState
  /** The real duration from the step's done or error event; shown once the row has settled. */
  ms?: number
  /** The stamp's word; default "done", or "failed" for an error. */
  stamp?: string
}

export interface SlipFollower {
  /**
   * Brings the list to `rows`. A row is matched by key and position: a changed state is drawn in
   * place, a new row is appended, and rows from the first mismatch on are dropped (a new run).
   * `instant` draws without motion, for rows that were already there (a reopened screen).
   */
  sync(rows: readonly SlipRow[], opts?: { instant?: boolean }): void
  /** Changes the words and repaints the rows that are there; later rows use them too. */
  setLabels(labels: Partial<SlipLabels>): void
  /** Stops drawing: a late sync does nothing. The rows stay as they are. */
  destroy(): void
}

// What a screen reader hears after the label: the hole and the stamp are drawings.
const stateWords = (w: SlipLabels): Record<SlipRowState, string> => ({ pending: ', ' + w.waiting, running: ', ' + w.running, done: ', ' + w.done, error: ', ' + w.failed })

const settledState = (state: SlipRowState): boolean => state === 'done' || state === 'error'

function setText(el: Element | null, text: string): void {
  if (el && el.textContent !== text) el.textContent = text
}

function setAttr(el: Element, name: string, value: string | null): void {
  if (value === null) {
    if (el.hasAttribute(name)) el.removeAttribute(name)
  } else if (el.getAttribute(name) !== value) el.setAttribute(name, value)
}

function paintRow(li: HTMLElement, row: SlipRow, words: SlipLabels): void {
  const settled = settledState(row.state)
  setAttr(li, 'data-state', row.state)
  setAttr(li, 'data-ms', settled && row.ms != null ? String(row.ms) : null)
  setText(li.querySelector('.dp-slip__label'), row.label || row.tool)
  setText(li.querySelector('.dp-slip__time'), settled && row.ms != null ? fmtMs(row.ms) : '')
  setText(li.querySelector('.dp-slip__stamp'), row.stamp || (row.state === 'error' ? words.failed : words.done))
  setText(li.querySelector('.dp-slip__body > .dp-sr'), stateWords(words)[row.state])
}

/**
 * Routing slip fed by real events. The rows use the replay's markup, so system.css styles both
 * the same. Motion, when it is wanted at all: a new row flicks in on hard steps, and a row that
 * settles (done or error) stamps in, exactly as the replay's stamp does. Reduced motion changes
 * the states and draws nothing else.
 * @param list The <ol class="dp-slip__rows">.
 */
export function slipFollow(list: HTMLElement | null | undefined, opts: { labels?: Partial<SlipLabels> } = {}): SlipFollower {
  if (!list || typeof document === 'undefined') return { sync() {}, setLabels() {}, destroy() {} }
  let words: SlipLabels = { ...SLIP_LABELS, ...opts.labels }
  const rows: Array<{ key: string; li: HTMLElement; row: SlipRow }> = []
  let destroyed = false
  const stampIn = (li: HTMLElement): void => {
    accent(li.querySelector('.dp-slip__stamp'), [{ scale: '1.7', opacity: 0 }, { scale: '1', opacity: 0.9 }], { duration: 140, easing: 'steps(2, end)' })
  }
  return {
    sync(next, opts = {}) {
      if (destroyed) return
      const animate = !opts.instant
      let keep = 0
      while (keep < rows.length && keep < next.length && rows[keep]!.key === next[keep]!.key) keep++
      for (const gone of rows.splice(keep)) gone.li.remove()
      for (let i = 0; i < keep; i++) {
        const held = rows[i]!
        const row = next[i]!
        const was = held.row.state
        paintRow(held.li, row, words)
        held.row = { ...row }
        if (animate && row.state !== was && settledState(row.state)) stampIn(held.li)
      }
      for (let i = keep; i < next.length; i++) {
        const row = next[i]!
        const li = slipRow({ tool: row.tool, label: row.label, state: 'done' }, words)
        li.querySelector('.dp-slip__body')?.appendChild(mk('span', 'dp-sr'))
        paintRow(li, row, words)
        list.appendChild(li)
        // A copy: a store changes its rows in place, and the next sync must still see what this one drew.
        rows.push({ key: row.key, li, row: { ...row } })
        if (animate) {
          accent(li, [{ opacity: 0, transform: 'translateY(-6px)' }, { opacity: 1, transform: 'none' }], { duration: 240, easing: 'steps(3, end)' })
          if (settledState(row.state)) stampIn(li)
        }
      }
      if (next.some((r) => !settledState(r.state))) setAttr(list, 'aria-busy', 'true')
      else setAttr(list, 'aria-busy', null)
    },
    setLabels(next) {
      words = { ...SLIP_LABELS, ...next }
      if (destroyed) return
      for (const r of rows) paintRow(r.li, r.row, words)
    },
    destroy() {
      destroyed = true
    },
  }
}
