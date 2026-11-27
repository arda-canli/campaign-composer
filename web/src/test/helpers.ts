// Test doubles shared by the suites. Nothing here touches a network: fetch and
// EventSource are replaced, and responses are built in memory.
import { vi, type Mock } from 'vitest'

const encoder = new TextEncoder()

export const utf8 = (text: string): Uint8Array => encoder.encode(text)

/** A response body that delivers the chunks one by one, as a socket would. */
export function streamOf(chunks: ReadonlyArray<string | Uint8Array>): ReadableStream<Uint8Array> {
  return new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(typeof chunk === 'string' ? utf8(chunk) : chunk)
      controller.close()
    },
  })
}

export function sseResponse(chunks: ReadonlyArray<string | Uint8Array>): Response {
  return new Response(streamOf(chunks), { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}

export function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } })
}

/** An RFC 9457 problem document, as httpx.WriteProblem writes it. */
export function problemResponse(status: number, body: Record<string, unknown>, headers: Record<string, string> = {}): Response {
  const doc = { type: 'about:blank', title: 'problem', status, ...body }
  return new Response(JSON.stringify(doc), { status, headers: { 'Content-Type': 'application/problem+json', ...headers } })
}

export type FetchStep = Response | Error | DOMException | ((input: RequestInfo | URL, init?: RequestInit) => Response | Promise<Response>)

/**
 * Replaces fetch with a mock that answers with the given steps in order (the last
 * one repeats). An Error step rejects, like a network failure.
 */
export function stubFetch(...steps: FetchStep[]): Mock<typeof fetch> {
  let i = 0
  const mock = vi.fn<typeof fetch>(async (input, init) => {
    const step = steps[Math.min(i++, steps.length - 1)]
    if (step === undefined) throw new Error('stubFetch: no response was given')
    if (typeof step === 'function') return step(input, init)
    // Tests build their own DOMException and TypeError (jsdom's DOMException is not an `instanceof Error`),
    // so a Response is recognised by its own type and anything else is thrown as given.
    if (!(step instanceof Response)) throw step
    // A Response body can be read once; hand out a copy so a repeated step works.
    return step.clone()
  })
  vi.stubGlobal('fetch', mock)
  return mock
}

/** The URL and options of the n-th call of a fetch mock. */
export function callOf(mock: Mock<typeof fetch>, n = 0): { url: string; init: RequestInit } {
  const call = mock.mock.calls[n]
  if (!call) throw new Error(`fetch was called ${mock.mock.calls.length} times, no call #${n}`)
  return { url: String(call[0]), init: call[1] ?? {} }
}

/** Calls of a fetch mock to one path, to count probes without caring about other traffic. */
export function callsTo(mock: Mock<typeof fetch>, method: string, path: string): number {
  return mock.mock.calls.filter(([url, init]) => String(url) === path && (init?.method ?? 'GET') === method).length
}

/**
 * A scriptable EventSource. The browser's reconnect is not simulated: a test
 * calls open()/fail() to play what the browser would have reported.
 */
export class FakeEventSource {
  static instances: FakeEventSource[] = []

  readonly url: string
  readyState = 0 // CONNECTING
  closed = false
  onopen: ((ev: Event) => void) | null = null
  onerror: ((ev: Event) => void) | null = null
  private listeners = new Map<string, Array<(ev: MessageEvent) => void>>()

  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 2

  constructor(url: string | URL) {
    this.url = String(url)
    FakeEventSource.instances.push(this)
  }

  addEventListener(type: string, fn: (ev: MessageEvent) => void): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn])
  }

  removeEventListener(type: string, fn: (ev: MessageEvent) => void): void {
    this.listeners.set(type, (this.listeners.get(type) ?? []).filter((l) => l !== fn))
  }

  close(): void {
    this.closed = true
    this.readyState = FakeEventSource.CLOSED
  }

  // --- script side -----------------------------------------------------------
  open(): void {
    this.readyState = FakeEventSource.OPEN
    this.onopen?.(new Event('open'))
  }

  /** The connection broke; the browser will retry on its own (readyState CONNECTING). */
  fail(): void {
    if (!this.closed) this.readyState = FakeEventSource.CONNECTING
    this.onerror?.(new Event('error'))
  }

  /** The browser gave up for good (a non-200 answer closes the source). */
  failForGood(): void {
    this.readyState = FakeEventSource.CLOSED
    this.onerror?.(new Event('error'))
  }

  emit(type: string, data: string): void {
    for (const fn of this.listeners.get(type) ?? []) fn(new MessageEvent(type, { data }))
  }
}

export function installFakeEventSource(): typeof FakeEventSource {
  FakeEventSource.instances = []
  vi.stubGlobal('EventSource', FakeEventSource)
  return FakeEventSource
}

/** Collects what an async iterable yields, plus the error that ended it, if any. */
export async function drain<T>(it: AsyncIterable<T>): Promise<{ items: T[]; error: unknown }> {
  const items: T[] = []
  try {
    for await (const item of it) items.push(item)
  } catch (error) {
    return { items, error }
  }
  return { items, error: undefined }
}
