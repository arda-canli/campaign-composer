import { describe, expect, it } from 'vitest'
import { AFTER_SIGN_IN, safeNext } from './next'

// Row 2: `next` comes from the address bar, so anything an attacker can put there must
// end at /app, never at another site.
describe('safeNext', () => {
  const kept: Array<[string, string]> = [
    ['an app page', '/app/c/1'],
    ['the app home', '/app'],
    ['a query string', '/app/c/1/live?state=failed'],
    ['a hash', '/app/system#services'],
    ['a path that merely starts with the word signin', '/signing-off'],
    ['a dotted path that stays inside the app', '/app/c/../system'],
  ]
  it.each(kept)('keeps %s', (_name, raw) => {
    expect(safeNext(raw)).toBe(raw)
  })

  const refused: Array<[string, unknown]> = [
    ['a protocol-relative URL', '//evil.com'],
    ['a protocol-relative URL with a path', '//evil.com/app'],
    ['a backslash host', '/\\evil.com'],
    ['a backslash further in', '/app\\..\\..\\evil'],
    ['an absolute URL', 'https://x'],
    ['an absolute URL to the same kind of host', 'http://localhost/app'],
    ['a javascript: URL', 'javascript:alert(1)'],
    ['a data: URL', 'data:text/html,hi'],
    ['a relative path without a slash', 'app/c/1'],
    ['a tab that browsers strip into //', '/\t/evil.com'],
    ['a newline that browsers strip into //', '/\n/evil.com'],
    ['the sign-in page itself', '/signin'],
    ['the sign-in page with a query', '/signin?next=/app'],
    ['the sign-in page with a hash', '/signin#x'],
    ['a path under sign-in', '/signin/'],
    ['the sign-in page reached through a dotted path', '/app/../signin'],
    ['an empty string', ''],
    ['only whitespace', '   '],
    ['undefined', undefined],
    ['null', null],
    ['a repeated query value', ['/app', '/app/system']],
    ['a number', 7],
  ]
  it.each(refused)('sends %s to the app home', (_name, raw) => {
    expect(safeNext(raw)).toBe(AFTER_SIGN_IN)
  })
})
