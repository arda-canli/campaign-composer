// Personalisation templates as the browser needs to show them: split into text and variables,
// and rendered for a sample customer. The server is the authority (internal/content parses,
// validates and renders); this only has to flag the same variables and substitute the same way.

/**
 * The variables the server allows (content.DefaultVars in Go). A name that is not here is shown
 * in the error style, as the C2 check would reject it. Add one here when it is added there.
 */
export const KNOWN_VARIABLES: readonly string[] = ['first_name']

export type Segment =
  | { kind: 'text'; text: string }
  | { kind: 'var'; name: string; value?: string }
  | { kind: 'unknown'; name: string; raw: string }

// {{name}} with optional spaces inside the braces, like the gallery's counter and the Go parser.
const TAG = /\{\{\s*([^}]*?)\s*\}\}/g

/**
 * Splits a template into text, known variables and unknown ones. A known variable carries its
 * value when `vars` has a non-blank one (a blank value counts as missing, as on the server).
 */
export function segments(template: string, vars: Readonly<Record<string, string>> = {}): Segment[] {
  const out: Segment[] = []
  let last = 0
  for (const m of template.matchAll(TAG)) {
    const at = m.index
    if (at > last) out.push({ kind: 'text', text: template.slice(last, at) })
    const name = m[1]!
    if (KNOWN_VARIABLES.includes(name)) {
      const value = vars[name]
      out.push(value !== undefined && value.trim() !== '' ? { kind: 'var', name, value } : { kind: 'var', name })
    } else {
      out.push({ kind: 'unknown', name, raw: m[0] })
    }
    last = at + m[0].length
  }
  if (last < template.length) out.push({ kind: 'text', text: template.slice(last) })
  return out
}

/**
 * The template as the customer would read it, in NFC. A variable with no value, and an unknown
 * one, stay as the token, so a preview never invents text the server would not send.
 */
export function renderTemplate(template: string, vars: Readonly<Record<string, string>> = {}): string {
  return segments(template, vars)
    .map((s) => {
      if (s.kind === 'text') return s.text
      if (s.kind === 'unknown') return s.raw
      return s.value ?? `{{${s.name}}}`
    })
    .join('')
    .normalize('NFC')
}

/**
 * Breaks a template into the rows of a receipt: at spaces, so no row is longer than `width`
 * characters unless one word is. It is the mock's wrap, so a replayed tape looks the same. The
 * width counts the template (`{{first_name}}` is 14), as the mock does. A newline is a paragraph
 * break, and a blank paragraph stays a blank row.
 */
export function wrapWords(text: string, width = 30): string[] {
  if (text === '') return []
  const rows: string[] = []
  for (const paragraph of text.split('\n')) {
    let line = ''
    for (const word of paragraph.split(' ')) {
      const next = line ? `${line} ${word}` : word
      if (line && next.length > width) {
        rows.push(line)
        line = word
      } else line = next
    }
    rows.push(line)
  }
  return rows
}
