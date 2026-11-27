// A word-level diff for "what changed" (D-018): Claude's proposal against the marketer's text.
// Written here, not imported: the project takes no new dependency for it (FE5 constraints).

export type DiffKind = 'same' | 'del' | 'ins'
export interface DiffPart {
  kind: DiffKind
  text: string
}

// Past this many table cells a diff costs more than it tells (a 5,000-character body is about a
// million), so the pair is shown as a plain replacement instead of freezing the tab.
const MAX_CELLS = 6_000_000

/**
 * A word with the spaces after it. Keeping the spacing inside the words means a run of words reads
 * back as the text it came from, and neighbouring changes merge into one run instead of being
 * split at every space.
 */
function tokens(text: string): string[] {
  if (text === '') return []
  return text.match(/\s*\S+\s*/g) ?? [text]
}

const pushed = (out: DiffPart[], kind: DiffKind, text: string): void => {
  const last = out.at(-1)
  if (last?.kind === kind) last.text += text
  else out.push({ kind, text })
}

/**
 * The longest common run of words, walked from the front. In a changed stretch the deleted words
 * come before the inserted ones, so a replaced word reads "old new". Concatenating the `same` and
 * `del` parts gives `before` and the `same` and `ins` parts give `after`.
 */
export function diffWords(before: string, after: string): DiffPart[] {
  const a = tokens(before)
  const b = tokens(after)
  const out: DiffPart[] = []
  if (a.length * b.length > MAX_CELLS) {
    if (before !== '') out.push({ kind: 'del', text: before })
    if (after !== '') out.push({ kind: 'ins', text: after })
    return out
  }

  // lcs[i][j] is the length of the longest common run of a[i..] and b[j..].
  const width = b.length + 1
  const lcs = new Uint32Array((a.length + 1) * width)
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      lcs[i * width + j] = a[i] === b[j] ? lcs[(i + 1) * width + j + 1]! + 1 : Math.max(lcs[(i + 1) * width + j]!, lcs[i * width + j + 1]!)
    }
  }

  let i = 0
  let j = 0
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) {
      pushed(out, 'same', a[i]!)
      i++
      j++
    } else if (lcs[(i + 1) * width + j]! >= lcs[i * width + j + 1]!) {
      pushed(out, 'del', a[i++]!)
    } else {
      pushed(out, 'ins', b[j++]!)
    }
  }
  while (i < a.length) pushed(out, 'del', a[i++]!)
  while (j < b.length) pushed(out, 'ins', b[j++]!)
  return out
}

/** How many words were inserted or deleted: what "3 words changed" counts. Spaces are not words. */
export function changedWords(parts: readonly DiffPart[]): number {
  return parts.reduce((n, p) => (p.kind === 'same' ? n : n + p.text.split(/\s+/).filter(Boolean).length), 0)
}
