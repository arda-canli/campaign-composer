import { describe, expect, it } from 'vitest'
import type { ComposeEvent } from '@/api'
import { newRun, reduceRun, type RunView } from '@/stores/composeRun'
import { BODY, ev, savedCampaign, SMS, SUBJECT, checkOf } from '@/test/composeFixtures'
import { fromProposal, fromSaved } from './proposal'
import { tapesOf } from './tapes'

const play = (events: ComposeEvent[], kind: 'brief' | 'message' = 'brief'): RunView => events.reduce(reduceRun, newRun(kind, 'x', 0))
const text = (t: ReturnType<typeof tapesOf>) => [t.sms.text, t.subject.text, t.body.text]
const sms = (n: number) => ({ field: 'sms_body', code: 'too_long_worst_case', message: `sms_body is ${n} characters for the longest first name in this audience (9 characters); the limit is 160` })

describe('tapesOf (FE4 row 3: the tapes print what was written, per field)', () => {
  it('before anything is written the paper is empty, and which channels there are is not known yet', () => {
    const t = tapesOf(play([ev.run()]), null)
    expect(text(t)).toEqual(['', '', ''])
    expect(t.channels).toBeNull()
    expect(t.sms).toMatchObject({ final: false, rejected: false })
  })

  it('while the run streams, each field is the text so far, not final, in the draft that is being written', () => {
    const t = tapesOf(play([ev.run(), ev.draft('sms_body', 'Selam {{first'), ev.draft('email_subject', 'Ko')]), null)
    expect(text(t)).toEqual(['Selam {{first', 'Ko', ''])
    expect(t.sms.final).toBe(false)
    expect(t.label).toBe('draft 1')
  })

  it('a draft that failed validation is marked rejected until the next one replaces it', () => {
    const run = play([ev.draft('sms_body', 'Selam, çok uzun'), ev.validation(false, 1, [sms(171)])])
    const t = tapesOf(run, null)
    expect(t.sms).toEqual({ text: 'Selam, çok uzun', final: false, rejected: true })
    expect(t.label).toBe('draft 2')
    const again = tapesOf(reduceRun(run, ev.draft('sms_body', 'Selam')), null)
    expect(again.sms).toEqual({ text: 'Selam', final: false, rejected: false })
  })

  it('the proposal is the final text of every field, and what the validator normalised (a channel emptied) is what shows', () => {
    const run = play([ev.draft('sms_body', 'draft text'), ev.validation(true, 0), ev.proposal({ channels: ['sms'], email_subject: '', email_body: '' }), ev.done('proposed')])
    const t = tapesOf(run, fromProposal(run.proposal!))
    expect(t.sms).toEqual({ text: SMS, final: true, rejected: false })
    expect(text(t)).toEqual([SMS, '', ''])
    expect(t.channels).toEqual(['sms'])
  })

  it('a proposal is named for the version it was saved as, not for the draft of its run: the second proposal of a conversation is not "draft 1"', () => {
    const run = play([ev.validation(false, 1, [sms(171)]), ev.validation(true, 1), ev.proposal({ version: 3 }), ev.done('proposed')])
    expect(tapesOf(run, fromProposal(run.proposal!)).label).toBe('v3')
  })

  it('a reload shows the saved draft, final, named for the version it is', () => {
    const view = fromSaved(savedCampaign(), checkOf())!
    const t = tapesOf(null, view)
    expect(text(t)).toEqual([SMS, SUBJECT, BODY])
    expect(t.sms.final).toBe(true)
    expect(t.label).toBe('saved v2')
    expect(t.channels).toEqual(['sms', 'email'])
  })

  it('a refinement that has not written anything yet still shows the draft it will replace', () => {
    const view = fromSaved(savedCampaign(), checkOf())!
    const t = tapesOf(play([ev.run()], 'message'), view)
    expect(text(t)).toEqual([SMS, SUBJECT, BODY])
    expect(t.sms.final).toBe(true)
  })

  it('and prints the new text over it as it arrives: a field that has been written shows the new text, one that has not keeps the old', () => {
    const view = fromSaved(savedCampaign(), checkOf())!
    const t = tapesOf(play([ev.run(), ev.draft('sms_body', 'Kısa')], 'message'), view)
    expect(text(t)).toEqual(['Kısa', SUBJECT, BODY])
    expect(t.sms.final).toBe(false)
    expect(t.subject.final).toBe(true)
  })

  it('a refinement that was stopped or failed leaves the draft at its previous version, whatever it had written', () => {
    const view = fromSaved(savedCampaign(), checkOf())!
    const run = play([ev.run(), ev.draft('sms_body', 'Kısa'), ev.done('canceled')], 'message')
    expect(text(tapesOf(run, view))).toEqual([SMS, SUBJECT, BODY])
  })

  it('a first run that failed keeps what it wrote on the paper, marked rejected: it is the evidence of why', () => {
    const run = play([ev.draft('sms_body', 'Selam çok uzun'), ev.validation(false, 3, [sms(163)]), ev.error('invalid_after_repairs', 'x'), ev.done('failed')])
    const t = tapesOf(run, null)
    expect(t.sms).toEqual({ text: 'Selam çok uzun', final: true, rejected: true })
  })

  it('a first run that was stopped keeps what it wrote, finished, not rejected: nobody said it was wrong', () => {
    const run = play([ev.draft('sms_body', 'Selam'), ev.done('canceled')])
    expect(tapesOf(run, null).sms).toEqual({ text: 'Selam', final: true, rejected: false })
  })

  it('nothing at all: three empty fields', () => {
    expect(text(tapesOf(null, null))).toEqual(['', '', ''])
  })
})
