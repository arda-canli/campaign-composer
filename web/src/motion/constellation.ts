import { clamp } from './dom'
import { ease } from './ease'
import { cancelFrame, frame, now } from './job'
import { reduced } from './reduced'

export type ConstellationChannel = 'none' | 'sms' | 'email' | 'both'

export interface ConstellationPoint {
  id: number
  /** id % samples: which row of the sample table this customer stands for. */
  sample: number
  channel: ConstellationChannel
  /** CSS px within the canvas. */
  x: number
  y: number
}

export interface ConstellationStats {
  lit: number
  sms: number
  email: number
  both: number
  smsOnly: number
  emailOnly: number
  none: number
  total: number
}

export interface ConstellationOptions {
  /** Customers (points); default 5000. */
  total?: number
  /** Initial lit count, drawn without transition; default 1284. */
  lit?: number
  /** Initial SMS-consented count among lit; default 1102. */
  sms?: number
  /** Initial email-consented count among lit; default 968. */
  email?: number
  /**
   * Initial count among lit who have both. Without it the overlap is the lower bound,
   * sms + email - lit, which is exact only when everyone lit has some consent.
   */
  both?: number
  /** Size of the sample list; callbacks get sample = id % samples (default 5). */
  samples?: number
  /** Layout seed: the same seed gives the same picture (default 20261125). */
  seed?: number
  /** Slow sway of the plane (default true; off under reduced motion). */
  drift?: boolean
  /** Audience centre on the unit disc [x, z]; positive z is toward the viewer (default [.18, .34]). */
  focus?: readonly [number, number]
  /** Initial angle of the plane in radians (default -0.5). */
  angle?: number
  onHover?: (point: ConstellationPoint | null) => void
  onClick?: (point: ConstellationPoint) => void
}

export interface ConstellationController {
  /** Re-filter: count lit, with the channel split. Smooth ripple from the focus; instant under reduced motion. */
  setLit(count: number, split?: { sms?: number; email?: number; both?: number }, opts?: { instant?: boolean }): ConstellationController
  onHover(handler: (point: ConstellationPoint | null) => void): ConstellationController
  onClick(handler: (point: ConstellationPoint) => void): ConstellationController
  /** Ring one customer by id (e.g. when a sample-table row is hovered); null clears. */
  highlight(id: number | null): ConstellationController
  /** {lit, sms, email, both, smsOnly, emailOnly, none, total} as last set. */
  stats(): ConstellationStats
  /** Re-measure and redraw (call after toggling reduced motion or un-hiding the canvas). */
  redraw(): ConstellationController
  /** Stop drawing and remove every listener and observer. */
  destroy(): void
}

