// The scroll mapping of the landing story: a pure function from how far the pinned story has
// been scrolled to what the story shows. It is the mock's choreography (docs/design/final/landing.html,
// its scene table and its GSAP timeline) with the numbers kept and the library gone (D-019): the
// same thresholds, the same fades, the same tilt of the copy panels.
//
// The unit is S, in scenes: the pinned stage is five scenes long, so progress p (0 to 1 over the
// pinned section) is S = 5p. Two kinds of events sit on S.
//  - scrub events follow the scroll exactly: a chip is in while the scroll is past it and out
//    again when the scroll comes back above it, as a scrubbed film would be.
//  - cue events start something that takes its own time (a tape printing, a signature, the send).
//    They fire once going down and are not taken back by a nudge the other way, or a twelve-second
//    run would restart on every wobble of a trackpad; they re-arm when the scroll goes back above
//    their scene (the mock's `sc.start - 0.02`).
// What a cue then plays is run.ts's (and the components') business; this module is DOM-free.
import { EXAMPLE } from './example'

/** The pinned stage's length in scenes. */
export const STORY_LENGTH = 5

/** Where each scene's caption takes over the rail (S): the story is in scene i between edge i and i+1. */
export const SCENE_EDGES: readonly number[] = [0, 0.7, 1.9, 2.93, 3.88, STORY_LENGTH]

/** Where a scene comes on stage (S): its cues are re-armed above this. */
export const SCENE_START = { 2: 0.78, 3: 1.96, 4: 3.0, 5: 3.94 } as const

/** How far above its start a scene must be scrolled for its cues to re-arm. */
const REARM_MARGIN = 0.02

export type EventId =
  | 'schema-run'
  | 'schema-done'
  | 'level-1'
  | 'level-2'
  | 'level-3'
  | 'level-4'
  | 'sample-run'
  | 'sample-done'
  | 'print-sms'
  | 'print-email'
  | 'check-1'
  | 'check-2'
  | 'check-3'
  | 'check-4'
  | 'sign'
  | 'send'

export interface StoryEvent {
  id: EventId
  scene: 2 | 3 | 4 | 5
  /** The scroll position it fires at (S, pinned stage). */
  at: number
  /** Seconds after its scene is entered that it fires (narrow screens, where nothing is pinned). */
  t: number
  kind: 'scrub' | 'cue'
}

const ev = (id: EventId, scene: StoryEvent['scene'], at: number, t: number, kind: StoryEvent['kind'] = 'scrub'): StoryEvent => ({ id, scene, at, t, kind })

export const EVENTS: readonly StoryEvent[] = [
  // Scene 2, the audience: Claude reads the schema, counts while the rule's chips are punched in one by one, then samples.
  ev('schema-run', 2, 0.86, 0.1),
  ev('schema-done', 2, 0.95, 0.45),
  ev('level-1', 2, 1.02, 0.8),
  ev('level-2', 2, 1.14, 1.3),
  ev('level-3', 2, 1.26, 1.8),
  ev('level-4', 2, 1.38, 2.3),
  ev('sample-run', 2, 1.47, 2.8),
  ev('sample-done', 2, 1.55, 3.15),
  // Scene 3, the copy: the tapes print, then the checks on Claude's output pass one by one.
  ev('print-sms', 3, 2.08, 0.15, 'cue'),
  ev('print-email', 3, 2.17, 0.6, 'cue'),
  ev('check-1', 3, 2.42, 2.2),
  ev('check-2', 3, 2.48, 2.45),
  ev('check-3', 3, 2.54, 2.7),
  ev('check-4', 3, 2.6, 2.95),
  // Scene 4, the sign-off: the signature, then the stamp. Scene 5, the send.
  ev('sign', 4, 3.2, 0.35, 'cue'),
  ev('send', 5, 4.07, 0.35, 'cue'),
]

export type RowState = 'pending' | 'running' | 'done'

export interface StoryState {
  /** How many of the rule's four chips are punched in. */
  chipsLit: 0 | 1 | 2 | 3 | 4
  /** The people the rule reaches with those chips. */
  audience: number
  /** The audience is shown split by channel (the consent chip is in). */
  split: boolean
  /** Scene 2's routing slip. */
  slip: { schema: RowState; count: RowState; sample: RowState }
  /** Scene 3's routing slip (the one call that writes the copy). */
  propose: RowState
  /** The checks on the copy that have passed, 0 to 4. */
  checks: number
  /** The tapes have started printing. */
  printSms: boolean
  printEmail: boolean
  /** The person has started to sign: the signature, then the stamp. */
  sign: boolean
  /** The send has started. */
  send: boolean
}

