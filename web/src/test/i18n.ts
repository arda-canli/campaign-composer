// Whole English function words that give away a screen left half-translated. Data (customer
// names, Claude's copy, the brief) can contain such words legitimately: a test names them in `allow`.
const WORDS = new Set(
  (
    'the and of your you with from this that will was were has have been are is not yet for into when which there their our we it an or can could no all any only than then out up at by as be do did does here more most must need needs nothing one same should so some still them these they those too what who would'
  ).split(' '),
)

/**
 * The English function words found in a rendered text, in order of appearance and lower-cased.
 * Matching is whole-word and Unicode-aware (ç, ğ, ı, ş are word characters). Every exact substring
 * in `allow` is removed first.
 */
export function englishLeftovers(text: string, allow: string[] = []): string[] {
  let rest = text
  for (const phrase of allow) if (phrase !== '') rest = rest.split(phrase).join(' ')
  const words = rest.match(/[\p{L}\p{N}_]+/gu) ?? []
  return words.map((w) => w.toLowerCase()).filter((w) => WORDS.has(w))
}
