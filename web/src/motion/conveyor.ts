import { accent, callback, mk } from './dom'
import { ease } from './ease'
import { format, pad } from './format'
import { cancelFrame, frame } from './job'
import { reduced } from './reduced'

export type ConveyorChannel = 'sms' | 'email'
export type ConveyorEventName = 'start' | 'pause' | 'resume' | 'done'
export type ConveyorState = 'idle' | 'running' | 'stopped' | 'done' | 'destroyed'

export interface ConveyorTickInfo {
  /** Seconds since the start of the run (the end state reports the full duration). */
  t: number
  paused: boolean
  total: number
}

export interface ConveyorEventInfo {
  t: number
  sent: number
}

export interface RetryTicket {
  seq: number
  /** Default "503 ↻ retry". */
  label?: string
}

export interface TicketInfo {
  seq: number
  index: number
  id: string
  channel: ConveyorChannel
  retry: boolean
  held: boolean
  el: HTMLButtonElement
}

export interface ConveyorOptions {
  /** Messages on this channel (e.g. 1102). */
  total: number
  /** Messages per second (S1; default 100). */
  ratePerSec?: number
  /** Seconds after start when a 429 pauses the channel; omit for no jam. */
  pauseAt?: number | null
  /** Seconds the channel waits (Retry-After; default 1). */
  pauseFor?: number
  /** Ticket numbers drawn as retries (alarm tint), optionally with their label. */
  retryTickets?: ReadonlyArray<number | RetryTicket>
  /** Called whenever the sent count changes. */
  onTick?: (sent: number, info: ConveyorTickInfo) => void
  onEvent?: (name: ConveyorEventName, info: ConveyorEventInfo) => void
  /** Messages per drawn ticket (default ratePerSec / 8: 8 tickets a second at 100/s). */
  perTicket?: number
  /** Pixels between tickets (default 92). */
  pitch?: number
  /** Playback rate (default 1 = real time). */
  speed?: number
  /** Default: data-channel on the .dp-conveyor, else 'sms'. */
  channel?: ConveyorChannel
  /** What the track shows before run(): the finished run (default), or nothing. */
  initial?: 'final' | 'empty'
  /** Default "PAUSED · Retry-After <pauseFor>s". */
  jamText?: string
  /** Default "RESUMED". */
  resumeText?: string
}

export interface ConveyorController {
  /** Start from zero in real time. Resolves true when all are sent, false if stopped. */
  run(): Promise<boolean>
  /** Halt where it is; disconnects observers; the pending run() resolves false. */
  stop(): ConveyorController
  /** Jump to the end state (all sent) and fire onTick(total) and 'done' if it was running. */
  finish(): ConveyorController
  /** Make tickets clickable (focusable buttons) and call handler(info, event) on click. */
  onTicketClick(handler: (info: TicketInfo, event: Event) => void): ConveyorController
  /** Stop and remove the belt and listeners. */
  destroy(): void
  state(): ConveyorState
  sent(): number
}

export interface ConveyorTimeline {
  /** Seconds of sending, without any jam: total / rate. */
  sendSecs: number
  hasJam: boolean
  /** Seconds the whole run takes: the send time plus the jam. */
  duration: number
  /** Messages sent by time t: the count stands still through the jam and resumes where it stopped. */
  sentAt(t: number): number
  pausedAt(t: number): boolean
}

/** The clock of a run: how many are sent at a given second, and whether the channel is jammed. */
export function conveyorTimeline(args: { total: number; rate: number; pauseAt: number | null; pauseFor: number }): ConveyorTimeline {
  const { total, rate, pauseAt, pauseFor } = args
  const sendSecs = total / rate
  const hasJam = pauseAt != null && pauseFor > 0 && pauseAt < sendSecs
  const duration = sendSecs + (hasJam ? pauseFor : 0)
  const jamAt = pauseAt ?? 0
  const active = (t: number): number => (!hasJam || t < jamAt ? t : t < jamAt + pauseFor ? jamAt : t - pauseFor)
  return {
    sendSecs,
    hasJam,
    duration,
    sentAt: (t) => Math.min(total, rate * Math.max(0, active(t))),
    pausedAt: (t) => hasJam && t >= jamAt && t < jamAt + pauseFor,
  }
}

