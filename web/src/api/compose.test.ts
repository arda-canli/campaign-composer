import { afterEach, describe, expect, it, vi } from 'vitest'
import { composeStream } from './compose'
import { ApiError, ClientCode } from './problem'
import type { ComposeEvent, ProposalEvent } from './types'
import { callOf, drain, jsonResponse, problemResponse, sseResponse, streamOf, stubFetch, utf8 } from '@/test/helpers'

const frame = (event: string, data: unknown) => `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`

const RUN = { run_id: '0d3d2f1c-0000-4000-8000-000000000001' }
const STEP = { turn: 1, seq: 1, tool: 'count_audience', phase: 'done', ms: 180, summary: 'Counted 1,284 customers' }
const AUDIENCE = { total: 1284, sms: 1102, email: 1190, both: 1050, description: 'Istanbul, cart in the last 30 days, no purchase' }
const DRAFT = { field: 'sms_body', text: 'Merhaba {{first_name}}, sepetin seni bekliyor' }
const VALIDATION = { ok: true, repair: 1, issues: [] }
const PROPOSAL: Omit<ProposalEvent, 'type'> = {
  name: 'Sepet hatırlatma',
  rule: { conditions: [{ type: 'attribute', field: 'city', op: 'in', values: ['İstanbul'] }] },
  description: 'Customers in İstanbul',
  audience_summary: 'Istanbul customers',
  channels: ['sms', 'email'],
  language: 'tr',
  sms_body: 'Merhaba {{first_name}}, %30 indirim',
  email_subject: 'Sepetin seni bekliyor',
  email_body: 'Merhaba {{first_name}}',
  alt_language: '',
  alt_sms_body: '',
  alt_email_subject: '',
  alt_email_body: '',
  count: { total: 1284, sms: 1102, email: 1190, both: 1050, max_first_name_len: { sms: 14, email: 14 }, non_gsm_names: { sms: 0, email: 0 }, languages: null },
  worst_case: { sms_body: 118, email_subject: 22 },
  sms: { encoding: 'UCS-2', units: 118, parts: 2, per_part: 67, non_gsm: ['ş'] },
  warnings: [{ code: 'sms_ucs2', message: 'Turkish letters make this SMS UCS-2' }],
  version: 4,
}

const FULL_STREAM =
  ': keep-alive\n\n' +
  frame('run', RUN) +
  frame('step', STEP) +
  frame('audience', AUDIENCE) +
  frame('draft', DRAFT) +
  frame('validation', VALIDATION) +
  frame('proposal', PROPOSAL) +
  frame('done', { end: 'proposed' })

const EXPECTED: ComposeEvent[] = [
  { type: 'run', ...RUN },
  { type: 'step', ...STEP, phase: 'done' },
  { type: 'audience', ...AUDIENCE },
  { type: 'draft', ...DRAFT },
  { type: 'validation', ...VALIDATION },
  { type: 'proposal', ...PROPOSAL },
  { type: 'done', end: 'proposed' },
]

afterEach(() => vi.unstubAllGlobals())

