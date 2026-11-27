import type { Problem } from './types'

/**
 * Codes the client itself makes up, for failures that never produced a problem
 * document. Server codes are the backend's (see Problem); these cannot collide
 * with them because none of the backend's codes are in this set.
 */
export const ClientCode = {
  /** No HTTP answer at all: offline, DNS, refused, reset. status is 0. */
  Network: 'network',
  /** An answer that is not a problem document or not the expected media type (a proxy's HTML 502, say). */
  UnexpectedResponse: 'unexpected_response',
  /** A compose stream that closed before its `done` event. */
  StreamEnded: 'stream_ended',
  /** A frame of a compose stream that could not be decoded. */
  BadStream: 'bad_stream',
} as const

/**
 * Every failed call of the client throws this one type, so a screen needs a
 * single catch and a switch on `code`.
 */
export class ApiError extends Error {
  /** The HTTP status, or 0 when there was no HTTP answer. */
  readonly status: number
  /** The backend's stable problem code, or a ClientCode. */
  readonly code: string
  readonly problem: Problem
  /** Seconds the server asked us to wait (Retry-After on 429 and 503), if it did. */
  readonly retryAfter: number | undefined

  constructor(problem: Problem, opts: { retryAfter?: number; cause?: unknown } = {}) {
    super(problem.detail || problem.title || `HTTP ${problem.status}`, opts.cause === undefined ? undefined : { cause: opts.cause })
    this.name = 'ApiError'
    this.status = problem.status
    this.code = problem.code || `http_${problem.status}`
    this.problem = problem
    this.retryAfter = opts.retryAfter
  }
}

/** An abort is the caller's own doing, not a failure: it must not be dressed up as a network error. */
export function isAbort(error: unknown): boolean {
  return typeof error === 'object' && error !== null && 'name' in error && error.name === 'AbortError'
}

/** A request that got no HTTP answer. */
export function networkError(cause: unknown): ApiError {
  return new ApiError(
    { status: 0, code: ClientCode.Network, detail: 'We could not reach the server. Check your connection and try again.' },
    { cause },
  )
}

/** Retry-After as whole seconds; the backend only ever sends that form. */
function retryAfterOf(res: Response): number | undefined {
  const raw = res.headers.get('Retry-After')
  if (raw === null || !/^\d+$/.test(raw.trim())) return undefined
  return Number(raw)
}

/**
 * Turns a non-2xx response into an ApiError. The body is read as text first:
 * a proxy's error page or an empty body must not turn into a JSON parse error
 * that hides the status.
 */
export async function errorFromResponse(res: Response): Promise<ApiError> {
  const retryAfter = retryAfterOf(res)
  let text = ''
  try {
    text = await res.text()
  } catch {
    // An unreadable body leaves the status, which is the part that matters.
  }
  try {
    const parsed: unknown = JSON.parse(text)
    if (parsed !== null && typeof parsed === 'object' && !Array.isArray(parsed)) {
      // The status line is authoritative: a body that disagrees is a bug in a proxy.
      return new ApiError({ ...(parsed as Problem), status: res.status }, { retryAfter })
    }
  } catch {
    // Not JSON: fall through to the generic problem below.
  }
  return new ApiError(
    { status: res.status, code: ClientCode.UnexpectedResponse, detail: res.statusText || `The server answered ${res.status}.` },
    { retryAfter },
  )
}
