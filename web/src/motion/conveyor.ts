import { accent, callback, mk } from './dom'
import { ease } from './ease'
import { format, pad } from './format'
import { cancelFrame, frame, now } from './job'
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

/** The words the conveyor writes itself. The default is English; a screen passes its own. */
export interface ConveyorLabels {
  /** A channel's name inside a sentence (default: the channel id). */
  channel: (channel: ConveyorChannel) => string
  /** One ticket's accessible name; `id` is "#0042". */
  message: (id: string) => string
  /** A ticket that stands for several messages; both ends are "#0042". */
  messages: (from: string, to: string) => string
  held: string
  sending: string
  retried: string
  /** Appended when tickets are clickable. */
  openInspector: string
  /** The belt's accessible name. */
  belt: (channel: string) => string
  /** A held ticket's tag. */
  holdTag: string
  /** A retried ticket's tag in the replay. */
  retryTag: string
  /** The jam's tag in the follower, without the wait. */
  paused: string
  /** The replay's jam tag, with the wait in seconds. */
  pausedFor: (seconds: number) => string
  resumed: string
}

export const CONVEYOR_LABELS: ConveyorLabels = {
  channel: (c) => c,
  message: (id) => 'Message ' + id,
  messages: (from, to) => 'Messages ' + from + ' to ' + to,
  held: 'held',
  sending: 'sending',
  retried: 'retried',
  openInspector: 'Open in the inspector',
  belt: (c) => c + ' sends, newest on the left',
  holdTag: '429 · hold',
  retryTag: '503 ↻ retry',
  paused: 'PAUSED · Retry-After',
  pausedFor: (s) => 'PAUSED · Retry-After ' + s + 's',
  resumed: 'RESUMED',
}

const withLabels = (l: Partial<ConveyorLabels> | undefined): ConveyorLabels => ({ ...CONVEYOR_LABELS, ...l })

