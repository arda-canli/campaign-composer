// The scripts the dev gallery plays at the stream-driven components (FE2c row 6). They stand in
// for a compose run and a live send, so they are checked to be what they claim: events a server
// could send, in an order a server could send them, covering the cases the components exist for.
import { describe, expect, it } from 'vitest'
import { renderTemplate } from '@/components/ds'
import { useFrameClock } from '@/test/motionEnv'
import {
  applyComposeEvent,
  applyLiveEvent,
  COMPOSE_SCRIPT,
  LIVE_SCRIPT,
  LIVE_TOTALS,
  newComposeView,
  newLiveView,
  ScriptPlayer,
  type LiveEvent,
  type Timed,
} from './streamScript'

const env = useFrameClock()

const FRAME = 16

describe('ScriptPlayer: the scripted events, on the frame clock (row 6)', () => {
  function player(script: ReadonlyArray<Timed<string>>) {
    const fired: Array<{ at: number; event: string }> = []
    const ends: number[] = []
    const t0 = env.clock.t
    const p = new ScriptPlayer<string>(script, (event) => fired.push({ at: env.clock.t - t0, event }), () => ends.push(env.clock.t - t0))
    return { p, fired, ends }
  }
  const SCRIPT: Array<Timed<string>> = [
    { at: 0, event: 'a' },
    { at: 100, event: 'b' },
    { at: 100, event: 'c' },
    { at: 500, event: 'd' },
  ]

  it('fires each event once, in order, when its time has come, and says when it is over', async () => {
    const { p, fired, ends } = player(SCRIPT)
    p.start()
    expect(fired.map((f) => f.event)).toEqual(['a']) // what is due at 0 is not made to wait a frame
    await env.clock.advance(60, FRAME)
    expect(fired.map((f) => f.event)).toEqual(['a'])
    await env.clock.advance(60, FRAME)
    expect(fired.map((f) => f.event)).toEqual(['a', 'b', 'c'])
    await env.clock.drain(FRAME)
    expect(fired.map((f) => f.event)).toEqual(['a', 'b', 'c', 'd'])
    expect(fired[3]!.at).toBeGreaterThanOrEqual(500)
    expect(fired[3]!.at).toBeLessThan(500 + 2 * FRAME)
    expect(ends).toHaveLength(1)
    expect(p.running).toBe(false)
    expect(env.clock.pending).toBe(0)
  })

  it('never fires an event early', async () => {
    const { p, fired } = player(SCRIPT)
    p.start()
    await env.clock.drain(FRAME)
    for (const [i, f] of fired.entries()) expect(f.at).toBeGreaterThanOrEqual(SCRIPT[i]!.at)
  })

  it('stop cancels the frame at once, and nothing more is fired or said', async () => {
    const { p, fired, ends } = player(SCRIPT)
    p.start()
    await env.clock.advance(150, FRAME)
    expect(env.clock.pending).toBe(1)
    p.stop()
    expect(env.clock.pending).toBe(0)
    expect(p.running).toBe(false)
    await env.clock.advance(2000, FRAME)
    expect(fired.map((f) => f.event)).toEqual(['a', 'b', 'c'])
    expect(ends).toEqual([])
  })

  it('start again plays the script from the beginning', async () => {
    const { p, fired } = player(SCRIPT)
    p.start()
    await env.clock.advance(150, FRAME)
    p.start()
    expect(env.clock.pending).toBe(1) // the old run's frame is gone, not added to
    await env.clock.drain(FRAME)
    expect(fired.map((f) => f.event)).toEqual(['a', 'b', 'c', 'a', 'b', 'c', 'd'])
  })

  it('is running between start and the end', async () => {
    const { p } = player(SCRIPT)
    expect(p.running).toBe(false)
    p.start()
    expect(p.running).toBe(true)
    await env.clock.drain(FRAME)
    expect(p.running).toBe(false)
  })

  it('an empty script is over at once', () => {
    const { p, ends } = player([])
    p.start()
    expect(ends).toHaveLength(1)
    expect(env.clock.pending).toBe(0)
  })

  it('does not depend on the frame rate: the same events at 30 and at 144 frames a second', async () => {
    for (const step of [7, 33]) {
      const { p, fired } = player(SCRIPT)
      p.start()
      await env.clock.advance(700, step)
      expect(fired.map((f) => f.event)).toEqual(['a', 'b', 'c', 'd'])
    }
  })
})

