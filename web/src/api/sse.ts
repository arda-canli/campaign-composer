// An incremental Server-Sent Events parser, written to the WHATWG HTML
// standard's "event stream interpretation". The compose route answers a POST
// with SSE, so EventSource (GET only) cannot read it and we parse the bytes of
// a fetch body ourselves. Chunk boundaries fall anywhere: inside a line, inside
// a CRLF, inside a multi-byte UTF-8 character.

export interface SSEMessage {
  /** The `event:` field, "message" when the block had none. */
  event: string
  /** The `data:` lines joined with "\n". */
  data: string
  /** The last `id:` seen on this stream (it persists across events), "" if none. */
  id: string
}

export class SSEParser {
  /** The reconnection delay from the latest valid `retry:` line, in ms. */
  retry: number | undefined = undefined
  /** The last event id the stream set. */
  lastEventId = ''

  // stream: true makes the decoder keep the head of a split multi-byte character until its tail arrives.
  private readonly decoder = new TextDecoder('utf-8')
  // Text after the last line end: the start of a line whose end has not arrived.
  private buffer = ''
  // The previous chunk ended in CR. If the next one starts with LF, the pair is one CRLF, not a CR and a blank line.
  private skipLF = false
  private eventType = ''
  private dataLines: string[] = []

  /**
   * Feeds the next chunk and returns the events it completed. An event that the
   * stream ends in the middle of is never returned: the standard drops it, and
   * for us it means a torn write.
   */
  push(chunk: Uint8Array | string): SSEMessage[] {
    const text = typeof chunk === 'string' ? chunk : this.decoder.decode(chunk, { stream: true })
    let buf = this.buffer + text
    if (this.skipLF && buf.length > 0) {
      if (buf.startsWith('\n')) buf = buf.slice(1)
      this.skipLF = false
    }

    const out: SSEMessage[] = []
    let start = 0
    for (let i = 0; i < buf.length; i++) {
      const c = buf[i]
      if (c !== '\n' && c !== '\r') continue
      const line = buf.slice(start, i)
      if (c === '\r') {
        if (i + 1 === buf.length) this.skipLF = true
        else if (buf[i + 1] === '\n') i++
      }
      start = i + 1
      this.line(line, out)
    }
    this.buffer = buf.slice(start)
    return out
  }

  private line(line: string, out: SSEMessage[]): void {
    if (line === '') {
      // A blank line ends the event. Nothing to dispatch without a data line: an
      // event of only `event:` or `id:` lines is not one.
      if (this.dataLines.length > 0) {
        out.push({ event: this.eventType || 'message', data: this.dataLines.join('\n'), id: this.lastEventId })
      }
      this.eventType = ''
      this.dataLines = []
      return
    }
    if (line.startsWith(':')) return // a comment: the keep-alive lines of our streams

    const colon = line.indexOf(':')
    const field = colon === -1 ? line : line.slice(0, colon)
    let value = colon === -1 ? '' : line.slice(colon + 1)
    if (value.startsWith(' ')) value = value.slice(1) // exactly one leading space is not part of the value

    switch (field) {
      case 'event':
        this.eventType = value
        break
      case 'data':
        this.dataLines.push(value)
        break
      case 'id':
        if (!value.includes('\0')) this.lastEventId = value
        break
      case 'retry':
        if (/^\d+$/.test(value)) this.retry = Number(value)
        break
      default:
        // Unknown fields are ignored, as the standard says.
        break
    }
  }
}