export interface ConveyorOptions {
  /** The words it writes (default English). */
  labels?: Partial<ConveyorLabels>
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
  /** Changes the words and relabels what is on the belt. */
  setLabels(labels: Partial<ConveyorLabels>): void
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
  let words = withLabels(opts.labels)
  const jamText = (): string => opts.jamText || words.pausedFor(pauseFor)
  const resumeText = (): string => opts.resumeText || words.resumed
  const retries = new Map<number, string | undefined>()
  for (const r of opts.retryTickets ?? []) {
    if (typeof r === 'number') retries.set(r, undefined)
    else if (r && r.seq != null) retries.set(r.seq, r.label)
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
    node.tag.textContent = held ? words.holdTag : retries.has(s) ? retries.get(s) || words.retryTag : words.channel(channel)
    node.el.className = 'dp-ticket dp-ticket--' + channel + (retries.has(s) ? ' dp-ticket--retry' : '') + (held ? ' dp-ticket--held' : '')
    node.el.setAttribute('aria-label', words.message(id) + ', ' + words.channel(channel) + (retries.has(s) ? ', ' + words.retried : '') + (handlers.length ? '. ' + words.openInspector : ''))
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
        jamEl.textContent = jamText()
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
          jamEl.textContent = resumeText()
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
      belt.setAttribute('aria-label', words.belt(words.channel(channel)))
      for (const b of pool) {
        b.el.tabIndex = 0
        if (b.seq > 0) label(b, b.seq, b.held)
      }
      return ctl
    },
    setLabels(next) {
      words = withLabels(next)
      if (belt.getAttribute('role') === 'group') belt.setAttribute('aria-label', words.belt(words.channel(channel)))
      for (const b of pool) if (b.seq > 0) label(b, b.seq, b.held)
      if (!jamEl.hidden) jamEl.textContent = jamEl.classList.contains('is-resumed') ? resumeText() : jamText()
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

// ---------------------------------------------------------------------------------------------
// Follow mode (FE2c). The replay above plays a timeline: how many are sent at second t is a
// function of the clock. This one has no timeline. The numbers are the live snapshots', one
// every 250 ms to 2 s, and the belt only fills the time between them: it moves toward the latest
// real count at the speed the last two snapshots implied, and stops at that count. It never
// shows more than the server has said, at any frame.
// ---------------------------------------------------------------------------------------------

export type FollowEventName = 'pause' | 'resume' | 'done'
/** sent: every message of the ticket is handled; sending: it is still filling; held: filling, and the channel waits out a 429. */
export type FollowTicketState = 'sent' | 'sending' | 'held'

export interface ConveyorFollowState {
  /** Messages on this channel; 0 until the campaign has been materialised. */
  total: number
  /** Handled so far: accepted + delivered + undelivered + failed + skipped, for this channel. */
  sent: number
  /** The channel waits out a 429. */
  paused?: boolean
  /** The jam tag's text (default "PAUSED · Retry-After"). */
  pauseText?: string
  /** The run is over. */
  done?: boolean
}

export interface ConveyorFollowOptions {
  /** The words it writes (default English). */
  labels?: Partial<ConveyorLabels>
  /** Default: data-channel on the .dp-conveyor, else 'sms'. */
  channel?: ConveyorChannel
  /** The paced rate: labels the gate and sizes a ticket (default 100 a second). */
  ratePerSec?: number
  /** Messages per drawn ticket (default ratePerSec / 8). */
  perTicket?: number
  /** Pixels between tickets (default 92). */
  pitch?: number
  /** The longest the belt may take to close a gap to the real count, in ms (default 1500). */
  catchUp?: number
  /** Called when the whole number on the belt changes. */
  onTick?: (shown: number, info: { paused: boolean; total: number }) => void
  onEvent?: (name: FollowEventName, info: { sent: number }) => void
}

export interface FollowTicketInfo {
  seq: number
  /** The messages the ticket stands for: from..to, numbered from 1. A ticket that is still filling ends at what is handled so far. */
  from: number
  to: number
  id: string
  channel: ConveyorChannel
  state: FollowTicketState
  el: HTMLButtonElement
}

export interface ConveyorFollower {
  /**
   * The latest real numbers. `instant` shows them without the belt catching up (what a screen
   * opens with). Nothing is ever shown that is above `sent`.
   */
  update(state: ConveyorFollowState, opts?: { instant?: boolean }): void
  /** Make tickets clickable (focusable buttons) and call handler(info, event) on click. */
  onTicketClick(handler: (info: FollowTicketInfo, event: Event) => void): ConveyorFollower
  /** Changes the words and relabels the belt, its tickets and the jam tag showing now. */
  setLabels(labels: Partial<ConveyorLabels>): void
  /** The count on the belt now: a whole number, never above the latest sent. */
  shown(): number
  state(): 'running' | 'paused' | 'done' | 'destroyed'
  /** Stop and remove the belt and listeners. */
  destroy(): void
}

interface FollowTicket {
  el: HTMLButtonElement
  id: HTMLElement
  tag: HTMLElement
  seq: number
  state: FollowTicketState
  from: number
  to: number
  keep: boolean
}

const wholeCount = (n: unknown): number => Math.max(0, Math.floor(Number(n) || 0))

/**
 * Ticket conveyor for one channel, fed by real counts. The markup, the gate, the tickets (a fixed
 * pool of recycled buttons, never more than 64) and the jam are the replay's, so system.css
 * styles both the same. A ticket stands for `perTicket` messages and slides out of the slot as
 * they are handled; the one that is still filling is numbered by what is handled so far, and
 * every other ticket by its last message, so no number on the belt is above the real count.
 * @param track The .dp-conveyor__track.
 */
export function conveyorFollow(track: HTMLElement, opts: ConveyorFollowOptions = {}): ConveyorFollower {
  const rate = Number(opts.ratePerSec) > 0 ? Number(opts.ratePerSec) : 100
  const per = Number(opts.perTicket) > 0 ? Number(opts.perTicket) : rate / 8
  const pitch = Number(opts.pitch) > 0 ? Number(opts.pitch) : 92
  const catchUp = Number(opts.catchUp) > 0 ? Number(opts.catchUp) : 1500
  const box = track.closest<HTMLElement>('.dp-conveyor') || track
  const channel = (opts.channel || box.getAttribute('data-channel') || 'sms') as ConveyorChannel
  const onTick = callback(opts.onTick)
  const onEvent = callback(opts.onEvent)
  let words = withLabels(opts.labels)
  const resumedFor = 700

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

  let total = 0
  let maxSeq = 0
  let sent = 0
  // Float between frames; the belt reports and numbers its floor.
  let shown = 0
  // Messages a millisecond the belt moves at until the next change of `sent`.
  let speed = 0
  // Messages a millisecond between the last two changes of `sent`.
  let observed = 0
  let lastChange = now()
  let paused = false
  let finished = false
  let destroyed = false
  let jamText: string | undefined
  let resumeUntil = 0
  let lastTick = -1
  let raf = 0
  let last = 0
  let pool: FollowTicket[] = []
  const byEl = new Map<HTMLElement, FollowTicket>()
  let width = 0
  let handlers: Array<(info: FollowTicketInfo, event: Event) => void> = []
  let visible = true
  let io: IntersectionObserver | null = null
  let ro: ResizeObserver | null = null

  // The last message of ticket k. Whole numbers, rounded down, so a ticket never ends above the count.
  const edge = (k: number): number => Math.min(total, Math.floor(k * per))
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
      const ticket: FollowTicket = { el, id, tag, seq: -1, state: 'sent', from: 0, to: 0, keep: false }
      pool.push(ticket)
      byEl.set(el, ticket)
    }
  }
  const describe = (node: FollowTicket): string => {
    const range = node.from === node.to ? words.message('#' + pad(node.to, 4)) : words.messages('#' + pad(node.from, 4), '#' + pad(node.to, 4))
    return range + ', ' + words.channel(channel) + (node.state === 'held' ? ', ' + words.held : node.state === 'sending' ? ', ' + words.sending : '') + (handlers.length ? '. ' + words.openInspector : '')
  }
  const label = (node: FollowTicket, seq: number, whole: number): void => {
    const complete = edge(seq) <= whole
    const state: FollowTicketState = complete ? 'sent' : paused ? 'held' : 'sending'
    const to = complete ? edge(seq) : whole
    const from = Math.min(edge(seq - 1) + 1, to)
    if (node.seq === seq && node.state === state && node.from === from && node.to === to) return
    node.seq = seq
    node.state = state
    node.from = from
    node.to = to
    node.id.textContent = '#' + pad(to, 4)
    node.tag.textContent = state === 'held' ? words.holdTag : words.channel(channel)
    node.el.className = 'dp-ticket dp-ticket--' + channel + (state === 'held' ? ' dp-ticket--held' : '')
    node.el.dataset.seq = String(seq)
    node.el.dataset.from = String(from)
    node.el.dataset.to = String(to)
    node.el.dataset.state = state
    node.el.setAttribute('aria-label', describe(node))
  }
  // Where the belt is, in tickets: the whole ones, and how far the one that is filling has come
  // out of the slot (it moves for 55% of its messages and dwells for the rest, like the replay's).
  const position = (): number => {
    const whole = Math.floor(shown)
    let done = Math.min(maxSeq, Math.floor(shown / per))
    while (done < maxSeq && edge(done + 1) <= whole) done++
    while (done > 0 && edge(done) > whole) done--
    if (done >= maxSeq) return maxSeq
    const start = edge(done)
    const u = (shown - start) / (edge(done + 1) - start) / 0.55
    return done + (u >= 1 ? 1 : ease.quad(u))
  }
  const paintTickets = (): void => {
    ensurePool()
    const P = position()
    const whole = Math.floor(shown)
    const N = pool.length
    const top = Math.floor(P)
    for (const node of pool) node.keep = false
    for (let j = -1; j < N - 1; j++) {
      const s = top - j
      if (s < 1 || s > maxSeq) continue
      const x = (P - s) * pitch
      if (x > width || x <= -pitch) continue
      const node = pool[((s % N) + N) % N]!
      node.keep = true
      label(node, s, whole)
      node.el.style.transform = 'translate3d(' + x.toFixed(1) + 'px,0,0)'
      if (node.el.style.visibility) node.el.style.visibility = ''
    }
    for (const node of pool) if (!node.keep && node.el.style.visibility !== 'hidden') node.el.style.visibility = 'hidden'
  }
  const render = (): void => {
    if (visible) paintTickets()
    const whole = Math.floor(shown)
    if (whole !== lastTick) {
      lastTick = whole
      onTick(whole, { paused, total })
    }
  }
  const enterJam = (animate: boolean): void => {
    box.setAttribute('data-paused', '')
    jamEl.textContent = jamText ?? words.paused
    jamEl.classList.remove('is-resumed')
    jamEl.hidden = false
    resumeUntil = 0
    if (animate) {
      accent(jamEl, [{ scale: '1.7', rotate: '-9deg' }, { scale: '1', rotate: '0deg' }], { duration: 160, easing: 'cubic-bezier(.34, 1.56, .64, 1)' })
      accent(track, [{ translate: '0 0' }, { translate: '5px 0' }, { translate: '-4px 0' }, { translate: '2px 0' }, { translate: '0 0' }], { duration: 200, easing: 'steps(4, end)' })
    }
    onEvent('pause', { sent: Math.floor(shown) })
  }
  const clearJam = (): void => {
    box.removeAttribute('data-paused')
    jamEl.hidden = true
    resumeUntil = 0
  }
  const leaveJam = (): void => {
    box.removeAttribute('data-paused')
    jamEl.textContent = words.resumed
    jamEl.classList.add('is-resumed')
    jamEl.hidden = false
    resumeUntil = now() + resumedFor
    onEvent('resume', { sent: Math.floor(shown) })
  }
  const wantsFrame = (): boolean => !destroyed && ((!paused && !finished && shown < sent) || resumeUntil > 0)
  const step = (ts: number): void => {
    raf = 0
    if (destroyed) return
    const dt = Math.max(0, ts - last)
    last = ts
    if (!paused && !finished && shown < sent) {
      const v = speed > 0 ? speed : (sent - shown) / catchUp
      // The cap is the whole point: whatever the speed, never above what the server has said.
      shown = reduced() ? sent : Math.min(sent, shown + v * dt)
    }
    if (resumeUntil && ts >= resumeUntil) {
      resumeUntil = 0
      jamEl.hidden = true
    }
    render()
    if (wantsFrame()) raf = frame(step)
  }
  // Starts the frame loop when there is something to move, and takes back a frame that is no longer needed.
  const kick = (): void => {
    if (!wantsFrame()) {
      if (raf) cancelFrame(raf)
      raf = 0
      return
    }
    if (raf) return
    last = now()
    raf = frame(step)
  }
  const onClick = (e: Event): void => {
    const b = (e.target as Element | null)?.closest?.('.dp-ticket') as HTMLElement | null | undefined
    const ticket = b ? byEl.get(b) : undefined
    if (!b || !ticket || !belt.contains(b) || !(ticket.seq > 0)) return
    const info: FollowTicketInfo = { seq: ticket.seq, from: ticket.from, to: ticket.to, id: '#' + pad(ticket.to, 4), channel, state: ticket.state, el: ticket.el }
    handlers.forEach((h) => h(info, e))
  }
  belt.addEventListener('click', onClick)
  if (typeof IntersectionObserver !== 'undefined') {
    io = new IntersectionObserver((entries) => {
      visible = entries[entries.length - 1]!.isIntersecting
      if (visible) render()
    })
    io.observe(track)
  }
  if (typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(() => {
      measure()
      if (visible) paintTickets()
    })
    ro.observe(track)
  }
  measure()