describe('compose view: what the slip, the tapes and the constellation are given (row 6)', () => {
  const step = (phase: 'start' | 'done' | 'error', over: Record<string, unknown> = {}) => ({ type: 'step' as const, turn: 1, seq: 1, tool: 'count_audience', phase, ms: phase === 'start' ? 0 : 200, summary: 'Count audience: 1,284', ...over })

  it('a step start adds a running row; its done event settles it, with the real ms and summary', () => {
    const v = newComposeView()
    applyComposeEvent(v, step('start', { summary: 'Counting the audience' }))
    expect(v.rows).toEqual([{ key: '1:count_audience', tool: 'count_audience', label: 'Counting the audience', state: 'running' }])
    applyComposeEvent(v, step('done'))
    expect(v.rows).toHaveLength(1)
    expect(v.rows[0]).toMatchObject({ state: 'done', ms: 200, label: 'Count audience: 1,284' })
  })

  it('an error step settles as an error', () => {
    const v = newComposeView()
    applyComposeEvent(v, step('start'))
    applyComposeEvent(v, step('error', { ms: 40 }))
    expect(v.rows[0]).toMatchObject({ state: 'error', ms: 40 })
  })

  it('the same tool in another turn is another row', () => {
    const v = newComposeView()
    applyComposeEvent(v, step('start'))
    applyComposeEvent(v, step('done'))
    applyComposeEvent(v, step('start', { turn: 2, seq: 2 }))
    expect(v.rows.map((r) => r.key)).toEqual(['1:count_audience', '2:count_audience'])
  })

  it('an audience event sets the audience; a draft event sets a field to the whole text given; done makes every field final', () => {
    const v = newComposeView()
    applyComposeEvent(v, { type: 'audience', total: 1284, sms: 1102, email: 968, both: 786, description: 'x' })
    expect(v.audience).toEqual({ total: 1284, sms: 1102, email: 968, both: 786 })
    applyComposeEvent(v, { type: 'draft', field: 'sms_body', text: 'Selam' })
    applyComposeEvent(v, { type: 'draft', field: 'sms_body', text: 'Selam dünya' })
    expect(v.smsBody).toEqual({ text: 'Selam dünya', final: false })
    applyComposeEvent(v, { type: 'draft', field: 'email_subject', text: 'Konu' })
    applyComposeEvent(v, { type: 'done', end: 'proposed' })
    expect([v.smsBody.final, v.emailSubject.final, v.emailBody.final]).toEqual([true, true, true])
  })

  it('a step that is started twice is still one row', () => {
    const v = newComposeView()
    applyComposeEvent(v, step('start'))
    applyComposeEvent(v, step('start'))
    expect(v.rows).toHaveLength(1)
  })

  it('a validation that fails is counted as a repair', () => {
    const v = newComposeView()
    applyComposeEvent(v, { type: 'validation', ok: false, repair: 1, issues: [] })
    expect(v.repairs).toBe(1)
  })

  it('a new run starts again from nothing', () => {
    const v = newComposeView()
    applyComposeEvent(v, step('start'))
    applyComposeEvent(v, { type: 'draft', field: 'sms_body', text: 'x' })
    Object.assign(v, newComposeView())
    expect(v.rows).toEqual([])
    expect(v.smsBody.text).toBe('')
  })
})

