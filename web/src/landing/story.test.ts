// FE8 row 1: the scroll mapping. A pure function from how far the pinned story has been scrolled
// (0 to 1) to what the story shows: which rule chip is punched in, how many checks have passed,
// which cues have fired (the tapes printing, the signature, the send run), which scene is on stage
// and how it is fading. Nothing here touches the DOM or a clock, so every sweep below is exact.
import { describe, expect, it } from 'vitest'
import { EXAMPLE } from './example'
import { EVENTS, finalState, layersAt, nextFired, progressOf, SCENE_EDGES, SCENE_START, sceneAt, scrollTopFor, stackFired, STORY_LENGTH, stateFrom, storyAt, type EventId } from './story'

const sweep = (steps = 1000) => Array.from({ length: steps + 1 }, (_, i) => i / steps)
const S = (p: number) => p * STORY_LENGTH
const at = (id: EventId) => EVENTS.find((e) => e.id === id)!.at
const order = ['pending', 'running', 'done'] as const

describe('the rule chips punch in one at a time, in rule order (the audience narrows in three steps, then consent)', () => {
  it('none at the top of the page, all four at the end, and the audience is the example\'s level for the chips lit', () => {
    expect(storyAt(0).chipsLit).toBe(0)
    expect(storyAt(1).chipsLit).toBe(4)
    for (const p of sweep()) {
      const s = storyAt(p)
      expect(s.audience).toBe(EXAMPLE.levels[s.chipsLit])
    }
    expect(storyAt(0).audience).toBe(EXAMPLE.population)
    expect(storyAt(1).audience).toBe(EXAMPLE.audience.people)
  })

  it('goes 0, 1, 2, 3, 4 without skipping or going back as the page is scrolled down', () => {
    const seen: number[] = []
    for (const p of sweep()) {
      const n = storyAt(p).chipsLit
      if (seen[seen.length - 1] !== n) seen.push(n)
    }
    expect(seen).toEqual([0, 1, 2, 3, 4])
  })

  it('each chip lands at its own place in scene 2, after the scene has come on stage and the schema has been read', () => {
    const levels = (['level-1', 'level-2', 'level-3', 'level-4'] as const).map(at)
    expect([...levels].sort((a, b) => a - b)).toEqual(levels)
    expect(levels[0]).toBeGreaterThan(SCENE_START[2])
    expect(levels[0]).toBeGreaterThan(at('schema-done'))
    expect(levels[3]).toBeLessThan(SCENE_START[3])
  })

  it('the channel split is shown only when the consent chip (the fourth) is in', () => {
    for (const p of sweep(200)) {
      const s = storyAt(p)
      expect(s.split).toBe(s.chipsLit === 4)
    }
  })

  it('scrolling back up un-punches the chips (they follow the scroll, they are not played once)', () => {
    expect(storyAt(1.3 / STORY_LENGTH).chipsLit).toBe(3)
    expect(storyAt(1.1 / STORY_LENGTH).chipsLit).toBe(1)
  })
})

describe('the routing slip rows go pending, running, done, one tool call after the other', () => {
  it('never skip a state or go back as the page is scrolled down, and end done', () => {
    const rank = (r: string) => order.indexOf(r as never)
    let last = { schema: 0, count: 0, sample: 0, propose: 0 }
    for (const p of sweep()) {
      const s = storyAt(p)
      const now = { schema: rank(s.slip.schema), count: rank(s.slip.count), sample: rank(s.slip.sample), propose: rank(s.propose) }
      for (const k of ['schema', 'count', 'sample', 'propose'] as const) expect(now[k], k).toBeGreaterThanOrEqual(last[k])
      last = now
    }
    const end = storyAt(1)
    expect([end.slip.schema, end.slip.count, end.slip.sample, end.propose]).toEqual(['done', 'done', 'done', 'done'])
  })

  it('the tool calls happen in the order of the slip: schema, count, sample', () => {
    expect(at('schema-done')).toBeLessThan(at('level-4'))
    expect(at('level-4')).toBeLessThan(at('sample-run'))
    expect(at('sample-run')).toBeLessThan(at('sample-done'))
  })

  it('the count is running while the chips are punched in, and done when the last chip lands', () => {
    const mid = stateFrom(firedUpTo('level-2'))
    expect(mid.slip.count).toBe('running')
    expect(stateFrom(firedUpTo('level-4')).slip.count).toBe('done')
  })
})

