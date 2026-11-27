// An in-memory backend for the screens' tests: answers fetch by path, records what was asked, and
// fails loudly on a path nobody planned for (that would be a network call the test did not mean).
import type { Mock } from 'vitest'
import { jsonResponse, stubFetch } from './helpers'

/** A handler gets the URL and returns a Response, or any other value to be sent as JSON. */
export type Handler = (url: URL, init: RequestInit | undefined) => Response | unknown | Promise<Response | unknown>

export interface Served {
  mock: Mock<typeof fetch>
  /** Every request so far as "METHOD path?query". */
  asked: string[]
  /** The requests to one path (the query not included). */
  to(path: string, method?: string): string[]
}

/**
 * Keys are a path (`/v1/system`) or "METHOD path". A later call replaces what an earlier one
 * served, so a test can change the backend's answer between two polls.
 */
export function serve(handlers: Record<string, Handler>): Served {
  const asked: string[] = []
  const mock = stubFetch(async (input, init) => {
    const url = new URL(String(input), 'http://app.test')
    const method = init?.method ?? 'GET'
    asked.push(`${method} ${url.pathname}${url.search}`)
    const handler = handlers[`${method} ${url.pathname}`] ?? handlers[url.pathname]
    if (!handler) throw new Error(`serve: nothing planned for ${method} ${url.pathname}`)
    const got = await handler(url, init)
    return got instanceof Response ? got : jsonResponse(got)
  })
  return {
    mock,
    asked,
    to: (path, method = 'GET') => asked.filter((a) => a.startsWith(`${method} ${path}`)),
  }
}

/** The JSON body of the n-th request to a route ("METHOD path"), or undefined when it had none. */
export function bodyOf(served: Served, key: string, n = 0): Record<string, unknown> | undefined {
  const [method, path] = key.split(' ') as [string, string]
  const calls = served.mock.mock.calls.filter(([url, init]) => String(url).split('?')[0] === path && (init?.method ?? 'GET') === method)
  const init = calls[n]?.[1]
  return init?.body === undefined ? undefined : (JSON.parse(String(init.body)) as Record<string, unknown>)
}
