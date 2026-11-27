import { describe, expect, it } from 'vitest'
import { SSEParser, type SSEMessage } from './sse'
import { utf8 } from '@/test/helpers'

// One wire text that exercises every rule of the format at once: comments,
// retry, CRLF / LF / lone CR line ends, multi-line data, an id, a multi-byte
// payload (2-, 3- and 4-byte characters), a field without a colon, and
// leading-space handling.
const WIRE =
  ': keep-alive\n\n' +
  'retry: 2000\n\n' +
  'event: step\r\ndata: {"tool":"count_audience"}\r\n\r\n' +
  'event: draft\ndata: line one\ndata: line two\n\n' +
  'id: 42\nevent: note\ndata: Çağlar İşçi 😀 ₺\n\n' +
  'data: lone carriage returns\r\r' +
  'event: empty\ndata:\n\n' +
  'data\n\n' +
  'event: spaces\ndata:  two spaces\n\n' +
  'event: tight\ndata:no-space\n\n' +
  ':comment inside\nevent: after\ndata: comment\n\n' +
  'retry: soon\nevent: last\ndata: bye\n\n'

const EXPECTED: SSEMessage[] = [
  { event: 'step', data: '{"tool":"count_audience"}', id: '' },
  { event: 'draft', data: 'line one\nline two', id: '' },
  { event: 'note', data: 'Çağlar İşçi 😀 ₺', id: '42' },
  { event: 'message', data: 'lone carriage returns', id: '42' },
  { event: 'empty', data: '', id: '42' },
  { event: 'message', data: '', id: '42' },
  { event: 'spaces', data: ' two spaces', id: '42' },
  { event: 'tight', data: 'no-space', id: '42' },
  { event: 'after', data: 'comment', id: '42' },
  { event: 'last', data: 'bye', id: '42' },
]

function parseChunks(chunks: Uint8Array[]): { messages: SSEMessage[]; retry: number | undefined } {
  const parser = new SSEParser()
  const messages: SSEMessage[] = []
  for (const chunk of chunks) messages.push(...parser.push(chunk))
  return { messages, retry: parser.retry }
}

describe('SSEParser (row 1)', () => {
  const bytes = utf8(WIRE)

  it('reads every rule of the format from one chunk', () => {
    const { messages, retry } = parseChunks([bytes])
    expect(messages).toEqual(EXPECTED)
    // "retry: soon" is not a number and must be ignored; the earlier valid one stays.
    expect(retry).toBe(2000)
  })

  it('gives the same events when the stream is split at every possible byte position', () => {
    // Includes the middle of "\r\n" and the middle of the 2-, 3- and 4-byte characters.
    for (let i = 0; i <= bytes.length; i++) {
      const { messages, retry } = parseChunks([bytes.slice(0, i), bytes.slice(i)])
      expect({ at: i, messages }).toEqual({ at: i, messages: EXPECTED })
      expect({ at: i, retry }).toEqual({ at: i, retry: 2000 })
    }
  })

  it('gives the same events when the stream arrives one byte at a time', () => {
    const chunks = Array.from(bytes, (b) => Uint8Array.of(b))
    expect(parseChunks(chunks).messages).toEqual(EXPECTED)
  })

  it('accepts text chunks as well as bytes', () => {
    const parser = new SSEParser()
    const got = [...parser.push('event: a\nda'), ...parser.push('ta: x\n'), ...parser.push('\n')]
    expect(got).toEqual([{ event: 'a', data: 'x', id: '' }])
  })

  it('treats a CR at the end of a chunk as the start of a CRLF, not as a second line end', () => {
    // If the trailing CR were a line end by itself, the LF in the next chunk would
    // be an extra blank line and the event would be dispatched twice.
    const parser = new SSEParser()
    const got = [...parser.push('data: a\r'), ...parser.push('\ndata: b\r\n\r'), ...parser.push('\n')]
    expect(got).toEqual([{ event: 'message', data: 'a\nb', id: '' }])
  })

  it('drops an event the stream ended in the middle of', () => {
    const parser = new SSEParser()
    // The spec drops an event that has no blank line after it: it may be a torn write.
    expect(parser.push('event: done\ndata: {"end":"proposed"}\n\nevent: half\ndata: unfinis')).toEqual([
      { event: 'done', data: '{"end":"proposed"}', id: '' },
    ])
  })

  it('ignores a byte order mark at the start of the stream', () => {
    const parser = new SSEParser()
    expect(parser.push(Uint8Array.of(0xef, 0xbb, 0xbf, ...utf8('data: x\n\n')))).toEqual([
      { event: 'message', data: 'x', id: '' },
    ])
  })

  it('reports the retry delay without turning it into an event', () => {
    const parser = new SSEParser()
    expect(parser.push('retry: 1500\n\n')).toEqual([])
    expect(parser.retry).toBe(1500)
  })
})
