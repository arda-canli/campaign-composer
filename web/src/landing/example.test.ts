// FE8 row 4: the story's example data is one set of numbers, and it adds up. Every figure the
// page prints comes from EXAMPLE, so a wrong sum here is a wrong sum on the landing page.
import { describe, expect, it } from 'vitest'
import { counterGSM } from '@/motion'
import { renderTemplate } from '@/components/ds'
import { EXAMPLE } from './example'

const { audience: a } = EXAMPLE
const NAME = { first_name: EXAMPLE.copy.name }

describe('the audience numbers add up', () => {
  it('the legend groups sum to the audience, and the channels are the groups they contain', () => {
    expect(a.both + a.smsOnly + a.emailOnly).toBe(a.people)
    expect(a.both + a.smsOnly).toBe(a.sms)
    expect(a.both + a.emailOnly).toBe(a.email)
  })

  it('"not in audience" is everyone else, of the population', () => {
    expect(a.outside).toBe(EXAMPLE.population - a.people)
    expect(EXAMPLE.population).toBe(5000)
  })

  it('the messages queued are one per consented channel per person', () => {
    expect(EXAMPLE.messages).toBe(a.sms + a.email)
  })

  it('each rule condition narrows the audience, and the last level is the audience', () => {
    const levels = EXAMPLE.levels
    expect(levels).toHaveLength(EXAMPLE.rule.length + 1)
    expect(levels[0]).toBe(EXAMPLE.population)
    expect(levels[levels.length - 1]).toBe(a.people)
    for (let i = 1; i < levels.length; i++) expect(levels[i], `level ${i}`).toBeLessThan(levels[i - 1]!)
  })

  it('the consent chip is the system\'s and the last one', () => {
    expect(EXAMPLE.rule.map((r) => !!r.system)).toEqual([false, false, false, true])
  })
})

describe('the send numbers add up', () => {
  const t = EXAMPLE.tally
  it('the SMS outcome is the SMS audience: delivered, undelivered and failed leave nothing over', () => {
    expect(t.delivered + t.undelivered + t.failed).toBe(a.sms)
  })

  it('a retry is not a duplicate, and the example has none', () => {
    expect(t.retried).toBeGreaterThan(0)
    expect(t.duplicates).toBe(0)
  })

  it('the pacing figures follow from the counts and the rate: 1,102 at 100/s is about 11 s, 968 about 10 s', () => {
    expect(EXAMPLE.rate).toBe(100)
    expect(Math.round(a.sms / EXAMPLE.rate)).toBe(11)
    expect(Math.round(a.email / EXAMPLE.rate)).toBe(10)
  })

  it('the run ends at the clock time the story shows: the start, the SMS time and the one second of 429', () => {
    const r = EXAMPLE.run
    const [h, m, s] = r.startedAt.split(':').map(Number) as [number, number, number]
    const seconds = Math.floor(a.sms / EXAMPLE.rate + r.pauseFor)
    expect(`${h}:${String(m).padStart(2, '0')}:${String(s + seconds).padStart(2, '0')}`).toBe(r.endedAt)
    expect(r.pauseAt).toBeLessThan(a.sms / EXAMPLE.rate)
  })

  it('the log of the run is in the order it happened: the pause is at its pauseAt and the resume one pauseFor later', () => {
    const r = EXAMPLE.run
    const at = (t: number) => `14:02:${String(6 + t).padStart(2, '0')}`
    expect(r.log.map((l) => l.at)).toEqual([at(6), at(5), at(3), r.approvedAt])
    expect(r.log[1]!.at).toBe(at(r.pauseAt))
    expect(r.log[0]!.at).toBe(at(r.pauseAt + r.pauseFor))
  })
})

describe('the copy is within its limits, counted after personalisation (C1)', () => {
  const c = EXAMPLE.copy
  it('the SMS is 118 characters for Zeynep, and its worst case 121, for the longest name', () => {
    expect(counterGSM(renderTemplate(c.sms, NAME)).chars).toBe(c.smsChars)
    expect(c.smsChars).toBe(118)
    expect(counterGSM(renderTemplate(c.sms, { first_name: c.longestName })).chars).toBe(c.smsWorst)
    expect(c.smsWorst).toBe(121)
    expect(c.smsWorst).toBeLessThanOrEqual(160)
  })

  it('the SMS is UCS-2 because of its Turkish letters, in two parts', () => {
    const sms = counterGSM(renderTemplate(c.sms, NAME))
    expect(sms.encoding).toBe('UCS-2')
    expect(sms.nonGsm).toContain('ı')
    expect(sms.parts).toBe(c.smsParts)
    expect(c.smsParts).toBe(2)
  })

  it('the subject is 50 characters for Zeynep, within 80', () => {
    expect(counterGSM(renderTemplate(c.subject, NAME)).chars).toBe(c.subjectChars)
    expect(c.subjectChars).toBe(50)
    expect(c.subjectChars).toBeLessThanOrEqual(80)
  })

  it('the only variable used is first_name', () => {
    for (const t of [c.sms, c.subject, c.body]) {
      const vars = [...t.matchAll(/\{\{\s*([^}]*?)\s*\}\}/g)].map((m) => m[1])
      expect(new Set(vars)).toEqual(new Set(['first_name']))
    }
  })

  it('the brief is the case\'s sentence and the count under it is its length', () => {
    expect(Array.from(EXAMPLE.brief.text).length).toBe(EXAMPLE.brief.chars)
    expect(EXAMPLE.brief.chars).toBe(137)
  })
})

describe('the data says what it is', () => {
  it('is labelled as example data', () => {
    expect(EXAMPLE.label).toBe('example data')
  })
})
