// FE8 row 1 (the timed half): the receipt tape's printed length, and the send's counts, as pure
// functions of seconds since their cue. The scroll mapping (story.test.ts) says when a cue fires;
// these say what is on the paper and on the belt a moment later, so the counters beside them
// can be exact instead of approximating a running animation.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import DpTape from '@/components/ds/DpTape.vue'
import { EXAMPLE } from './example'
import { EMAIL_HEAD, EMAIL_LABEL, EMAIL_PAPER, emailTape, idleSend, SEND_SECONDS, sendAt, smsTape, tapeAt } from './run'

const range = (n: number) => Array.from({ length: n }, (_, i) => i)

describe('the SMS tape (counts 118 as it prints)', () => {
  const plan = smsTape()
  const PER = 0.17

  it('is the mock\'s paper: the head, the five rows of the SMS wrapped at 30, and the cut', () => {
    expect(plan.lines.map((l) => l.kind)).toEqual(['head', 'row', 'row', 'row', 'row', 'row', 'cut'])
    expect(plan.lines[1]!.text).toBe('Selam {{first_name}},')
    expect(plan.lines[5]!.text).toBe('Kaçırma, gece yarısı bitiyor.')
  })

  it('has printed nothing before its cue and every line at the end, and the characters it has counted by then are the SMS\'s', () => {
    expect(tapeAt(plan, PER, 0).lines).toBe(1)
    expect(tapeAt(plan, PER, 60).lines).toBe(plan.lines.length)
    expect(tapeAt(plan, PER, 60).chars).toBe(EXAMPLE.copy.smsChars)
  })

  it('the head counts nothing, so the first characters come with the first row of text', () => {
    expect(tapeAt(plan, PER, 0).chars).toBe(0)
    expect(tapeAt(plan, PER, PER).chars).toBe(Array.from('Selam Zeynep,').length)
  })

  it('the printed length never goes down as time passes, and never beyond the paper', () => {
    let last = -1
    let lastLines = 0
    for (const t of range(400).map((i) => i * 0.01)) {
      const s = tapeAt(plan, PER, t)
      expect(s.chars).toBeGreaterThanOrEqual(last)
      expect(s.lines).toBeGreaterThanOrEqual(lastLines)
      expect(s.lines).toBeLessThanOrEqual(plan.lines.length)
      last = s.chars
      lastLines = s.lines
    }
  })

  it('a soft wrap between two counted rows is one character, the space the SMS has there', () => {
    // 5 rows of text: their characters plus 4 spaces are the 118 of the rendered SMS.
    const rows = plan.lines.filter((l) => l.kind === 'row')
    expect(rows.reduce((n, l) => n + l.chars, 0) + (rows.length - 1)).toBe(EXAMPLE.copy.smsChars)
  })
})

describe('the email tape (counts only the subject, 50)', () => {
  const plan = emailTape()

  it('prints the subject, then the body, and the counter stops at the subject\'s length', () => {
    expect(tapeAt(plan, 0.12, 0).chars).toBe(0)
    expect(tapeAt(plan, 0.12, 60).chars).toBe(EXAMPLE.copy.subjectChars)
    expect(tapeAt(plan, 0.12, 60).lines).toBe(plan.lines.length)
  })

  it('the body\'s rows count nothing (body has no limit)', () => {
    const subjectLines = plan.lines.filter((l) => l.kind === 'row' && l.chars > 0).length
    expect(subjectLines).toBe(2)
    expect(plan.lines.filter((l) => l.kind === 'row').length).toBeGreaterThan(subjectLines)
  })

  it('is the paper a DpTape shows for the same text: one line per row of its markup, in the same order', async () => {
    const w = mount(DpTape, { props: { mode: 'replay', text: EMAIL_PAPER, head: EMAIL_HEAD, label: EMAIL_LABEL, vars: { first_name: 'Zeynep' } } })
    const printed = w.findAll('.dp-receipt__paper > .dp-receipt__row')
    expect(printed.map((r) => r.classes().includes('dp-receipt__cut') ? 'cut' : r.classes().includes('dp-receipt__lab') ? 'label' : r.classes().includes('dp-receipt__head') ? 'head' : 'row')).toEqual(plan.lines.map((l) => l.kind))
    w.unmount()
  })
})