describe('scene 3: the copy prints, then its checks pass one by one', () => {
  it('the tapes start printing in order, SMS then email, and only after the scene is on stage', () => {
    expect(at('print-sms')).toBeGreaterThan(SCENE_START[3])
    expect(at('print-email')).toBeGreaterThanOrEqual(at('print-sms'))
    expect(storyAt(0).printSms).toBe(false)
    expect(storyAt(1).printSms && storyAt(1).printEmail).toBe(true)
  })

  it('checks go from none to four, one at a time, after the print has begun', () => {
    let last = 0
    for (const p of sweep()) {
      const n = storyAt(p).checks
      expect(n).toBeGreaterThanOrEqual(last)
      expect(n - last).toBeLessThanOrEqual(1)
      last = n
    }
    expect(last).toBe(4)
    expect(at('check-1')).toBeGreaterThan(at('print-email'))
  })

  it('the proposal is running while it prints and done when the last check has passed', () => {
    expect(stateFrom(firedUpTo('print-sms')).propose).toBe('running')
    expect(stateFrom(firedUpTo('check-3')).propose).toBe('running')
    expect(stateFrom(firedUpTo('check-4')).propose).toBe('done')
  })
})

describe('scenes 4 and 5: the signature, the stamp and the send are cued once each, in order', () => {
  it('sign comes after the copy is checked, and send after the sign-off', () => {
    expect(at('sign')).toBeGreaterThan(at('check-4'))
    expect(at('send')).toBeGreaterThan(at('sign'))
    expect(at('sign')).toBeGreaterThan(SCENE_START[4])
    expect(at('send')).toBeGreaterThan(SCENE_START[5])
  })

  it('the stamp is not shown at the top, and is at the end', () => {
    expect(storyAt(0).sign).toBe(false)
    expect(storyAt(1).sign).toBe(true)
    expect(storyAt(1).send).toBe(true)
    expect(storyAt(3.1 / STORY_LENGTH).sign).toBe(false)
  })

  it('the end of the scroll is the final state, the one shown under reduced motion', () => {
    expect(finalState()).toEqual(stateFrom(new Set(EVENTS.map((e) => e.id))))
    const { progress: _p, S: _S, scene: _sc, sceneProgress: _w, ...end } = storyAt(1)
    expect(end).toEqual(finalState())
    expect(finalState()).toMatchObject({ chipsLit: 4, checks: 4, sign: true, send: true, printSms: true, printEmail: true })
  })
})

describe('a cue is not taken back by a little scroll the other way (the mock\'s re-arming)', () => {
  const sendAt = at('send')

  it('a cue fires when its threshold is passed, once', () => {
    expect(nextFired(new Set(), sendAt - 0.01).has('send')).toBe(false)
    const fired = nextFired(new Set(), sendAt + 0.01)
    expect(fired.has('send')).toBe(true)
    expect(nextFired(fired, sendAt + 0.5).has('send')).toBe(true)
  })

  it('stays fired when the scroll goes back within the scene, so the run is not restarted by a nudge', () => {
    const fired = nextFired(new Set(), sendAt + 0.2)
    expect(nextFired(fired, sendAt - 0.05).has('send')).toBe(true)
    expect(nextFired(fired, SCENE_START[5] + 0.01).has('send')).toBe(true)
  })

  it('is re-armed when the scroll goes back above the scene, and fires again on the way down', () => {
    const fired = nextFired(new Set(), sendAt + 0.2)
    const above = nextFired(fired, SCENE_START[5] - 0.03)
    expect(above.has('send')).toBe(false)
    expect(nextFired(above, sendAt + 0.01).has('send')).toBe(true)
  })

  it('the other events follow the scroll exactly (a chip is out again when the scroll goes back above it)', () => {
    const fired = nextFired(new Set(), at('level-3') + 0.01)
    expect(stateFrom(fired).chipsLit).toBe(3)
    expect(stateFrom(nextFired(fired, at('level-3') - 0.01)).chipsLit).toBe(2)
  })

  it('a first visit with no history is the stateless mapping', () => {
    for (const p of sweep(100)) expect(nextFired(new Set(), S(p))).toEqual(new Set(EVENTS.filter((e) => S(p) >= e.at).map((e) => e.id)))
    expect(stateFrom(nextFired(new Set(), 5)).sign).toBe(true)
  })
})

