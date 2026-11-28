/** Where signing in lands when there is no (safe) page to go back to. */
export const AFTER_SIGN_IN = '/app'

// Control characters and backslashes are refused outright: browsers strip tabs and newlines from
// a URL and read "\" as "/" in the authority, so "/\t/evil.com" and "/\evil.com" can become
// "//evil.com" in a place that is not the router.
const unsafe = (raw: string) => [...raw].some((ch) => ch === '\\' || ch.charCodeAt(0) <= 0x1f || ch.charCodeAt(0) === 0x7f)

/**
 * The page to open after signing in, from the `next` query value. It is attacker-controlled (a link
 * can carry any address), so only a path inside this app is accepted; anything else is the app
 * home. Returning the raw value, not a re-serialised one, keeps the user's own query string intact.
 */
export function safeNext(raw: unknown): string {
  if (typeof raw !== 'string' || !raw.startsWith('/') || raw.startsWith('//') || unsafe(raw)) return AFTER_SIGN_IN
  let url: URL
  try {
    url = new URL(raw, 'http://app.invalid')
  } catch {
    return AFTER_SIGN_IN
  }
  // Resolving also folds dot segments, so "/app/../signin" is seen for what it is.
  if (url.origin !== 'http://app.invalid') return AFTER_SIGN_IN
  if (url.pathname === '/signin' || url.pathname.startsWith('/signin/')) return AFTER_SIGN_IN
  return raw
}
