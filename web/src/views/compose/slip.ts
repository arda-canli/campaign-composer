import { format, type SlipRow } from '@/motion'
import type { RunView } from '@/stores/composeRun'
import { locale } from '@/i18n'
import { m } from './messages'
import { whoName, type Who } from './voice'

/**
 * How many model turns a run may take (composer.Budgets.MaxTurns). The stream numbers the tool calls
 * and the turn they came in, but not the budget, so this is a copy of the server's default. One
 * turn can make several calls, so the slip's head counts both: calls, and turns against this.
 */
export const MAX_TURNS = 8

/**
 * The rows of the slip as the screen draws them: the server's rows, with the size of an audience
 * added to the row of the count that found it ("... · 1,285 people"). The number is the audience
 * event's, which the server sends the moment that call is done.
 *
 * `over` says the run will say no more (it ended, or the connection to it did). A call it ended in
 * the middle of never gets its own end event (a run that is stopped does not wait for its tool),
 * so it is drawn as waiting, neutral, instead of spinning for good.
 */
export function slipRows(run: RunView, over: boolean): SlipRow[] {
  const counted = new Map(run.audiences.map((a) => [String(a.seq), a.total]))
  // In Turkish every row is named by its tool: the server's summaries are English sentences, and the
  // rule they describe is shown in words, as chips, beside the slip.
  const translate = locale() === 'tr'
  if (!translate && counted.size === 0 && !(over && run.slip.some((r) => r.state === 'running'))) return run.slip
  const { tools, stamps } = m().slip
  return run.slip.map((row): SlipRow => {
    const named = translate ? { ...row, label: Object.hasOwn(tools, row.tool) ? tools[row.tool]! : row.label, ...(row.stamp !== undefined && { stamp: stamps[row.stamp] ?? row.stamp }) } : row
    if (over && row.state === 'running') return { ...named, state: 'pending' }
    const total = row.state === 'done' && row.tool === 'count_audience' ? counted.get(row.key) : undefined
    return total === undefined ? named : { ...named, label: m().slip.counted(named.label, format(total)) }
  })
}

/** "3 calls · turn 2 of max 8": what has been asked of the tools and how much of the turn budget it took. */
export function slipAside(run: RunView): string {
  const calls = run.slip.length
  if (calls === 0) return ''
  return m().slip.aside(calls, run.turn, MAX_TURNS)
}

export const slipTitle = (who: Who): string => m().slip.title(whoName(who))