describe('composeStream (row 2)', () => {
  it('yields the typed events in order and sends the request the backend expects', async () => {
    const fetchMock = stubFetch(sseResponse([FULL_STREAM]))
    const { items, error } = await drain(composeStream('camp-1', { brief: 'Istanbul cart reminder' }))

    expect(error).toBeUndefined()
    expect(items).toEqual(EXPECTED)

    const { url, init } = callOf(fetchMock)
    expect(url).toBe('/v1/campaigns/camp-1/compose')
    expect(init.method).toBe('POST')
    expect(init.credentials).toBe('same-origin')
    expect(JSON.parse(String(init.body))).toEqual({ brief: 'Istanbul cart reminder' })
    expect(new Headers(init.headers).get('Content-Type')).toBe('application/json')
    expect(new Headers(init.headers).get('Accept')).toBe('text/event-stream')
  })

  it('gives the same events however the body is chunked, even inside a multi-byte character', async () => {
    const bytes = utf8(FULL_STREAM)
    const at = FULL_STREAM.indexOf('İ')
    const mid = utf8(FULL_STREAM.slice(0, at)).length + 1 // between the two bytes of İ
    for (const cut of [1, mid, Math.floor(bytes.length / 2), bytes.length - 1]) {
      stubFetch(sseResponse([bytes.slice(0, cut), bytes.slice(cut)]))
      const { items, error } = await drain(composeStream('c', { message: 'shorter' }))
      expect({ cut, error }).toEqual({ cut, error: undefined })
      expect({ cut, items }).toEqual({ cut, items: EXPECTED })
    }
  })

  it('stops after done without waiting for the connection to close', async () => {
    // A body that never closes: a loop that waited for the end would hang the test.
    let cancelled = false
    stubFetch(() => {
      const body = new ReadableStream<Uint8Array>({
        start(c) {
          c.enqueue(utf8(frame('run', RUN) + frame('done', { end: 'question' })))
        },
        cancel() {
          cancelled = true
        },
      })
      return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    })
    const { items, error } = await drain(composeStream('c', { answer: 'yes' }))
    expect(error).toBeUndefined()
    expect(items.map((e) => e.type)).toEqual(['run', 'done'])
    expect(cancelled).toBe(true) // the connection is released, not left open
  })

  it('ignores events it does not know, so a newer backend does not break an older UI', async () => {
    stubFetch(sseResponse([frame('run', RUN) + frame('telemetry', { x: 1 }) + frame('done', { end: 'failed' })]))
    const { items } = await drain(composeStream('c', { brief: 'x' }))
    expect(items.map((e) => e.type)).toEqual(['run', 'done'])
  })

  it('throws ApiError with the problem code before the first event when the campaign is composing (409)', async () => {
    stubFetch(
      problemResponse(409, { code: 'composing', detail: 'Claude is already working on this campaign; wait for it to finish' }),
    )
    const { items, error } = await drain(composeStream('c', { message: 'again' }))
    expect(items).toEqual([])
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ status: 409, code: 'composing' })
  })

  it('throws before the first event for a 422 (with its field errors) and a 503 (with Retry-After)', async () => {
    stubFetch(
      problemResponse(422, { code: 'conversation_exists', detail: 'send a message to refine it' }),
      problemResponse(503, { code: 'busy', detail: 'try again shortly' }, { 'Retry-After': '5' }),
    )
    const first = await drain(composeStream('c', { brief: 'x' }))
    expect(first.items).toEqual([])
    expect(first.error).toMatchObject({ status: 422, code: 'conversation_exists' })

    const second = await drain(composeStream('c', { brief: 'x' }))
    expect(second.items).toEqual([])
    expect(second.error).toMatchObject({ status: 503, code: 'busy', retryAfter: 5 })
  })

  it('refuses a 200 answer that is not an event stream (a proxy page) instead of reading it as one', async () => {
    stubFetch(jsonResponse({ hello: 'world' }))
    const { items, error } = await drain(composeStream('c', { brief: 'x' }))
    expect(items).toEqual([])
    expect(error).toMatchObject({ status: 200, code: ClientCode.UnexpectedResponse })
  })

  it('ends cleanly, with no error, when the caller aborts mid-stream', async () => {
    const controller = new AbortController()
    // Like a real fetch body: an abort errors the stream with an AbortError.
    stubFetch((_input, init) => {
      const body = new ReadableStream<Uint8Array>({
        start(c) {
          c.enqueue(utf8(frame('run', RUN)))
          init?.signal?.addEventListener('abort', () => c.error(new DOMException('The operation was aborted.', 'AbortError')))
        },
      })
      return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    })
    const items: ComposeEvent[] = []
    let error: unknown
    try {
      for await (const ev of composeStream('c', { brief: 'x' }, controller.signal)) {
        items.push(ev)
        controller.abort() // the marketer pressed Stop after the first event
      }
    } catch (e) {
      error = e
    }
    expect(error).toBeUndefined()
    expect(items).toEqual([{ type: 'run', ...RUN }])
  })

  it('ends cleanly when the abort comes while the answer is still pending', async () => {
    const controller = new AbortController()
    // Like a real fetch: the pending request rejects with an AbortError when the signal fires.
    const fetchMock = stubFetch(
      (_input, init) =>
        new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => reject(new DOMException('The operation was aborted.', 'AbortError')))
        }),
    )
    const pending = drain(composeStream('c', { brief: 'x' }, controller.signal))
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    expect(callOf(fetchMock).init.signal).toBe(controller.signal)
    controller.abort()
    const { items, error } = await pending
    expect(items).toEqual([])
    expect(error).toBeUndefined()
  })

  it('surfaces an error when the stream ends without done', async () => {
    stubFetch(sseResponse([frame('run', RUN) + frame('step', STEP)]))
    const { items, error } = await drain(composeStream('c', { brief: 'x' }))
    expect(items.map((e) => e.type)).toEqual(['run', 'step'])
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ status: 0, code: ClientCode.StreamEnded })
  })

  it('surfaces a network error when the connection drops mid-stream', async () => {
    stubFetch(() => {
      let pulls = 0
      const body = new ReadableStream<Uint8Array>({
        pull(c) {
          // First read delivers an event, the second finds the socket reset.
          if (pulls++ === 0) c.enqueue(utf8(frame('run', RUN)))
          else c.error(new TypeError('network error'))
        },
      })
      return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    })
    const { items, error } = await drain(composeStream('c', { brief: 'x' }))
    expect(items.map((e) => e.type)).toEqual(['run'])
    expect(error).toMatchObject({ status: 0, code: ClientCode.Network })
  })

  it('surfaces a bad_stream error for a frame whose data is not JSON', async () => {
    stubFetch(sseResponse([frame('run', RUN), 'event: step\ndata: {oops\n\n']))
    const { items, error } = await drain(composeStream('c', { brief: 'x' }))
    expect(items.map((e) => e.type)).toEqual(['run'])
    expect(error).toMatchObject({ code: ClientCode.BadStream })
  })

  it('reports a network failure before any answer as ApiError status 0', async () => {
    stubFetch(new TypeError('Failed to fetch'))
    const { items, error } = await drain(composeStream('c', { brief: 'x' }))
    expect(items).toEqual([])
    expect(error).toMatchObject({ status: 0, code: ClientCode.Network })
  })

  it('takes a body split into tiny pieces', async () => {
    const bytes = utf8(FULL_STREAM)
    stubFetch(new Response(streamOf(Array.from(bytes, (b) => Uint8Array.of(b))), { status: 200, headers: { 'Content-Type': 'text/event-stream; charset=utf-8' } }))
    const { items, error } = await drain(composeStream('c', { brief: 'x' }))
    expect(error).toBeUndefined()
    expect(items).toEqual(EXPECTED)
  })
})
