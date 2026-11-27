import type { Channel, RunChannelStats } from '@/api'

// The geometry of the throughput chart (S1, T1), kept apart from the markup so it can be tested without a
// browser. Every number on the chart is the server's: the series of messages accepted per bucket, the
// busiest second, and the cap of /v1/app. A bar's height is messages a second, which for a bucket wider
// than a second is the bucket's count divided by its width (the screen says so).

const LEFT = 40
const RIGHT = 12
const TOP = 20
const ROW_HEIGHT = 70
const ROW_GAP = 34
const AXIS = 26
const TICKS = 4
// Head room above the highest bar or limit, so a bar at the limit does not touch the top.
const HEAD_ROOM = 1.2

export interface Bar {
  /** The start of the bucket, as the server gave it. */
  t: string
  /** Messages accepted in the bucket. */
  n: number
  /** Messages a second: n over the bucket's width. */
  rate: number
  x: number
  y: number
  w: number
  h: number
  /** Above the channel's limit: for a bucket wider than a second, the average already is. */
  over: boolean
}

export interface PlotRow {
  channel: Channel
  bucketSeconds: number
  bars: Bar[]
  /** The y of zero. */
  baseline: number
  top: number
  height: number
  cap: { value: number; y: number } | null
  target: { value: number; y: number } | null
}

export interface Plot {
  width: number
  height: number
  left: number
  right: number
  /** The messages a second at the top of every row: one scale for all, so channels compare. */
  yMax: number
  rows: PlotRow[]
  ticks: Array<{ x: number; t: string }>
  /** The ends of the common time axis; null without data. */
  start: string | null
  end: string | null
  /** The widest bucket of any channel: 1 means every bar is a second. */
  bucketSeconds: number
}

export interface PlotInput {
  /** A channel with nothing sent is null. */
  runs: Partial<Record<Channel, RunChannelStats | null>>
  /** The order of the rows. */
  channels: readonly Channel[]
  cap: Partial<Record<Channel, number>>
  target: Partial<Record<Channel, number>>
  width: number
}

const iso = (ms: number): string => new Date(ms).toISOString()

/** The chart's bars, lines and axis for a width in pixels. */
export function plotOf(input: PlotInput): Plot {
  const shown = input.channels
    .map((channel) => ({ channel, run: input.runs[channel] ?? null }))
    .filter((r): r is { channel: Channel; run: RunChannelStats } => r.run !== null && r.run.rate.series.length > 0)

  const width = Math.max(input.width, LEFT + RIGHT + 40)
  const empty: Plot = { width, height: 0, left: LEFT, right: RIGHT, yMax: 0, rows: [], ticks: [], start: null, end: null, bucketSeconds: 1 }
  if (shown.length === 0) return empty

  let t0 = Infinity
  let t1 = -Infinity
  let maxRate = 0
  let maxCap = 0
  for (const { channel, run } of shown) {
    const bucketMs = run.rate.bucket_seconds * 1000
    for (const point of run.rate.series) {
      const at = Date.parse(point.t)
      t0 = Math.min(t0, at)
      t1 = Math.max(t1, at + bucketMs)
      maxRate = Math.max(maxRate, point.n / run.rate.bucket_seconds)
    }
    maxCap = Math.max(maxCap, input.cap[channel] ?? 0)
  }
  const yMax = Math.max(Math.max(maxRate, maxCap) * HEAD_ROOM, 1)
  const plotWidth = width - LEFT - RIGHT
  const xOf = (ms: number): number => LEFT + ((ms - t0) / (t1 - t0)) * plotWidth

  const rows: PlotRow[] = shown.map(({ channel, run }, i) => {
    const top = TOP + i * (ROW_HEIGHT + ROW_GAP)
    const baseline = top + ROW_HEIGHT
    const yOf = (rate: number): number => baseline - (rate / yMax) * ROW_HEIGHT
    const seconds = run.rate.bucket_seconds
    const cap = input.cap[channel]
    const target = input.target[channel]
    const full = ((seconds * 1000) / (t1 - t0)) * plotWidth
    // A hairline between neighbours when there is room for one; never thinner than a pixel.
    const w = Math.max(1, full > 3 ? full - 1 : full)
    const bars = run.rate.series.map((point): Bar => {
      const rate = point.n / seconds
      const h = (rate / yMax) * ROW_HEIGHT
      const x = Math.min(xOf(Date.parse(point.t)), LEFT + plotWidth - w)
      return { t: point.t, n: point.n, rate, x, y: baseline - h, w, h, over: cap !== undefined && rate > cap }
    })
    return {
      channel,
      bucketSeconds: seconds,
      bars,
      baseline,
      top,
      height: ROW_HEIGHT,
      cap: cap !== undefined ? { value: cap, y: yOf(cap) } : null,
      target: target !== undefined ? { value: target, y: yOf(target) } : null,
    }
  })

  const ticks = Array.from({ length: TICKS + 1 }, (_, i) => {
    const at = t0 + ((t1 - t0) * i) / TICKS
    return { x: xOf(at), t: iso(at) }
  })
  return {
    width,
    height: TOP + shown.length * ROW_HEIGHT + (shown.length - 1) * ROW_GAP + AXIS,
    left: LEFT,
    right: RIGHT,
    yMax,
    rows,
    ticks,
    start: iso(t0),
    end: iso(t1),
    bucketSeconds: Math.max(...rows.map((r) => r.bucketSeconds)),
  }
}

export interface TableRow {
  t: string
  sms: number | null
  email: number | null
}

const tenth = (n: number): number => Math.round(n * 10) / 10

/**
 * The same series as a table: one row per bucket start of any channel, each channel's messages a second
 * in it, or null where that channel has no bucket starting then.
 */
export function tableOf(runs: Partial<Record<Channel, RunChannelStats | null>>): TableRow[] {
  const by = new Map<string, TableRow>()
  for (const channel of ['sms', 'email'] as const) {
    const run = runs[channel]
    if (!run) continue
    for (const point of run.rate.series) {
      const t = iso(Date.parse(point.t))
      const row = by.get(t) ?? { t, sms: null, email: null }
      row[channel] = tenth(point.n / run.rate.bucket_seconds)
      by.set(t, row)
    }
  }
  return [...by.values()].sort((a, b) => a.t.localeCompare(b.t))
}