// A ticket is a recycled <button>; the numbers beside it say which message it shows now.
interface Ticket {
  el: HTMLButtonElement
  id: HTMLElement
  tag: HTMLElement
  seq: number
  held: boolean
  index: number
  keep: boolean
}

/**
 * Real-time ticket conveyor for one channel. Each ticket is a sample send that feeds out of
 * the slot past the rate gate. The belt indexes mechanically (moves for 55% of each beat,
 * dwells for the rest). At pauseAt the channel jams: the belt stops, the gate turns red, a
 * "PAUSED · Retry-After 1s" tag slams onto the track and the track shakes; after pauseFor it
 * resumes where it stopped. Tickets are a fixed pool of recycled <button> nodes (about
 * track width / pitch + 3, never more than 64), so the DOM never grows. Observers run only
 * while running.
 *
 * Markup: a .dp-conveyor with .dp-conveyor__slot, the track (this element) and a meter.
 * It sets data-paused on the .dp-conveyor during the jam. Under reduced motion run() finishes at once.
 * @param track The .dp-conveyor__track.
 */
export function conveyor(track: HTMLElement, opts: ConveyorOptions): ConveyorController {
  const total = Math.max(0, Math.floor(Number(opts.total) || 0))
  const rate = Number(opts.ratePerSec) > 0 ? Number(opts.ratePerSec) : 100
  const per = Number(opts.perTicket) > 0 ? Number(opts.perTicket) : rate / 8
  const pitch = Number(opts.pitch) > 0 ? Number(opts.pitch) : 92
  const speed = Number(opts.speed) > 0 ? Number(opts.speed) : 1
  const pauseAt = opts.pauseAt == null ? null : Math.max(0, +opts.pauseAt)
  const pauseFor = opts.pauseFor == null ? 1 : Math.max(0, +opts.pauseFor)
  const box = track.closest<HTMLElement>('.dp-conveyor') || track
  const channel = (opts.channel || box.getAttribute('data-channel') || 'sms') as ConveyorChannel
  const onTick = callback(opts.onTick)
  const onEvent = callback(opts.onEvent)
  const jamText = opts.jamText || 'PAUSED · Retry-After ' + pauseFor + 's'
  const resumeText = opts.resumeText || 'RESUMED'
  const retries = new Map<number, string>()
  for (const r of opts.retryTickets ?? []) {
    if (typeof r === 'number') retries.set(r, '503 ↻ retry')
    else if (r && r.seq != null) retries.set(r.seq, r.label || '503 ↻ retry')
  }
  const maxSeq = Math.ceil(total / per)
  const { hasJam, duration, sentAt, pausedAt } = conveyorTimeline({ total, rate, pauseAt, pauseFor })
  const jamStart = pauseAt ?? 0
  const position = (sentF: number): number => {
    const b = sentF / per
    const f = Math.floor(b)
    const u = (b - f) / 0.55
    return f + (u >= 1 ? 1 : ease.quad(u))
  }

  track.classList.add('dp-conveyor__track')
  track.querySelector('.dp-conveyor__belt')?.remove()
  const belt = mk('div', 'dp-conveyor__belt')
  belt.setAttribute('aria-hidden', 'true')
  track.appendChild(belt)
  if (!track.querySelector('.dp-conveyor__gate')) {
    const gate = mk('span', 'dp-conveyor__gate')
    gate.setAttribute('aria-hidden', 'true')
    gate.appendChild(mk('span', null, format(rate) + '/s'))
    track.appendChild(gate)
  }
  let jam = track.querySelector<HTMLElement>('.dp-conveyor__jam')
  if (!jam) {
    jam = mk('p', 'dp-conveyor__jam')
    jam.setAttribute('role', 'status')
    track.appendChild(jam)
  }
  const jamEl = jam
  jamEl.hidden = true

  let pool: Ticket[] = []
  const byEl = new Map<HTMLElement, Ticket>()
  let width = 0
  let handlers: Array<(info: TicketInfo, event: Event) => void> = []
  let state: ConveyorState = 'idle'
  let raf = 0
  let t0: number | null = null
  let t = 0
  let lastSent = -1
  let lastPaused = false
  let visible = true
  let io: IntersectionObserver | null = null
  let ro: ResizeObserver | null = null
  let resolveRun: ((ok: boolean) => void) | null = null

  const measure = (): void => {
    width = track.clientWidth || width || 600
  }
  const ensurePool = (): void => {
    const need = Math.min(64, Math.ceil(width / pitch) + 3)
    while (pool.length < need) {
      const el = mk('button', 'dp-ticket dp-ticket--' + channel)
      el.type = 'button'
      el.tabIndex = handlers.length ? 0 : -1
      const id = mk('b')
      const tag = mk('i')
      el.appendChild(id)
      el.appendChild(tag)
      el.style.visibility = 'hidden'
      belt.appendChild(el)
      const ticket: Ticket = { el, id, tag, seq: -1, held: false, index: 0, keep: false }
      pool.push(ticket)
      byEl.set(el, ticket)
    }
  }
  const label = (node: Ticket, s: number, held: boolean): void => {
    const idx = Math.min(total, Math.max(1, Math.round(s * per)))
    const id = '#' + pad(idx, 4)
    node.seq = s
    node.held = held
    node.index = idx
    node.id.textContent = id
    node.tag.textContent = held ? '429 · hold' : retries.get(s) || channel
    node.el.className = 'dp-ticket dp-ticket--' + channel + (retries.has(s) ? ' dp-ticket--retry' : '') + (held ? ' dp-ticket--held' : '')
    node.el.setAttribute('aria-label', 'Message ' + id + ', ' + channel + (retries.has(s) ? ', retried' : '') + (handlers.length ? '. Open in the inspector' : ''))
  }
  const paint = (P: number, paused: boolean): void => {
    ensurePool()
    const N = pool.length
    const top = Math.floor(P)
    for (const node of pool) node.keep = false
    for (let j = -1; j < N - 1; j++) {
      const s = top - j
      if (s < 1 || s > maxSeq) continue
      const x = (P - s) * pitch
      if (x > width || x <= -pitch) continue
      const node = pool[((s % N) + N) % N]!
      const held = paused && j === -1
      node.keep = true
      if (node.seq !== s || node.held !== held) label(node, s, held)
      node.el.style.transform = 'translate3d(' + x.toFixed(1) + 'px,0,0)'
      if (node.el.style.visibility) node.el.style.visibility = ''
    }
    for (const node of pool) if (!node.keep && node.el.style.visibility !== 'hidden') node.el.style.visibility = 'hidden'
  }
  const render = (time: number, final: boolean): void => {
    const sentF = final ? total : sentAt(time)
    const paused = !final && pausedAt(time)
    if (visible) paint(final ? maxSeq : position(sentF), paused)
    const sent = final ? total : Math.floor(sentF)
    if (sent !== lastSent) {
      lastSent = sent
      onTick(sent, { t: time, paused, total })
    }
    if (paused !== lastPaused) {
      lastPaused = paused
      if (paused) {
        box.setAttribute('data-paused', '')
        jamEl.textContent = jamText
        jamEl.classList.remove('is-resumed')
        jamEl.hidden = false
        accent(jamEl, [{ scale: '1.7', rotate: '-9deg' }, { scale: '1', rotate: '0deg' }], { duration: 160, easing: 'cubic-bezier(.34, 1.56, .64, 1)' })
        accent(track, [{ translate: '0 0' }, { translate: '5px 0' }, { translate: '-4px 0' }, { translate: '2px 0' }, { translate: '0 0' }], { duration: 200, easing: 'steps(4, end)' })
        onEvent('pause', { t: time, sent })
      } else {
        box.removeAttribute('data-paused')
        if (!final) onEvent('resume', { t: time, sent })
      }
    }
    if (!paused) {
      const resumed = !final && hasJam && time >= jamStart + pauseFor && time < jamStart + pauseFor + 0.7
      if (resumed) {
        if (jamEl.hidden || !jamEl.classList.contains('is-resumed')) {
          jamEl.textContent = resumeText
          jamEl.classList.add('is-resumed')
          jamEl.hidden = false
        }
      } else if (!jamEl.hidden) jamEl.hidden = true
    }
  }
  const connect = (): void => {
    if (typeof IntersectionObserver !== 'undefined' && !io) {
      io = new IntersectionObserver((entries) => {
        visible = entries[entries.length - 1]!.isIntersecting
      })
      io.observe(track)
    }
    if (typeof ResizeObserver !== 'undefined' && !ro) {
      ro = new ResizeObserver(() => measure())
      ro.observe(track)
    }
  }
  const disconnect = (): void => {
    if (io) {
      io.disconnect()
      io = null
    }
    if (ro) {
      ro.disconnect()
      ro = null
    }
    visible = true
  }
  const settle = (ok: boolean): void => {
    if (resolveRun) {
      const r = resolveRun
      resolveRun = null
      r(ok)
    }
  }
  const loop = (ts: number): void => {
    raf = 0
    if (state !== 'running') return
    if (t0 === null) t0 = ts
    t = ((ts - t0) / 1000) * speed
    if (t >= duration) {
      complete()
      return
    }
    render(t, false)
    raf = frame(loop)
  }
  function complete(): void {
    if (raf) {
      cancelFrame(raf)
      raf = 0
    }
    const wasRunning = state === 'running'
    state = 'done'
    disconnect()
    measure()
    render(duration, true)
    if (wasRunning) onEvent('done', { t: duration, sent: total })
    settle(true)
  }
  const onClick = (e: Event): void => {
    const b = (e.target as Element | null)?.closest?.('.dp-ticket') as HTMLElement | null | undefined
    const ticket = b ? byEl.get(b) : undefined
    if (!b || !ticket || !belt.contains(b) || !(ticket.seq > 0)) return
    const info: TicketInfo = {
      seq: ticket.seq,
      index: ticket.index,
      id: '#' + pad(ticket.index, 4),
      channel,
      retry: retries.has(ticket.seq),
      held: !!ticket.held,
      el: ticket.el,
    }
    handlers.forEach((h) => h(info, e))
  }
  belt.addEventListener('click', onClick)

  const ctl: ConveyorController = {
    run() {
      // Deliberately different from the source: a screen that was unmounted can still get a late
      // live event, and a dead belt must not call its owner's callbacks.
      if (state === 'destroyed') return Promise.resolve(false)
      ctl.stop()
      if (reduced()) {
        state = 'running'
        complete()
        return Promise.resolve(true)
      }
      state = 'running'
      t = 0
      t0 = null
      lastSent = -1
      lastPaused = false
      box.removeAttribute('data-paused')
      jamEl.hidden = true
      measure()
      connect()
      render(0, false)
      onEvent('start', { t: 0, sent: 0 })
      return new Promise<boolean>((resolve) => {
        resolveRun = resolve
        raf = frame(loop)
      })
    },
    stop() {
      if (raf) {
        cancelFrame(raf)
        raf = 0
      }
      if (state === 'running') state = 'stopped'
      disconnect()
      settle(false)
      return ctl
    },
    finish() {
      if (state === 'destroyed') return ctl
      complete()
      return ctl
    },
    onTicketClick(handler) {
      if (typeof handler === 'function') handlers.push(handler)
      belt.removeAttribute('aria-hidden')
      belt.setAttribute('role', 'group')
      belt.setAttribute('aria-label', channel + ' sends, newest on the left')
      for (const b of pool) {
        b.el.tabIndex = 0
        if (b.seq > 0) label(b, b.seq, b.held)
      }
      return ctl
    },
    destroy() {
      ctl.stop()
      belt.removeEventListener('click', onClick)
      belt.remove()
      pool = []
      byEl.clear()
      handlers = []
      state = 'destroyed'
    },
    state: () => state,
    sent: () => Math.max(0, lastSent),
  }

  measure()
  if (opts.initial === 'empty') render(0, false)
  else render(duration, true)
  return ctl
}
