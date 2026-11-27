// The signature pad draws what a pointer draws (the approved mock's pad): a smooth path whose control
// points are the pointer's, passing through the middles between them.

export type Point = readonly [number, number]

const at = (n: number) => n.toFixed(1)

/** An SVG path for one stroke. A press that never moved is a dot. */
export function strokePath(points: readonly Point[]): string {
  const first = points[0]
  if (!first) return ''
  if (points.length < 2) return `M${first[0]} ${first[1]}l.1 .1`
  let d = `M${at(first[0])} ${at(first[1])}`
  for (let i = 1; i < points.length - 1; i++) {
    const p = points[i]!
    const next = points[i + 1]!
    d += `Q${at(p[0])} ${at(p[1])} ${at((p[0] + next[0]) / 2)} ${at((p[1] + next[1]) / 2)}`
  }
  const last = points[points.length - 1]!
  return `${d}L${at(last[0])} ${at(last[1])}`
}
