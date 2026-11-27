import { describe, expect, it } from 'vitest'
import { ApiError, ClientCode } from '@/api'
import { problemText } from './errors'

describe('problemText: what a marketer reads when a call failed', () => {
  it('is the problem document\'s detail, as the server wrote it', () => {
    const e = new ApiError({ status: 503, code: 'unavailable', title: 'Service Unavailable', detail: 'the numbers of this campaign could not be read; try again in a moment' })
    expect(problemText(e)).toBe('the numbers of this campaign could not be read; try again in a moment')
  })

  it('keeps the friendly sentence of a network failure', () => {
    const e = new ApiError({ status: 0, code: ClientCode.Network, detail: 'We could not reach the server. Check your connection and try again.' })
    expect(problemText(e)).toBe('We could not reach the server. Check your connection and try again.')
  })

  it('never shows a bare status line: a proxy\'s HTML 502 says it could not read the answer', () => {
    const e = new ApiError({ status: 502, code: ClientCode.UnexpectedResponse, detail: 'Bad Gateway' })
    expect(problemText(e)).not.toContain('Bad Gateway')
    expect(problemText(e)).toMatch(/could not read/i)
  })

  it('falls back to a sentence when a problem has no detail, and never to "HTTP 500" or "Error 500"', () => {
    const e = new ApiError({ status: 500 })
    expect(problemText(e)).not.toMatch(/HTTP|Error 500|500/)
    expect(problemText(e)).toMatch(/try again/i)
  })

  it('handles an error that is not ours', () => {
    expect(problemText(new Error('boom'))).toMatch(/try again/i)
    expect(problemText('boom')).toMatch(/try again/i)
  })
})