describe('COMPOSE_SCRIPT: a run the server could send (row 6)', () => {
  it('is in time order', () => {
    const times = COMPOSE_SCRIPT.map((e) => e.at)
    expect(times).toEqual([...times].sort((a, b) => a - b))
  })

  it('every step is started before it is done, one at a time, and the proposal is the last to finish', () => {
    const open = new Set<string>()
    const finished: string[] = []
    for (const { event } of COMPOSE_SCRIPT) {
      if (event.type !== 'step') continue
      if (event.phase === 'start') {
        expect(open.size, 'one tool runs at a time').toBe(0)
        open.add(event.tool)
      } else {
        expect(open.has(event.tool), `${event.tool} done without a start`).toBe(true)
        open.delete(event.tool)
        finished.push(event.tool)
      }
    }
    expect(open.size).toBe(0)
    expect(finished).toEqual(['get_schema', 'count_audience', 'sample_customers', 'propose_campaign'])
  })

  it('the audience arrives with the count, before the copy is written', () => {
    const at = (pred: (e: (typeof COMPOSE_SCRIPT)[number]['event']) => boolean) => COMPOSE_SCRIPT.find((e) => pred(e.event))!.at
    const audience = at((e) => e.type === 'audience')
    expect(audience).toBeGreaterThanOrEqual(at((e) => e.type === 'step' && e.tool === 'count_audience' && e.phase === 'start'))
    expect(audience).toBeLessThan(at((e) => e.type === 'draft'))
  })

  it('every draft event is the whole value so far, and the SMS field is restarted once: the repair the tape tears off for', () => {
    const last: Record<string, string> = {}
    const restarts: Record<string, number> = {}
    for (const { event } of COMPOSE_SCRIPT) {
      if (event.type !== 'draft') continue
      const before = last[event.field]
      if (before !== undefined && !event.text.startsWith(before)) restarts[event.field] = (restarts[event.field] ?? 0) + 1
      last[event.field] = event.text
    }
    expect(restarts).toEqual({ sms_body: 1 })
  })

  it('the first SMS is too long for the longest name and the repaired one is not', () => {
    const drafts = COMPOSE_SCRIPT.flatMap((e) => (e.event.type === 'draft' && e.event.field === 'sms_body' ? [e.event.text] : []))
    const runs: string[][] = [[]]
    for (const t of drafts) {
      const run = runs.at(-1)!
      if (run.length && !t.startsWith(run.at(-1)!)) runs.push([t])
      else run.push(t)
    }
    const lengthFor = (t: string) => Array.from(renderTemplate(t, { first_name: 'Gülşahnur' })).length
    expect(runs).toHaveLength(2)
    expect(lengthFor(runs[0]!.at(-1)!)).toBeGreaterThan(160)
    expect(lengthFor(runs[1]!.at(-1)!)).toBeLessThanOrEqual(160)
  })

  it('has a burst of text and a stall in the stream, so the tape has to catch up and to wait', () => {
    const emailBody = COMPOSE_SCRIPT.filter((e) => e.event.type === 'draft' && e.event.field === 'email_body')
    const gaps = emailBody.slice(1).map((e, i) => e.at - emailBody[i]!.at)
    expect(Math.max(...gaps)).toBeGreaterThanOrEqual(500) // a stall
    const sizes = emailBody.slice(1).map((e, i) => (e.event.type === 'draft' ? e.event.text.length : 0) - (emailBody[i]!.event.type === 'draft' ? emailBody[i]!.event.text.length : 0))
    expect(Math.max(...sizes)).toBeGreaterThanOrEqual(20) // a burst
  })

  it('ends with done, after every field has its final text', () => {
    const v = newComposeView()
    for (const { event } of COMPOSE_SCRIPT) applyComposeEvent(v, event)
    expect(COMPOSE_SCRIPT.at(-1)!.event).toMatchObject({ type: 'done', end: 'proposed' })
    expect(v.rows.every((r) => r.state === 'done')).toBe(true)
    expect(v.rows.at(-1)).toMatchObject({ tool: 'propose_campaign', stamp: 'valid' })
    expect(v.audience).toEqual({ total: 1284, sms: 1102, email: 968, both: 786 })
    expect(v.smsBody.text).toContain('SEPET30')
    expect(v.emailSubject.text).toContain('{{first_name}}')
    expect(v.emailBody.text).toContain('\n\n')
    expect([v.smsBody.final, v.emailSubject.final, v.emailBody.final]).toEqual([true, true, true])
  })
})

