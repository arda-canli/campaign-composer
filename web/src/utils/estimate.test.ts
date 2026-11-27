import { describe, expect, it } from 'vitest'
import { durationText, segmentsToSend, sendSeconds } from './estimate'

// FE5 row 3 (segments to send) and row 8 (the pacing estimate). Both are estimates computed from
// numbers the server sent: the reach of a channel, the parts of the worst case, the pacer's target.

describe('segmentsToSend (row 3)', () => {
  it('is parts times the SMS reach, from the server numbers', () => {
    expect(segmentsToSend(2, 1102)).toBe(2204)
    expect(segmentsToSend(1, 1102)).toBe(1102)
  })

  it('is nothing when there is nobody to send to or no part to send', () => {
    expect(segmentsToSend(2, 0)).toBe(0)
    expect(segmentsToSend(0, 1102)).toBe(0)
  })
})

describe('sendSeconds (row 8)', () => {
  it('rounds up: recipients divided by the target rate, as the spec example reads (1,102 at 90/s is 13 s)', () => {
    expect(sendSeconds(1102, 90)).toBe(13)
    expect(sendSeconds(968, 90)).toBe(11)
  })

  it('is exact when it divides', () => {
    expect(sendSeconds(900, 90)).toBe(10)
  })

  it('is zero for nobody', () => {
    expect(sendSeconds(0, 90)).toBe(0)
  })

  it('has no estimate without a usable rate', () => {
    expect(sendSeconds(100, 0)).toBeNull()
    expect(sendSeconds(100, -1)).toBeNull()
    expect(sendSeconds(100, Number.NaN)).toBeNull()
  })
})

describe('durationText', () => {
  it.each([
    [0, 'under a second'],
    [13, '13 s'],
    [119, '119 s'],
    [120, '2 min'],
    [125, '2 min 5 s'],
    [3599, '59 min 59 s'],
    [3600, '1 h'],
    [4320, '1 h 12 min'],
  ])('%i seconds reads %s', (seconds, text) => {
    expect(durationText(seconds)).toBe(text)
  })
})