function mulberry(seed: number): () => number {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

// Point sprites. The ink edge lifts Signal orange above 3:1 on the daylight ground.
function sprite(fill: string, edge: string, ring?: string): HTMLCanvasElement {
  const c = document.createElement('canvas')
  c.width = c.height = 64
  const g = c.getContext('2d')
  if (!g) return c
  // Ringed (both channels): core 16, white gap to 20.5, cobalt ring to 26, so the ring adds weight, not size.
  const r = ring ? 16 : 26
  if (ring) {
    g.beginPath()
    g.arc(32, 32, 26, 0, Math.PI * 2)
    g.fillStyle = ring
    g.fill()
    g.beginPath()
    g.arc(32, 32, 20.5, 0, Math.PI * 2)
    g.fillStyle = '#FFFFFF'
    g.fill()
  }
  g.beginPath()
  g.arc(32, 32, r, 0, Math.PI * 2)
  g.fillStyle = fill
  g.fill()
  g.lineWidth = ring ? 3 : 4
  g.strokeStyle = edge
  g.stroke()
  const hl = g.createRadialGradient(27, 25, 0, 27, 25, r)
  hl.addColorStop(0, 'rgba(255,255,255,.38)')
  hl.addColorStop(1, 'rgba(255,255,255,0)')
  g.beginPath()
  g.arc(32, 32, r, 0, Math.PI * 2)
  g.fillStyle = hl
  g.fill()
  return c
}

// The channel code of a customer: 0 not lit, 1 SMS, 2 email, 3 both, 4 lit without consent.
const CHANNELS: ConstellationChannel[] = ['none', 'sms', 'email', 'both', 'none']

interface Geometry {
  D0: number
  K: number
  HY: number
  SX: number
  cx: number
  lift: number
  small: number
  top: number
}

/**
 * The audience constellation: every customer is a point on a daylight plane (a tilted disc
 * that sways slowly, with haze over the far rows). Lit points rise off the plane and take
 * their channel colour: SMS orange, email cobalt, both = orange with a cobalt ring, lit
 * without consent = slate. The lit set is spatially clustered around a focus, so widening a
 * rule visibly spreads the audience across the plane. setLit() re-filters with a smooth
 * ripple outward from the focus. A customer's channel is stable across re-counts.
 * DPR is capped at 2; drawing pauses off-screen and in hidden tabs; under reduced motion it
 * draws static frames only. The canvas is decorative: keep it aria-hidden and show the
 * count, legend and sample table as text.
 * @param canvas Sized by CSS (e.g. .dp-constellation__canvas).
 */
export function constellation(canvas: HTMLCanvasElement, opts: ConstellationOptions = {}): ConstellationController {
  const N = Math.max(1, Math.floor(Number(opts.total) || 5000))
  const samples = Math.max(1, Math.floor(Number(opts.samples) || 5))
  const focus = opts.focus || [0.18, 0.34]
  const drift = opts.drift !== false
  const rnd = mulberry(Number(opts.seed) || 20261125)
  // The source assumed a context. jsdom has none, and a canvas with no size never needed one:
  // without a context nothing is measured or drawn, but setLit and stats still work.
  const ctx = canvas.getContext('2d')
  const X = new Float32Array(N)
  const Z = new Float32Array(N)
  const U = new Float32Array(N)
  const DIST = new Float32Array(N)
  const key = new Float32Array(N)
  let i: number
  for (i = 0; i < N; i++) {
    const a = i * 2.39996323 + (rnd() - 0.5) * 0.35
    const r = Math.sqrt((i + 0.5) / N) * (0.96 + rnd() * 0.06)
    X[i] = Math.cos(a) * r
    Z[i] = Math.sin(a) * r
    const dx = X[i]! - focus[0]
    const dz = Z[i]! - focus[1]
    DIST[i] = Math.sqrt(dx * dx + dz * dz)
    key[i] = DIST[i]! * 0.7 + rnd() * 0.62
    U[i] = rnd()
  }
  const order: number[] = []
  for (i = 0; i < N; i++) order.push(i)
  order.sort((p, q) => key[p]! - key[q]!)

  const A0 = new Float32Array(N)
  const A1 = new Float32Array(N)
  const C0 = new Uint8Array(N)
  const C1 = new Uint8Array(N)
  const DL = new Float32Array(N)
  const GX = new Float32Array(N)
  const GY = new Float32Array(N)
  const KN = new Float32Array(N)
  const PX = new Float32Array(N)
  const PY = new Float32Array(N)
  const LIT = new Float32Array(N)
  const DUR = 0.8
  let tStart = 0
  let animating = false
  let maxDelay = 0
  let stats: ConstellationStats = { lit: 0, sms: 0, email: 0, both: 0, smsOnly: 0, emailOnly: 0, none: 0, total: N }
  let W = 0
  let H = 0
  const G: Geometry = { D0: 0, K: 0, HY: 0, SX: 0, cx: 0, lift: 0, small: 1, top: 0 }
  let sprites: Array<HTMLCanvasElement | null> | null = null
  let raf = 0
  let visible = true
  let destroyed = false
  let hover = -1
  const hoverFns: Array<(point: ConstellationPoint | null) => void> = []
  const clickFns: Array<(point: ConstellationPoint) => void> = []
  let spin = 0
  let lastTs: number | null = null
  const angle0 = opts.angle != null ? +opts.angle : -0.5
  if (opts.onHover) hoverFns.push(opts.onHover)
  if (opts.onClick) clickFns.push(opts.onClick)

  const progress = (id: number, tn: number): number => {
    if (!animating) return 1
    const v = (tn - tStart) / 1000 - DL[id]!
    return v <= 0 ? 0 : v >= DUR ? 1 : ease.inOut(v / DUR)
  }
  const assign = (countIn: number, splitIn: { sms?: number; email?: number; both?: number } | undefined, instant: boolean): void => {
    const count = clamp(Math.round(+countIn || 0), 0, N)
    const split = splitIn || {}
    const ratioS = stats.lit ? stats.sms / stats.lit : 1102 / 1284
    const ratioE = stats.lit ? stats.email / stats.lit : 968 / 1284
    const sms = clamp(Math.round(split.sms != null ? +split.sms : count * ratioS), 0, count)
    const email = clamp(Math.round(split.email != null ? +split.email : count * ratioE), 0, count)
    // The fewest who can have both is sms + email - count and the most is the smaller channel. A
    // given overlap is held between them, so the four groups always add up to the lit points; none
    // given, the fewest is what the numbers alone can say.
    const fewest = Math.max(0, sms + email - count)
    const given = split.both != null && Number.isFinite(+split.both) ? Math.round(+split.both) : fewest
    const both = clamp(given, fewest, Math.min(sms, email))
    const smsOnly = sms - both
    const emailOnly = email - both
    stats = { lit: count, sms, email, both, smsOnly, emailOnly, none: count - both - smsOnly - emailOnly, total: N }
    // Channel follows the customer: within the lit set, order by a fixed per-customer key.
    const lit = order.slice(0, count).sort((p, q) => U[p]! - U[q]!)
    const tA = new Float32Array(N)
    const tC = new Uint8Array(N)
    lit.forEach((id, k) => {
      tA[id] = 1
      tC[id] = k < both ? 3 : k < both + smsOnly ? 1 : k < both + smsOnly + emailOnly ? 2 : 4
    })
    const tn = now()
    maxDelay = 0
    for (let id = 0; id < N; id++) {
      if (instant) {
        A0[id] = A1[id] = tA[id]!
        C0[id] = C1[id] = tC[id]!
        continue
      }
      const e = progress(id, tn)
      A0[id] = A0[id]! + (A1[id]! - A0[id]!) * e
      C0[id] = e < 0.5 ? C0[id]! : C1[id]!
      A1[id] = tA[id]!
      C1[id] = tC[id]!
      DL[id] = DIST[id]! * 0.45 + U[id]! * 0.08
      if (DL[id]! > maxDelay) maxDelay = DL[id]!
    }
    animating = !instant
    tStart = tn
  }
  const resize = (): boolean => {
    const w = canvas.clientWidth
    const h = canvas.clientHeight
    if (!ctx || !w || !h) return false
    const dpr = Math.min(2, window.devicePixelRatio || 1)
    W = w
    H = h
    canvas.width = Math.round(w * dpr)
    canvas.height = Math.round(h * dpr)
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    const top = H * 0.17
    const bottom = H * 0.84
    const dn = 1.75
    const df = 3.75
    G.D0 = 2.75
    G.K = (bottom - top) / (1 / dn - 1 / df)
    G.HY = top - G.K / df
    G.SX = Math.min(W * 0.4, (bottom - top) * 1.9)
    G.cx = W / 2
    G.lift = Math.max(6, H * 0.036)
    G.small = W < 520 ? 0.82 : 1
    G.top = top
    if (!sprites) sprites = [null, sprite('#F25A1D', '#B43C08'), sprite('#2A5BD7', '#2148B8'), sprite('#F25A1D', '#B43C08', '#2A5BD7'), sprite('#46606A', '#0F2530')]
    return true
  }
  const rim = (g: CanvasRenderingContext2D, c: number, s: number, radius: number): void => {
    g.beginPath()
    for (let k = 0; k <= 72; k++) {
      const th = (k / 72) * Math.PI * 2
      const x = Math.cos(th) * radius
      const z = Math.sin(th) * radius
      const xr = x * c - z * s
      const zr = x * s + z * c
      const d = G.D0 - zr
      const kk = G.D0 / d
      const px = G.cx + xr * G.SX * kk
      const py = G.HY + G.K / d
      if (k) g.lineTo(px, py)
      else g.moveTo(px, py)
    }
  }
  const litR = (id: number): number => (1.9 + 1.5 * KN[id]!) * G.small
  const dot = (g: CanvasRenderingContext2D, img: HTMLCanvasElement | null | undefined, x: number, y: number, rr: number, alpha: number, ringed: boolean): void => {
    if (alpha <= 0.01 || !img) return
    // Singles: radius rr. Ringed: core 0.8 rr, ring out to 1.3 rr.
    const size = ringed ? rr * 3.2 : (rr * 64) / 26
    g.globalAlpha = alpha > 1 ? 1 : alpha
    g.drawImage(img, x - size / 2, y - size / 2, size, size)
  }
  const draw = (tn: number): void => {
    const g = ctx
    if (!g || !W || !H || !sprites) return
    // A slow sway rather than a full turn, so the audience stays in the foreground.
    const th = angle0 + Math.sin(spin * 0.16) * 0.32
    const c = Math.cos(th)
    const s = Math.sin(th)
    g.globalAlpha = 1
    g.clearRect(0, 0, W, H)
    // The plane: a faint rim and one inner ring, so the points read as standing on a surface.
    g.lineWidth = 1
    g.strokeStyle = 'rgba(15,37,48,.12)'
    rim(g, c, s, 1.05)
    g.fillStyle = 'rgba(255,255,255,.35)'
    g.fill()
    g.stroke()
    g.strokeStyle = 'rgba(15,37,48,.06)'
    rim(g, c, s, 0.55)
    g.stroke()
    const paths = [new Path2D(), new Path2D(), new Path2D()]
    let id: number
    for (id = 0; id < N; id++) {
      const xr = X[id]! * c - Z[id]! * s
      const zr = X[id]! * s + Z[id]! * c
      const d = G.D0 - zr
      const k = G.D0 / d
      const kn = (k - 0.733) / 0.838
      GX[id] = G.cx + xr * G.SX * k
      GY[id] = G.HY + G.K / d
      KN[id] = kn
      const gs = (0.9 + 0.9 * kn) * G.small
      paths[kn < 0.33 ? 0 : kn < 0.66 ? 1 : 2]!.rect(GX[id]! - gs / 2, GY[id]! - gs / 2, gs, gs)
    }
    g.fillStyle = '#3E5A66'
    const al = [0.16, 0.27, 0.4]
    for (let q = 0; q < 3; q++) {
      g.globalAlpha = al[q]!
      g.fill(paths[q]!)
    }
    // Aerial perspective: mist over the far rows, drawn under the lit points so they stay crisp.
    g.globalAlpha = 1
    const mist = g.createLinearGradient(0, G.top - H * 0.08, 0, G.top + H * 0.2)
    mist.addColorStop(0, 'rgba(236,243,246,.9)')
    mist.addColorStop(1, 'rgba(236,243,246,0)')
    g.fillStyle = mist
    g.fillRect(0, 0, W, G.top + H * 0.2)
    let still = true
    for (id = 0; id < N; id++) {
      if (A0[id] === 0 && A1[id] === 0) {
        LIT[id] = 0
        continue
      }
      const e = progress(id, tn)
      if (e < 1) still = false
      const lit = A0[id]! + (A1[id]! - A0[id]!) * e
      const kk = 0.733 + KN[id]! * 0.838
      const x = GX[id]!
      const y = GY[id]! - lit * G.lift * kk
      const rr = litR(id)
      const depth = 0.72 + 0.28 * KN[id]!
      if (C0[id] === C1[id] || e >= 1 || e <= 0) {
        const cc = e >= 0.5 ? C1[id]! : C0[id]!
        let aa = e >= 0.5 ? A1[id]! : A0[id]!
        if (C0[id] === C1[id]) aa = lit
        dot(g, sprites[cc], x, y, rr, aa * depth, cc === 3)
      } else {
        dot(g, sprites[C0[id]!], x, y, rr, A0[id]! * (1 - e) * depth, C0[id] === 3)
        dot(g, sprites[C1[id]!], x, y, rr, A1[id]! * e * depth, C1[id] === 3)
      }
      PX[id] = x
      PY[id] = y
      LIT[id] = lit
    }
    if (animating && still && (tn - tStart) / 1000 > maxDelay + DUR) animating = false
    if (hover >= 0 && LIT[hover]! > 0.5) {
      g.globalAlpha = 1
      g.lineWidth = 1.5
      g.strokeStyle = '#0F2530'
      g.beginPath()
      g.arc(PX[hover]!, PY[hover]!, litR(hover) * 1.3 + 4, 0, Math.PI * 2)
      g.stroke()
      g.globalAlpha = 0.35
      g.beginPath()
      g.moveTo(PX[hover]!, PY[hover]! + 6)
      g.lineTo(GX[hover]!, GY[hover]!)
      g.stroke()
    }
    g.globalAlpha = 1
  }
  const spinning = (): boolean => drift && !reduced()
  const wantsLoop = (): boolean => !destroyed && visible && !document.hidden && (animating || spinning())
  const tick = (ts: number): void => {
    raf = 0
    if (destroyed) return
    if (spinning() && lastTs !== null) spin += Math.min(0.05, (ts - lastTs) / 1000)
    lastTs = ts
    draw(now())
    if (wantsLoop()) raf = frame(tick)
    else lastTs = null
  }
  const kick = (): void => {
    if (!raf && !destroyed && W) raf = frame(tick)
  }

  const infoFor = (id: number): ConstellationPoint | null =>
    id < 0 ? null : { id, sample: id % samples, channel: CHANNELS[C1[id]!] || 'none', x: PX[id]!, y: PY[id]! }
  const pick = (ev: MouseEvent): number => {
    const rect = canvas.getBoundingClientRect()
    if (!rect.width) return -1
    const x = (ev.clientX - rect.left) * (W / rect.width)
    const y = (ev.clientY - rect.top) * (H / rect.height)
    let best = -1
    let bd = 196
    for (let id = 0; id < N; id++) {
      if (LIT[id]! < 0.5) continue
      const ddx = PX[id]! - x
      const ddy = PY[id]! - y
      const d2 = ddx * ddx + ddy * ddy
      if (d2 < bd) {
        bd = d2
        best = id
      }
    }
    return best
  }
  const setHover = (id: number): void => {
    if (id === hover) return
    hover = id
    const info = infoFor(id)
    hoverFns.forEach((h) => h(info))
    kick()
  }
  const onMove = (ev: Event): void => setHover(pick(ev as MouseEvent))
  const onLeave = (): void => setHover(-1)
  const onClick = (ev: Event): void => {
    const id = pick(ev as MouseEvent)
    if (id < 0) return
    const info = infoFor(id)
    if (info) clickFns.forEach((h) => h(info))
  }
  const onVis = (): void => {
    if (document.hidden) {
      if (raf) {
        cancelFrame(raf)
        raf = 0
      }
      lastTs = null
    } else kick()
  }
  canvas.addEventListener('pointermove', onMove)
  canvas.addEventListener('pointerleave', onLeave)
  canvas.addEventListener('click', onClick)
  document.addEventListener('visibilitychange', onVis)
  let io: IntersectionObserver | null = null
  let ro: ResizeObserver | null = null
  let mq: MediaQueryList | null = null
  const onResize = (): void => {
    if (resize()) {
      draw(now())
      kick()
    }
  }
  if (typeof IntersectionObserver !== 'undefined') {
    io = new IntersectionObserver((entries) => {
      visible = entries[entries.length - 1]!.isIntersecting
      if (visible) kick()
      else if (raf) {
        cancelFrame(raf)
        raf = 0
        lastTs = null
      }
    })
    io.observe(canvas)
  }
  if (typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(onResize)
    ro.observe(canvas)
  } else window.addEventListener('resize', onResize)
  try {
    mq = typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-reduced-motion: reduce)') : null
    if (mq && mq.addEventListener) mq.addEventListener('change', kick)
  } catch {
    mq = null
  }

  assign(opts.lit != null ? opts.lit : 1284, { sms: opts.sms != null ? opts.sms : 1102, email: opts.email != null ? opts.email : 968, ...(opts.both != null && { both: opts.both }) }, true)
  if (resize()) draw(now())
  kick()

  const api: ConstellationController = {
    setLit(count, split, o) {
      const instant = reduced() || !!(o && o.instant)
      assign(count, split, instant)
      if (instant) draw(now())
      kick()
      return api
    },
    onHover(h) {
      if (typeof h === 'function') hoverFns.push(h)
      return api
    },
    onClick(h) {
      if (typeof h === 'function') clickFns.push(h)
      return api
    },
    highlight(id) {
      hover = id == null ? -1 : clamp(id | 0, -1, N - 1)
      kick()
      return api
    },
    stats: () => ({ ...stats }),
    redraw() {
      if (resize()) draw(now())
      kick()
      return api
    },
    destroy() {
      destroyed = true
      if (raf) {
        cancelFrame(raf)
        raf = 0
      }
      if (io) io.disconnect()
      if (ro) ro.disconnect()
      else window.removeEventListener('resize', onResize)
      if (mq && mq.removeEventListener) mq.removeEventListener('change', kick)
      canvas.removeEventListener('pointermove', onMove)
      canvas.removeEventListener('pointerleave', onLeave)
      canvas.removeEventListener('click', onClick)
      document.removeEventListener('visibilitychange', onVis)
    },
  }
  return api
}

