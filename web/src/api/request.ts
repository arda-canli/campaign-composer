import { ApiError, ClientCode, errorFromResponse, isAbort, networkError } from './problem'
import { notifyUnauthorized } from './unauthorized'

export interface RequestOptions {
  method?: string
  /** Sent as JSON. */
  body?: unknown
  /** Undefined values are left out. */
  query?: Record<string, string | number | undefined>
  signal?: AbortSignal
  /**
   * What a 401 means. By default the session is gone and the app goes to
   * /signin. Sign-in and the who-am-I probe pass 'ignore': there a 401 is the
   * answer to the question, and redirecting would loop.
   */
  onUnauthorized?: 'redirect' | 'ignore'
}

function withQuery(path: string, query: RequestOptions['query']): string {
  if (!query) return path
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined) params.set(key, String(value))
  }
  const qs = params.toString()
  return qs ? `${path}?${qs}` : path
}

/**
 * Turns a non-2xx response into the ApiError to throw, and announces a lost
 * session. Shared with the compose stream, whose refusals (409, 422, 503) are
 * ordinary problem documents too.
 */
export async function failure(res: Response, onUnauthorized: RequestOptions['onUnauthorized'] = 'redirect'): Promise<ApiError> {
  const error = await errorFromResponse(res)
  if (res.status === 401 && onUnauthorized !== 'ignore') notifyUnauthorized()
  return error
}

/**
 * One JSON call to the backend. Same-origin only: the session cookie rides
 * along, which is why there is no token handling here. Every failure is an
 * ApiError (status 0 when there was no answer), except an abort, which passes
 * through so a caller can tell "I cancelled" from "it broke".
 */
export async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const headers = new Headers({ Accept: 'application/json' })
  const init: RequestInit = { method: opts.method ?? 'GET', credentials: 'same-origin', headers, signal: opts.signal }
  if (opts.body !== undefined) {
    headers.set('Content-Type', 'application/json')
    init.body = JSON.stringify(opts.body)
  }

  let res: Response
  try {
    res = await fetch(withQuery(path, opts.query), init)
  } catch (error) {
    throw isAbort(error) ? error : networkError(error)
  }

  if (!res.ok) throw await failure(res, opts.onUnauthorized)
  if (res.status === 204) return undefined as T
  try {
    return (await res.json()) as T
  } catch (error) {
    // A 2xx whose body is not JSON is a proxy or a bug, not a result we can use.
    throw new ApiError(
      { status: res.status, code: ClientCode.UnexpectedResponse, detail: 'The server sent an answer we could not read.' },
      { cause: error },
    )
  }
}
