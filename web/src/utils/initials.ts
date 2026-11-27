/**
 * The letters on the avatar: the first letter of the first and of the last word
 * of the display name ("Elif K." gives "EK"), or just the first for one word.
 * Letters are taken by code point so an emoji or a letter outside the BMP is
 * not cut in half.
 */
export function initials(displayName: string): string {
  const words = displayName.split(/\s+/).filter(Boolean)
  const first = words[0]
  if (first === undefined) return ''
  const last = words.length > 1 ? words[words.length - 1] : undefined
  return [first, last]
    .map((word) => (word === undefined ? '' : (Array.from(word)[0] ?? '').toUpperCase()))
    .join('')
}