// ---------------------------------------------------------------------------------------------
// Follow mode (FE2c). The picture needs no new motion: setLit() already re-lights the dots with
// the replay's ripple, dimming them when the count drops and lighting them when it rises. What
// follow adds is the translation from the real numbers of an `audience` event to the dots.
// ---------------------------------------------------------------------------------------------

/** The most dots the plane carries: it represents a big population, it does not enumerate it. */
export const CONSTELLATION_MAX_DOTS = 5000

export interface AudienceDots {
  /** Points on the plane: the constructor's `total`. */
  dots: number
  /** Dots that are lit: the audience, in proportion. */
  lit: number
  /** Of the lit dots, those with SMS and with email consent. */
  sms: number
  email: number
  /** Of the lit dots, those with both: null when the overlap is not known, and the plane then draws the lower bound. */
  both: number | null
  /**
   * The real numbers, for the legend. `sms` and `email` are those of the audience who consented to
   * that channel. The four groups (`both`, `smsOnly`, `emailOnly`, `noConsent`) are exact when the
   * overlap is known and null when it is not: sms + email - total is only a lower bound of the
   * overlap, so no count is made of it. `out` is null when the population is not known.
   */
  legend: {
    sms: number
    email: number
    both: number | null
    smsOnly: number | null
    emailOnly: number | null
    noConsent: number | null
    out: number | null
  }
}