  const self: ConveyorFollower = {
    update(next, o = {}) {
      if (destroyed) return
      const t = now()
      const instant = !!o.instant || reduced()
      total = wholeCount(next.total)
      maxSeq = Math.ceil(total / per)
      const was = sent
      sent = Math.min(wholeCount(next.sent), total)
      if (sent < was) observed = 0
      else if (sent > was && t > lastChange) observed = (sent - was) / (t - lastChange)
      if (sent !== was || o.instant) lastChange = t
      if (shown > sent || instant) shown = sent
      speed = Math.max(observed, (sent - shown) / catchUp)

      const wasPaused = paused
      const wasDone = finished
      finished = !!next.done
      if (finished) shown = sent
      paused = !!next.paused && !finished
      jamText = next.pauseText
      if (paused && !wasPaused) enterJam(!instant)
      else if (paused && jamEl.textContent !== (jamText ?? words.paused)) jamEl.textContent = jamText ?? words.paused
      else if (!paused && wasPaused) {
        if (finished) clearJam()
        else {
          leaveJam()
          speed = Math.max(speed, (sent - shown) / catchUp)
        }
      }
      if (finished && !wasDone) {
        clearJam()
        onEvent('done', { sent: Math.floor(shown) })
      }
      render()
      kick()
    },
    onTicketClick(handler) {
      if (typeof handler === 'function') handlers.push(handler)
      belt.removeAttribute('aria-hidden')
      belt.setAttribute('role', 'group')
      belt.setAttribute('aria-label', words.belt(words.channel(channel)))
      for (const node of pool) {
        node.el.tabIndex = 0
        if (node.seq > 0) node.el.setAttribute('aria-label', describe(node))
      }
      return self
    },
    shown: () => Math.floor(shown),
    state: () => (destroyed ? 'destroyed' : finished ? 'done' : paused ? 'paused' : 'running'),
    setLabels(next) {
      words = withLabels(next)
      if (belt.getAttribute('role') === 'group') belt.setAttribute('aria-label', words.belt(words.channel(channel)))
      for (const node of pool) {
        if (node.seq <= 0) continue
        node.el.setAttribute('aria-label', describe(node))
        node.tag.textContent = node.state === 'held' ? words.holdTag : words.channel(channel)
      }
      if (!jamEl.hidden) jamEl.textContent = jamEl.classList.contains('is-resumed') ? words.resumed : (jamText ?? words.paused)
    },
    destroy() {
      destroyed = true
      if (raf) cancelFrame(raf)
      raf = 0
      io?.disconnect()
      ro?.disconnect()
      belt.removeEventListener('click', onClick)
      belt.remove()
      pool = []
      byEl.clear()
      handlers = []
    },
  }
  return self
}