describe('the send run: the conveyor\'s count, the clock, the outcome', () => {
  const T = range(1400).map((i) => i * 0.01)

  it('takes the SMS 11.02 s plus the one second of 429, and ends at the clock time of the story', () => {
    expect(SEND_SECONDS).toBeCloseTo(12.02, 5)
    expect(sendAt(SEND_SECONDS).clock).toBe(EXAMPLE.run.endedAt)
    expect(sendAt(0).clock).toBe(EXAMPLE.run.startedAt)
  })

  it('before its cue it is idle: everything queued, the belts say queued, only the approval is in the log', () => {
    const idle = idleSend()
    expect(idle.queue).toBe(EXAMPLE.messages)
    expect(idle.rate.sms.kind).toBe('queued')
    expect(idle.rate.email.kind).toBe('queued')
    expect(idle.log.map((l) => l.at)).toEqual([EXAMPLE.run.approvedAt])
    expect(idle.clock).toBe(EXAMPLE.run.startedAt)
  })

  it('starts with everything queued and ends with everything sent', () => {
    const s0 = sendAt(0)
    expect(s0.queue).toBe(EXAMPLE.messages)
    expect(s0.sms.sent).toBe(0)
    expect(s0.email.sent).toBe(0)
    expect(s0.done).toBe(false)
    const end = sendAt(SEND_SECONDS)
    expect(end.sms.sent).toBe(EXAMPLE.audience.sms)
    expect(end.email.sent).toBe(EXAMPLE.audience.email)
    expect(end.queue).toBe(0)
    expect(end.done).toBe(true)
  })

  it('the sent counts never go down and never pass their channel\'s total', () => {
    let sms = -1
    let email = -1
    for (const t of T) {
      const s = sendAt(t)
      expect(s.sms.sent).toBeGreaterThanOrEqual(sms)
      expect(s.email.sent).toBeGreaterThanOrEqual(email)
      expect(s.sms.sent).toBeLessThanOrEqual(EXAMPLE.audience.sms)
      expect(s.email.sent).toBeLessThanOrEqual(EXAMPLE.audience.email)
      expect(s.queue).toBe(EXAMPLE.messages - s.sms.sent - s.email.sent)
      sms = s.sms.sent
      email = s.email.sent
    }
  })

  it('the rate is the cap: never more than 100 a second per channel, and the 429 holds SMS for one second', () => {
    const at = (t: number) => sendAt(t)
    expect(at(1).sms.sent - at(0).sms.sent).toBeLessThanOrEqual(EXAMPLE.rate)
    const { pauseAt, pauseFor } = EXAMPLE.run
    expect(at(pauseAt).sms.sent).toBe(at(pauseAt + pauseFor).sms.sent)
    expect(at(pauseAt + 0.5).sms.paused).toBe(true)
    expect(at(pauseAt - 0.01).sms.paused).toBe(false)
    expect(at(pauseAt + pauseFor + 0.01).sms.paused).toBe(false)
    // email is not held by SMS's 429
    expect(at(pauseAt + 0.5).email.sent).toBeGreaterThan(at(pauseAt).email.sent)
    for (const t of T) {
      const a = sendAt(t)
      const b = sendAt(t + 1)
      expect(b.sms.sent - a.sms.sent).toBeLessThanOrEqual(EXAMPLE.rate)
      expect(b.email.sent - a.email.sent).toBeLessThanOrEqual(EXAMPLE.rate)
    }
  })

  it('the outcome never counts more than was sent, never goes down, and at the end is the example\'s', () => {
    let last = { delivered: -1, undelivered: -1, failed: -1, retried: -1 }
    for (const t of T) {
      const s = sendAt(t)
      const { delivered, undelivered, failed, retried } = s.tally
      expect(delivered + undelivered + failed).toBeLessThanOrEqual(s.sms.sent)
      expect(delivered).toBeGreaterThanOrEqual(last.delivered)
      expect(undelivered).toBeGreaterThanOrEqual(last.undelivered)
      expect(failed).toBeGreaterThanOrEqual(last.failed)
      expect(retried).toBeGreaterThanOrEqual(last.retried)
      expect(s.tally.duplicates).toBe(0)
      last = { delivered, undelivered, failed, retried }
    }
    expect(sendAt(SEND_SECONDS).tally).toEqual(EXAMPLE.tally)
  })

  it('the log fills in the order things happened, newest first, and ends as the example\'s', () => {
    expect(sendAt(0).log.map((l) => l.at)).toEqual([EXAMPLE.run.approvedAt])
    expect(sendAt(3.1).log.map((l) => l.at)).toEqual(['14:02:09', EXAMPLE.run.approvedAt])
    expect(sendAt(5.1).log.map((l) => l.at)).toEqual(['14:02:11', '14:02:09', EXAMPLE.run.approvedAt])
    expect(sendAt(6.1).log.map((l) => l.at)).toEqual(['14:02:12', '14:02:11', '14:02:09', EXAMPLE.run.approvedAt])
    expect(sendAt(SEND_SECONDS).log).toEqual(EXAMPLE.run.log)
  })

  it('the tags of the belts appear with their event: 503 after 3 s, 429 with the pause', () => {
    expect(sendAt(2.9).tags).toEqual({ tooMany: false, unavailable: false })
    expect(sendAt(3.1).tags).toEqual({ tooMany: false, unavailable: true })
    expect(sendAt(5.1).tags).toEqual({ tooMany: true, unavailable: true })
  })

  it('the belts say what they are doing: queued, sending, 0/s while 429 holds SMS, done', () => {
    expect(sendAt(0).rate.sms.text).toBe('100/s')
    expect(sendAt(5.5).rate.sms).toEqual({ text: '0/s · 429', kind: 'failed' })
    expect(sendAt(5.5).rate.email.text).toBe('100/s')
    expect(sendAt(10).rate.email).toEqual({ text: 'done', kind: 'delivered' })
    expect(sendAt(10).rate.sms.text).toBe('100/s')
    expect(sendAt(SEND_SECONDS).rate.sms).toEqual({ text: 'done', kind: 'delivered' })
  })
})
