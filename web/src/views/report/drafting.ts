import type { ComposeEnd, ComposeRun } from '@/api'
import { format } from '@/motion'
import { durationText } from './figures'
import { m } from './messages'

// How the campaign was drafted (D-018, "how we verify AI output" made visible): the record of each compose run, which
// holds numbers and codes and nothing that was said. Every proposal is validated by the backend before it is saved,
// so the number of repairs is how often Claude's output had to be sent back.

export interface DraftRow {
  key: string
  kind: string
  end: string
  turns: number
  repairs: number
  input: number
  output: number
  cacheRead: number
  cacheWrite: number
  duration: string
  /** RFC 3339: the screen writes it as a clock time. */
  startedAt: string
  by: string
}

export interface Drafting {
  rows: DraftRow[]
  sentence: string
  totals: string
}

const KIND = (k: ComposeRun['kind']): string => m().kind[k]
const END = (e: Exclude<ComposeEnd, 'failed'>): string => m().end[e]

function endOf(run: ComposeRun): string {
  if (run.end !== 'failed') return END(run.end)
  return run.failure_code ? m().failedCode(run.failure_code) : m().failed
}

/** The runs oldest first, so it reads as the story of the draft; null for a campaign nobody asked Claude about. */
export function draftingOf(runs: readonly ComposeRun[]): Drafting | null {
  if (runs.length === 0) return null
  // The server lists them newest first.
  const rows = [...runs].reverse().map(
    (r, i): DraftRow => ({
      key: `${i}-${r.started_at}`,
      kind: KIND(r.kind),
      end: endOf(r),
      turns: r.turns,
      repairs: r.repairs,
      input: r.tokens.input,
      output: r.tokens.output,
      cacheRead: r.tokens.cache_read,
      cacheWrite: r.tokens.cache_write,
      duration: durationText(Date.parse(r.finished_at) - Date.parse(r.started_at)),
      startedAt: r.started_at,
      by: r.user,
    }),
  )
  const sum = (pick: (r: DraftRow) => number): number => rows.reduce((n, r) => n + pick(r), 0)
  const repairs = sum((r) => r.repairs)
  const needed = repairs === 0 ? m().noRepairs : m().repairsNeeded(repairs)
  return {
    rows,
    sentence: m().validated(needed),
    totals: m().draftTotals(m().n.run(rows.length), m().n.turn(sum((r) => r.turns)), format(sum((r) => r.input)), format(sum((r) => r.output)), format(sum((r) => r.cacheRead))),
  }
}
