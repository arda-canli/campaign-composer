// Where the audience cloud sits on the stage as the story scrolls. The mock moved its 2D plane
// between five boxes of the layout (behind the brief, beside the rule, under the copy, left of the
// sign-off, under the send); the three.js disc moves between the same five places, with the same
// keyframes and the same smoothstep between them. Placements are fractions of the stage, so the
// cloud follows the layout at any window size; worldFor turns one into the scene's coordinates.
import { STORY_LENGTH } from './story'

/** A place for the disc on the stage. cx, cy: its centre (0,0 is the top left); r: its radius as a fraction of the stage's width; dim: how much the unlit ground shows. */
export interface Placement {
  cx: number
  cy: number
  r: number
  dim: number
  /** How far the disc is tipped toward the viewer, radians (0 is edge-on). */
  tilt: number
}

/** The camera: a vertical field of view in degrees, and its distance from the disc's centre. */
export const FOV = 32
export const DISTANCE = 6

// A wide disc low on the stage, so only its far half shows behind the hero.
const HERO: Placement = { cx: 0.5, cy: 0.98, r: 0.62, dim: 1, tilt: 0.62 }
// The right half, where scene 2's count and legend sit over it.
const AUDIENCE: Placement = { cx: 0.7, cy: 0.5, r: 0.25, dim: 1, tilt: 0.62 }
// Under the two copy panels, dimmer: the text needs the room.
const COPY: Placement = { cx: 0.62, cy: 0.9, r: 0.38, dim: 0.5, tilt: 0.62 }
// Lower left, under the sign-off's log, where the audience is ringed.
const SIGN: Placement = { cx: 0.2, cy: 0.72, r: 0.15, dim: 0.95, tilt: 0.62 }
// Along the bottom, under the belts, dim: the audience leaves from here, and the log's words are over it.
const SEND: Placement = { cx: 0.52, cy: 0.98, r: 0.26, dim: 0.3, tilt: 0.62 }

// Scroll position (S) and place, as the mock's camera keyframes: a scene holds its place, and
// the move to the next takes the gap between two keys.
const KEYS: ReadonlyArray<readonly [number, Placement]> = [
  [0, HERO],
  [0.6, HERO],
  [0.88, AUDIENCE],
  [1.86, AUDIENCE],
  [2.02, COPY],
  [2.86, COPY],
  [3.02, SIGN],
  [3.8, SIGN],
  [3.98, SEND],
  [STORY_LENGTH, SEND],
]

const smooth = (v: number): number => {
  const t = v < 0 ? 0 : v > 1 ? 1 : v
  return t * t * (3 - 2 * t)
}
const lerp = (a: number, b: number, t: number): number => a + (b - a) * t

export function placementAt(S: number): Placement {
  let k = 0
  while (k < KEYS.length - 2 && S > KEYS[k + 1]![0]) k++
  const [s0, a] = KEYS[k]!
  const [s1, b] = KEYS[k + 1]!
  const u = smooth((S - s0) / (s1 - s0))
  return { cx: lerp(a.cx, b.cx, u), cy: lerp(a.cy, b.cy, u), r: lerp(a.r, b.r, u), dim: lerp(a.dim, b.dim, u), tilt: lerp(a.tilt, b.tilt, u) }
}

/** The disc's centre and radius in world units, for a camera at DISTANCE looking at the origin through a stage of this width/height. */
export function worldFor(p: Placement, aspect: number): { x: number; y: number; scale: number } {
  const height = 2 * DISTANCE * Math.tan((FOV * Math.PI) / 360)
  const width = height * aspect
  return { x: (p.cx - 0.5) * width, y: (0.5 - p.cy) * height, scale: p.r * width }
}