export interface StoryAt extends StoryState {
  progress: number
  /** Position in scenes. */
  S: number
  scene: 1 | 2 | 3 | 4 | 5
  /** How far through that scene, 0 to 1. */
  sceneProgress: number
}

export function sceneAt(progress: number): { scene: 1 | 2 | 3 | 4 | 5; within: number } {
  const S = clamp(progress, 0, 1) * STORY_LENGTH
  let i = 0
  while (i < SCENE_EDGES.length - 2 && S >= SCENE_EDGES[i + 1]!) i++
  const from = SCENE_EDGES[i]!
  const to = SCENE_EDGES[i + 1]!
  return { scene: (i + 1) as 1 | 2 | 3 | 4 | 5, within: clamp((S - from) / (to - from), 0, 1) }
}

/**
 * The events that have fired with the scroll at S, given the ones that had before. A scrub event
 * is fired exactly while S is past it. A cue is fired when S passes it, stays fired while the
 * scroll is back within its scene, and is re-armed above the scene. With no history it is the
 * plain "everything S has passed".
 */
export function nextFired(prev: ReadonlySet<EventId>, S: number): Set<EventId> {
  const out = new Set<EventId>()
  for (const e of EVENTS) {
    if (e.kind === 'scrub') {
      if (S >= e.at) out.add(e.id)
    } else if (S >= SCENE_START[e.scene] - REARM_MARGIN && (S >= e.at || prev.has(e.id))) out.add(e.id)
  }
  return out
}

/** Without a pinned stage: the events of every scene that has been entered, at their own seconds. `entered[scene]` is the seconds since it came into view. */
export function stackFired(entered: Readonly<Partial<Record<2 | 3 | 4 | 5, number>>>): Set<EventId> {
  const out = new Set<EventId>()
  for (const e of EVENTS) {
    const seconds = entered[e.scene]
    if (seconds !== undefined && seconds >= e.t) out.add(e.id)
  }
  return out
}

/** What the story shows once these events have fired. */
export function stateFrom(fired: ReadonlySet<EventId>): StoryState {
  const has = (id: EventId) => fired.has(id)
  const chipsLit = (['level-1', 'level-2', 'level-3', 'level-4'] as const).filter(has).length as StoryState['chipsLit']
  const row = (run: EventId, done: EventId): RowState => (has(done) ? 'done' : has(run) ? 'running' : 'pending')
  return {
    chipsLit,
    audience: EXAMPLE.levels[chipsLit]!,
    split: chipsLit === 4,
    // The count call runs from the moment the schema is read until the last chip has narrowed the audience.
    slip: { schema: row('schema-run', 'schema-done'), count: row('schema-done', 'level-4'), sample: row('sample-run', 'sample-done') },
    propose: row('print-sms', 'check-4'),
    checks: (['check-1', 'check-2', 'check-3', 'check-4'] as const).filter(has).length,
    printSms: has('print-sms'),
    printEmail: has('print-email'),
    sign: has('sign'),
    send: has('send'),
  }
}

/** The finished story: what reduced motion shows, and what the end of the scroll is. */
export function finalState(): StoryState {
  return stateFrom(new Set(EVENTS.map((e) => e.id)))
}

/** The story at a scroll position with no history. */
export function storyAt(progress: number): StoryAt {
  const p = clamp(progress, 0, 1)
  const S = p * STORY_LENGTH
  const { scene, within } = sceneAt(p)
  return { ...stateFrom(nextFired(new Set(), S)), progress: p, S, scene, sceneProgress: within }
}

// ---------------------------------------------------------------- the stage's layers

export interface Panel {
  rotX: number
  rotY: number
  y: number
  z: number
  alpha: number
}

export interface Layers {
  /** Scene 1 to 5: how visible it is, and how far its caption is from rest (px). */
  scenes: Array<{ alpha: number; capY: number }>
  brief: { y: number; scale: number }
  /** The "scroll to run it" cue. */
  cue: number
  panels: { sms: Panel; email: Panel }
  sheet: { y: number; rotX: number }
  meter: { y: number }
  hazeA: { yPercent: number }
  hazeB: { yPercent: number; xPercent: number }
  rail: { index: number; fill: number }
}

const clamp = (v: number, a: number, b: number): number => (v < a ? a : v > b ? b : v)
const lerp = (a: number, b: number, t: number): number => a + (b - a) * t
/** Progress of a tween that starts at `start` and lasts `dur`, in scenes. */
const seg = (S: number, start: number, dur: number): number => clamp((S - start) / dur, 0, 1)
// GSAP's power1.in / power2.out, which the mock's timeline uses.
const easeIn = (t: number): number => t * t
const easeOut = (t: number): number => 1 - Math.pow(1 - t, 3)