const whole = (n: number): number => Math.max(0, Math.floor(Number(n) || 0))

/**
 * What the plane shows for an audience. With a known `population` one dot stands for one customer
 * up to `maxDots`, and for more (population / maxDots) customers beyond that; the audience is lit in
 * the same proportion, and at least one dot while it is not empty. Without a population the plane is
 * a full one and the audience is shown as many dots as it has people, up to the cap. The legend
 * numbers are never scaled: they are the real counts. An audience is never bigger than its
 * population, and a channel never bigger than the audience.
 *
 * `both` is how many of the audience consented to both channels, as the CRM counted it. With it the
 * four groups of the legend are exact and the dots split in proportion to them. Without it (null,
 * or not given: an audience saved before it was counted) the legend names no group and shows no
 * count made of the other numbers; the dots are still drawn, from the lower bound, as a picture.
 */
export function audienceDots(
  a: { total: number; sms: number; email: number; both?: number | null; population?: number | null },
  maxDots: number = CONSTELLATION_MAX_DOTS,
): AudienceDots {
  const total = whole(a.total)
  const sms = Math.min(whole(a.sms), total)
  const email = Math.min(whole(a.email), total)
  const population = a.population == null ? null : Math.max(whole(a.population), total)
  const dots = population == null ? maxDots : Math.max(1, Math.min(population, maxDots))
  let lit = population == null ? Math.min(total, dots) : Math.round((total * dots) / population)
  if (total > 0 && lit === 0) lit = 1
  // Each channel keeps its share of the lit dots.
  const share = total > 0 ? lit / total : 0
  const litSms = Math.round(sms * share)
  const litEmail = Math.round(email * share)
  const out = population == null ? null : population - total
  if (a.both == null) {
    return { dots, lit, sms: litSms, email: litEmail, both: null, legend: { sms, email, both: null, smsOnly: null, emailOnly: null, noConsent: null, out } }
  }
  // Between the fewest who can have both (sms + email - total) and the smaller channel: a number
  // outside that cannot be the overlap of these three, and would make a group negative.
  const both = Math.min(Math.max(whole(a.both), Math.max(0, sms + email - total)), Math.min(sms, email))
  const litBoth = Math.min(Math.max(Math.round(both * share), Math.max(0, litSms + litEmail - lit)), Math.min(litSms, litEmail))
  return {
    dots,
    lit,
    sms: litSms,
    email: litEmail,
    both: litBoth,
    legend: { sms, email, both, smsOnly: sms - both, emailOnly: email - both, noConsent: total - sms - email + both, out },
  }
}
