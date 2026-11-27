import { KNOWN_VARIABLES } from '@/components/ds/template'
import { counterGSM } from '@/motion'

// What the editor's mirror layer paints over the text: the variables as chips, the letters that force
// UCS-2 in an SMS marked, and the braces the server would refuse flagged. The textarea above it stays
// the real control. The server is the authority on what is valid (C2); this only shows, as the
// marketer types, what the same allow-list would say.

export type PieceKind = 'text' | 'var' | 'badvar' | 'stray' | 'nongsm'
export interface Piece {
  kind: PieceKind
  text: string
}

const outside = new Map<string, boolean>()
/** A letter that is not in the GSM 03.38 alphabet, so one of these turns the whole SMS into UCS-2. */
function outsideGsm(ch: string): boolean {
  let known = outside.get(ch)
  if (known === undefined) {
    known = counterGSM(ch).nonGsm.length > 0
    outside.set(ch, known)
  }
  return known
}

export function highlight(text: string, sms: boolean): Piece[] {
  const out: Piece[] = []
  const push = (kind: PieceKind, part: string): void => {
    const last = out.at(-1)
    if (kind === 'text' && last?.kind === 'text') last.text += part
    else out.push({ kind, text: part })
  }
  text.split(/(\{\{[^{}]*\}\})/).forEach((part, i) => {
    if (i % 2) {
      push(KNOWN_VARIABLES.includes(part.slice(2, -2).trim()) ? 'var' : 'badvar', part)
      return
    }
    // A "{{" that is never closed and a "}}" that was never opened are what the server refuses; one brace is ordinary text.
    part.split(/(\{\{|\}\})/).forEach((bit, j) => {
      if (j % 2) push('stray', bit)
      else for (const ch of Array.from(bit)) push(sms && outsideGsm(ch) ? 'nongsm' : 'text', ch)
    })
  })
  return out
}

const TURKISH = /[çğıİöşüÇĞÖŞÜ]/

/** The language of a copy as far as the page can tell, for the screen reader and the hyphenation. The server does not keep it. */
export const langOf = (text: string): string | undefined => (TURKISH.test(text) ? 'tr' : undefined)
