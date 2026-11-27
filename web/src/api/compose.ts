import { ApiError, ClientCode, isAbort, networkError } from './problem'
import { failure } from './request'
import { SSEParser, type SSEMessage } from './sse'
import type { ComposeEvent, ComposeEventType, ComposeRequest } from './types'

// The event names the backend sends (internal/composer/events.go, plus `run`
// from the runner). A name outside this set is skipped, so a newer backend can
// add events without breaking an older page.
const KNOWN: ReadonlySet<string> = new Set<ComposeEventType>([
  'run',
  'step',
  'audience',
  'draft',
  'validation',
  'proposal',
  'question',
  'error',
  'done',
])

function toEvent(message: SSEMessage): ComposeEvent | null {
  if (!KNOWN.has(message.event)) return null
  let data: unknown
  try {
    data = JSON.parse(message.data)
  } catch (cause) {
    throw new ApiError({ status: 0, code: ClientCode.BadStream, detail: `The ${message.event} update could not be read.` }, { cause })
  }
  if (data === null || typeof data !== 'object' || Array.isArray(data)) {
    throw new ApiError({ status: 0, code: ClientCode.BadStream, detail: `The ${message.event} update was not an object.` })
  }
  // The wire names the event in its `event:` line and leaves it out of the JSON.
  return { ...data, type: message.event } as ComposeEvent
}

/**
 * Runs one compose turn and yields its events as they arrive. The route is a
 * POST that answers with server-sent events, so EventSource cannot be used and
 * the fetch body is parsed here.
 *
 * - A refusal before the stream starts (409 `composing`, 422, 503 with
 *   Retry-After, 401, ...) throws ApiError from the first `next()`, before any
 *   event.
 * - The run ends with a `done` event, and that is the last thing yielded. A body
 *   that ends before it is an error (`stream_ended`): the page must not show a
 *   proposal that never finished.
 * - Aborting through `signal`, or leaving the loop early, ends the iteration
 *   quietly and closes the connection. The run itself keeps going on the
 *   server; the page recovers by reading the campaign.
 */
export async function* composeStream(
  campaignId: string,
  body: ComposeRequest,
  signal?: AbortSignal,
): AsyncGenerator<ComposeEvent, void, undefined> {
  let res: Response
  try {
    res = await fetch(`/v1/campaigns/${encodeURIComponent(campaignId)}/compose`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { Accept: 'text/event-stream', 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      signal,
    })
  } catch (error) {
    if (isAbort(error) || signal?.aborted) return
    throw networkError(error)
  }

  if (!res.ok) throw await failure(res)
  if (!res.body || !(res.headers.get('Content-Type') ?? '').includes('text/event-stream')) {
    void res.body?.cancel().catch(() => undefined)
    throw new ApiError({
      status: res.status,
      code: ClientCode.UnexpectedResponse,
      detail: 'The server did not answer with an event stream.',
    })
  }

  const reader = res.body.getReader()
  const parser = new SSEParser()
  try {
    for (;;) {
      let chunk: ReadableStreamReadResult<Uint8Array>
      try {
        chunk = await reader.read()
      } catch (error) {
        if (isAbort(error) || signal?.aborted) return
        throw networkError(error)
      }
      if (chunk.done) break
      for (const message of parser.push(chunk.value)) {
        const event = toEvent(message)
        if (event === null) continue
        yield event
        if (event.type === 'done') return
      }
      if (signal?.aborted) return
    }
  } finally {
    // Whichever way we leave, the connection must not stay open. On a stream
    // that already errored this rejects, and there is nothing left to do.
    void reader.cancel().catch(() => undefined)
  }
  throw new ApiError({
    status: 0,
    code: ClientCode.StreamEnded,
    detail: 'The connection closed before Claude finished. Your brief is kept; try again.',
  })
}
