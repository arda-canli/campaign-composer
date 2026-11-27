// A compose stream the test drives by hand: the response of POST /v1/campaigns/{id}/compose whose
// body stays open until the test pushes events and closes it, as a run that is still going does.
import type { ComposeEvent } from '@/api'
import { wire } from './composeFixtures'
import { utf8 } from './helpers'

export interface LiveCompose {
  response: Response
  /** Sends events as one chunk. */
  push(events: ComposeEvent[] | ComposeEvent): void
  /** Ends the body: with a `done` already pushed this is a clean end, without one it is a dropped connection. */
  close(): void
  /** The connection breaks. */
  fail(error?: Error): void
  /** Makes aborting the request's signal break the read, as the browser's fetch does. Returns the response, so a handler can `return live.bind(init?.signal)`. */
  bind(signal: AbortSignal | null | undefined): Response
}

export function liveCompose(): LiveCompose {
  let controller!: ReadableStreamDefaultController<Uint8Array>
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      controller = c
    },
  })
  const live: LiveCompose = {
    response: new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } }),
    push: (events) => controller.enqueue(utf8(wire(Array.isArray(events) ? events : [events]))),
    close: () => controller.close(),
    fail: (error = new TypeError('network error')) => controller.error(error),
    bind(signal) {
      signal?.addEventListener('abort', () => controller.error(new DOMException('The operation was aborted.', 'AbortError')))
      return live.response
    },
  }
  return live
}

/** A whole run as one finished response. */
export function composeResponse(events: ComposeEvent[]): Response {
  return new Response(wire(events), { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}