describe('without a pinned stage (narrow screens), each scene plays on its own clock once it is entered', () => {
  it('nothing has happened in a scene that was not entered', () => {
    expect(stackFired({})).toEqual(new Set())
  })

  it('a scene plays its events at their own seconds, and only its own', () => {
    expect([...stackFired({ 2: 0.1 })]).toEqual(['schema-run'])
    expect(stateFrom(stackFired({ 2: 0 })).chipsLit).toBe(0)
    expect(stateFrom(stackFired({ 2: 3.2 })).chipsLit).toBe(4)
    expect(stateFrom(stackFired({ 2: 3.2 })).checks).toBe(0)
    expect(stateFrom(stackFired({ 3: 3 })).checks).toBe(4)
  })

  it('every event has a second, the seconds are in order within a scene, and the last scene event is under four seconds', () => {
    for (const scene of [2, 3, 4, 5] as const) {
      const ts = EVENTS.filter((e) => e.scene === scene).map((e) => e.t)
      expect([...ts].sort((a, b) => a - b)).toEqual(ts)
      expect(Math.max(...ts)).toBeLessThan(4)
    }
  })
})

describe('which scene is on stage, and how far through it', () => {
  it('the five scenes cover the scroll in order, and each has a 0 to 1 progress of its own', () => {
    expect(SCENE_EDGES).toHaveLength(6)
    expect(SCENE_EDGES[0]).toBe(0)
    expect(SCENE_EDGES[5]).toBe(STORY_LENGTH)
    expect(sceneAt(0)).toEqual({ scene: 1, within: 0 })
    expect(sceneAt(1).scene).toBe(5)
    expect(sceneAt(1).within).toBe(1)
    let last = 1
    for (const p of sweep()) {
      const { scene, within } = sceneAt(p)
      expect(scene).toBeGreaterThanOrEqual(last)
      expect(within).toBeGreaterThanOrEqual(0)
      expect(within).toBeLessThanOrEqual(1)
      last = scene
    }
    expect(last).toBe(5)
  })

  it('storyAt reports the scene and its progress', () => {
    const s = storyAt(2.4 / STORY_LENGTH)
    expect(s.scene).toBe(3)
    expect(s.sceneProgress).toBeGreaterThan(0)
    expect(s.sceneProgress).toBeLessThan(1)
    expect(s.S).toBeCloseTo(2.4)
  })

  it('a scene\'s cues belong to it: scene 2 owns the chips, 3 the tapes, 4 the sign, 5 the send', () => {
    for (const e of EVENTS) {
      const own = { 2: ['schema-run', 'schema-done', 'level-1', 'level-2', 'level-3', 'level-4', 'sample-run', 'sample-done'], 3: ['print-sms', 'print-email', 'check-1', 'check-2', 'check-3', 'check-4'], 4: ['sign'], 5: ['send'] }[e.scene]
      expect(own).toContain(e.id)
      expect(e.at).toBeGreaterThan(SCENE_START[e.scene])
    }
  })
})