describe('live view and LIVE_SCRIPT: snapshots a server could send (row 6)', () => {
  const channel = (c: 'sms' | 'email') => LIVE_SCRIPT.filter((e) => e.event.channel === c)

  it('per channel the counts only grow and never pass the total', () => {
    for (const c of ['sms', 'email'] as const) {
      const sent = channel(c).map((e) => e.event.sent)
      expect(sent).toEqual([...sent].sort((a, b) => a - b))
      expect(Math.max(...sent)).toBeLessThanOrEqual(LIVE_TOTALS[c])
    }
  })

  it('snapshots come 250 ms to 2 s apart, as the live hub sends them', () => {
    for (const c of ['sms', 'email'] as const) {
      const times = channel(c).map((e) => e.at)
      const gaps = times.slice(1).map((t, i) => t - times[i]!)
      expect(Math.min(...gaps)).toBeGreaterThanOrEqual(250)
      expect(Math.max(...gaps)).toBeLessThanOrEqual(2000)
    }
  })

  it('covers the cases the belt is for: intervals that shrink, a stall, a burst, and a pause for a 429', () => {
    const sms = channel('sms')
    const gaps = sms.slice(1).map((e, i) => e.at - sms[i]!.at)
    // shrinking: a run of strictly shorter gaps
    let shrinking = 1
    let best = 1
    for (let i = 1; i < gaps.length; i++) {
      shrinking = gaps[i]! < gaps[i - 1]! ? shrinking + 1 : 1
      best = Math.max(best, shrinking)
    }
    expect(best).toBeGreaterThanOrEqual(3)
    // stalled: the longest silence is well over the usual 250 ms
    expect(Math.max(...gaps)).toBeGreaterThanOrEqual(1500)
    // a burst: more messages in one snapshot than the paced rate allows in that time, as in-flight sends landing together
    const bursts = sms.slice(1).filter((e, i) => e.event.sent - sms[i]!.event.sent >= 60 && e.at - sms[i]!.at <= 300)
    expect(bursts.length).toBeGreaterThanOrEqual(1)
    // the pause
    const paused = sms.findIndex((e) => e.event.paused)
    expect(paused).toBeGreaterThanOrEqual(0)
    const resumed = sms.findIndex((e, i) => i > paused && !e.event.paused)
    expect(resumed).toBeGreaterThan(paused) // and it ends, before the run does
    expect(sms.slice(resumed).some((e) => e.event.paused)).toBe(false)
    expect(sms.length).toBeGreaterThan(resumed + 3)
  })

  it('both channels end done at their total', () => {
    const v = newLiveView()
    for (const { event } of LIVE_SCRIPT) applyLiveEvent(v, event)
    expect(v.sms).toEqual({ sent: LIVE_TOTALS.sms, paused: false, done: true })
    expect(v.email).toEqual({ sent: LIVE_TOTALS.email, paused: false, done: true })
  })

  it('applyLiveEvent sets one channel and leaves the other alone', () => {
    const v = newLiveView()
    const e: LiveEvent = { channel: 'email', sent: 40, paused: true }
    applyLiveEvent(v, e)
    expect(v.email).toEqual({ sent: 40, paused: true, done: false })
    expect(v.sms).toEqual({ sent: 0, paused: false, done: false })
  })

  it('is in time order', () => {
    const times = LIVE_SCRIPT.map((e) => e.at)
    expect(times).toEqual([...times].sort((a, b) => a - b))
  })
})
