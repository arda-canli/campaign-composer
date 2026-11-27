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

export interface SlipOptions {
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

function slipRow(step: SlipStep): HTMLElement {
  const li = mk('li', 'dp-slip__row')
  li.setAttribute('data-state', step.state || 'done')
  if (step.ms != null) li.setAttribute('data-ms', String(step.ms))
  const hole = mk('span', 'dp-slip__hole')
  hole.setAttribute('aria-hidden', 'true')
  const body = mk('span', 'dp-slip__body')
  if (step.tool) body.appendChild(mk('code', 'dp-slip__tool', step.tool))
  body.appendChild(mk('span', 'dp-slip__label', step.label || step.tool || ''))
  const time = mk('span', 'dp-slip__time', step.ms != null ? fmtMs(+step.ms) : '')
  const stamp = mk('span', 'dp-slip__stamp', step.stamp || (step.state === 'error' ? 'failed' : 'done'))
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
    steps.forEach((s) => list.appendChild(slipRow(s)))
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