describe('the scenes fade over one another as the page is scrolled', () => {
  const alphas = (s: number) => layersAt(s).scenes.map((x) => Math.round(x.alpha * 1000) / 1000)

  it('one scene at a time on its plateau, the others hidden', () => {
    expect(alphas(0)).toEqual([1, 0, 0, 0, 0])
    expect(alphas(1.0)).toEqual([0, 1, 0, 0, 0])
    expect(alphas(2.4)).toEqual([0, 0, 1, 0, 0])
    expect(alphas(3.4)).toEqual([0, 0, 0, 1, 0])
    expect(alphas(4.5)).toEqual([0, 0, 0, 0, 1])
    expect(alphas(5)).toEqual([0, 0, 0, 0, 1])
  })

  it('never more than two scenes at once, and only neighbours', () => {
    for (const p of sweep(2000)) {
      const a = layersAt(S(p)).scenes.map((x) => x.alpha)
      const on = a.map((v, i) => (v > 0 ? i : -1)).filter((i) => i >= 0)
      expect(on.length).toBeLessThanOrEqual(2)
      if (on.length === 2) expect(on[1]! - on[0]!).toBe(1)
      for (const v of a) {
        expect(v).toBeGreaterThanOrEqual(0)
        expect(v).toBeLessThanOrEqual(1)
      }
    }
  })

  it('a caption rises into place as its scene comes in and lifts away as it leaves, and rests at zero between', () => {
    const cap = (s: number, i: number) => layersAt(s).scenes[i]!.capY
    expect(cap(1.2, 1)).toBeCloseTo(0, 5)
    expect(cap(0.78, 1)).toBeGreaterThan(30)
    expect(cap(1.0, 1)).toBeGreaterThan(0)
    expect(cap(1.0, 1)).toBeLessThan(cap(0.8, 1))
    expect(cap(1.84, 1)).toBeLessThan(1)
    expect(cap(2.04, 1)).toBeCloseTo(-44, 5)
    expect(cap(0, 0)).toBe(0)
  })

  it('the copy panels rise out of the haze for scene 3 and tip away after it', () => {
    const p = (s: number) => layersAt(s).panels
    expect(p(1.0).sms.alpha).toBe(0)
    expect(p(1.0).sms.y).toBeGreaterThan(100)
    expect(p(2.5).sms).toMatchObject({ alpha: 1, y: 0, z: 0, rotX: 2, rotY: -6 })
    expect(p(2.5).email).toMatchObject({ alpha: 1, y: 0, z: 0, rotX: 2, rotY: 5 })
    expect(p(3.0).sms.rotX).toBeLessThan(0)
    expect(p(3.0).sms.alpha).toBe(1)
  })

  it('the brief lifts as scene 1 ends; the "scroll to run it" cue is gone after the first nudge', () => {
    expect(layersAt(0).brief).toEqual({ y: 0, scale: 1 })
    expect(layersAt(1).brief.y).toBeCloseTo(-70, 5)
    expect(layersAt(1).brief.scale).toBeCloseTo(0.97, 5)
    expect(layersAt(0).cue).toBe(1)
    expect(layersAt(0.5).cue).toBe(0)
  })

  it('the rail lights the scene on stage and fills with the scroll', () => {
    expect(layersAt(0).rail).toEqual({ index: 0, fill: 0 })
    expect(layersAt(5).rail).toEqual({ index: 4, fill: 1 })
    for (const p of sweep(500)) {
      expect(layersAt(S(p)).rail.index + 1).toBe(sceneAt(p).scene)
      expect(layersAt(S(p)).rail.fill).toBeCloseTo(p, 8)
    }
  })

  it('the haze drifts with the scroll, slowly', () => {
    expect(layersAt(0).hazeA.yPercent).toBe(0)
    expect(layersAt(5).hazeA.yPercent).toBeCloseTo(-9, 5)
    expect(layersAt(5).hazeB).toEqual({ yPercent: expect.closeTo(7, 5), xPercent: expect.closeTo(-4, 5) })
  })
})

describe('progress along the pinned story', () => {
  const g = { top: 0, height: 6400, viewport: 1000 }

  it('is 0 when the story has not started to scroll past, and 1 when its last screen is pinned', () => {
    expect(progressOf({ ...g, top: 300 })).toBe(0)
    expect(progressOf({ ...g, top: 0 })).toBe(0)
    expect(progressOf({ ...g, top: -5400 })).toBe(1)
    expect(progressOf({ ...g, top: -9000 })).toBe(1)
  })

  it('moves evenly in between', () => {
    expect(progressOf({ ...g, top: -2700 })).toBeCloseTo(0.5, 8)
    expect(progressOf({ ...g, top: -540 })).toBeCloseTo(0.1, 8)
  })

  it('is 0 for a story that is not taller than the viewport (nothing to scroll through)', () => {
    expect(progressOf({ top: -50, height: 800, viewport: 900 })).toBe(0)
  })

  it('the scroll position of a scene is the inverse of progress', () => {
    const scrollY = 3000
    const top = -scrollY
    for (const s of [0.2, 1.62, 2.72, 3.62, 4.2]) {
      const y = scrollTopFor(s, { top, height: g.height, viewport: g.viewport }, scrollY)
      const newTop = top + (scrollY - y)
      expect(progressOf({ top: newTop, height: g.height, viewport: g.viewport }) * STORY_LENGTH).toBeCloseTo(s, 6)
    }
  })
})

function firedUpTo(id: EventId): Set<EventId> {
  const upTo = at(id)
  return new Set(EVENTS.filter((e) => e.at <= upTo).map((e) => e.id))
}