// When each scene fades in and out (S). The fade is 0.16 long; the caption rises over 0.3 and lifts over 0.24, starting 0.04 before the fade.
const WINDOWS: ReadonlyArray<{ in: number | null; out: number | null }> = [
  { in: null, out: 0.64 },
  { in: 0.78, out: 1.84 },
  { in: 1.96, out: 2.86 },
  { in: 3.0, out: 3.82 },
  { in: 3.94, out: null },
]
const FADE = 0.16

function scene(S: number, w: { in: number | null; out: number | null }): { alpha: number; capY: number } {
  const alpha = (w.in === null ? 1 : seg(S, w.in, FADE)) * (w.out === null ? 1 : 1 - seg(S, w.out, FADE))
  const rise = w.in === null ? 0 : 44 * (1 - easeOut(seg(S, w.in, 0.3)))
  const lift = w.out === null ? 0 : -44 * easeIn(seg(S, w.out - 0.04, 0.24))
  return { alpha, capY: w.out !== null && S >= w.out - 0.04 ? lift : rise }
}

// The copy panels rise out of the haze like screens tilting up, settle leaning back, and tip away.
function panel(S: number, a: { in: number; out: number; from: Panel; rest: Panel; away: { rotX: number; y: number; z: number } }): Panel {
  if (S < a.out) {
    const t = easeOut(seg(S, a.in, a.out === 2.82 ? 0.32 : 0.34))
    return { rotX: lerp(a.from.rotX, a.rest.rotX, t), rotY: lerp(a.from.rotY, a.rest.rotY, t), y: lerp(a.from.y, a.rest.y, t), z: lerp(a.from.z, a.rest.z, t), alpha: lerp(a.from.alpha, a.rest.alpha, t) }
  }
  const t = easeIn(seg(S, a.out, 0.24))
  return { ...a.rest, rotX: lerp(a.rest.rotX, a.away.rotX, t), y: lerp(a.rest.y, a.away.y, t), z: lerp(a.rest.z, a.away.z, t) }
}

export function layersAt(S: number): Layers {
  const s = clamp(S, 0, STORY_LENGTH)
  const idx = SCENE_EDGES.findIndex((edge, i) => i < SCENE_EDGES.length - 1 && s < SCENE_EDGES[i + 1]!)
  return {
    scenes: WINDOWS.map((w) => scene(s, w)),
    brief: { y: lerp(0, -70, easeIn(seg(s, 0.5, 0.3))), scale: lerp(1, 0.97, easeIn(seg(s, 0.5, 0.3))) },
    cue: 1 - seg(s, 0.05, 0.1),
    panels: {
      sms: panel(s, { in: 1.98, out: 2.82, from: { rotX: 62, rotY: -16, y: 190, z: -320, alpha: 0 }, rest: { rotX: 2, rotY: -6, y: 0, z: 0, alpha: 1 }, away: { rotX: -28, y: -90, z: -220 } }),
      email: panel(s, { in: 2.04, out: 2.84, from: { rotX: 62, rotY: 14, y: 230, z: -380, alpha: 0 }, rest: { rotX: 2, rotY: 5, y: 0, z: 0, alpha: 1 }, away: { rotX: -28, y: -60, z: -260 } }),
    },
    sheet: { y: lerp(70, 0, easeOut(seg(s, 3.0, 0.3))), rotX: lerp(10, 0, easeOut(seg(s, 3.0, 0.3))) },
    meter: { y: lerp(40, 0, easeOut(seg(s, 3.94, 0.3))) },
    hazeA: { yPercent: lerp(0, -9, s / STORY_LENGTH) },
    hazeB: { yPercent: lerp(0, 7, s / STORY_LENGTH), xPercent: lerp(0, -4, s / STORY_LENGTH) },
    rail: { index: idx === -1 ? SCENE_EDGES.length - 2 : idx, fill: s / STORY_LENGTH },
  }
}

// ---------------------------------------------------------------- scroll geometry

export interface StoryGeometry {
  /** The story section's top edge relative to the viewport (getBoundingClientRect().top). */
  top: number
  /** The story section's height: the scroll length plus one pinned screen. */
  height: number
  /** The viewport's height. */
  viewport: number
}

/** 0 until the story's top reaches the top of the viewport, 1 when its last screen is pinned. */
export function progressOf(g: StoryGeometry): number {
  const span = g.height - g.viewport
  // `|| 0`: a story exactly at the top has -0, which is a progress of nothing but is not 0 to Object.is.
  return span > 0 ? clamp(-g.top / span, 0, 1) || 0 : 0
}

/** The window scroll offset that puts the story at S, given where it is now. */
export function scrollTopFor(S: number, g: StoryGeometry, scrollY: number): number {
  const span = Math.max(0, g.height - g.viewport)
  return scrollY + g.top + (clamp(S, 0, STORY_LENGTH) / STORY_LENGTH) * span
}
