import { flushPromises } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { MessageRow } from '@/api'
import { CID, messageRow, MESSAGES } from '@/test/liveFixtures'
import { serve } from '@/test/serve'
import { PAGE, useMessageList } from './useMessageList'

// FE7 row 5: the list behind the report's reasons. The API filters by channel and state, not by code, so a list asked
// for one code is filtered here: it pages on until it has found every message the statistics counted for that reason
// (or has looked at a bounded number of pages), and says whether there are more to look at.

afterEach(() => vi.unstubAllGlobals())

const row = (n: number, code: string | null, over: Partial<MessageRow> = {}) =>
  messageRow({ id: `0190e000-0000-7000-8000-${String(n).padStart(12, '0')}`, state: 'failed', error_code: code, ...over })

/** Pages of rows keyed by the `before` cursor; each page's `next` is the cursor of the following one. */
function pages(all: MessageRow[][]) {
  const cursorOf = (i: number) => (i + 1 < all.length ? `p${i + 1}` : null)
  return serve({
    [MESSAGES]: (url) => {
      const at = url.searchParams.get('before')
      const i = at === null ? 0 : Number(at.slice(1))
      return { messages: all[i] ?? [], next: cursorOf(i) }
    },
  })
}

const list = () => useMessageList(() => CID)

describe('FE7 row 5: a list with no code is the list it was', () => {
  it('asks for one channel and state, a page of twenty, and shows what came', async () => {
    const served = pages([[row(1, 'a'), row(2, 'b')]])
    const l = list()
    await l.show({ channel: 'sms', state: 'failed' })
    expect(served.asked).toEqual([`GET ${MESSAGES}?channel=sms&state=failed&limit=${PAGE}`])
    expect(l.rows.value.map((r) => r.error_code)).toEqual(['a', 'b'])
  })
})

describe('FE7 row 5: a list for one reason', () => {
  const target = { channel: 'sms', state: 'failed', code: 'invalid_recipient', count: 3 } as const

  it('keeps only the messages that ended with that code, asking for the biggest page the API allows', async () => {
    const served = pages([[row(1, 'invalid_recipient'), row(2, 'too_many_tries'), row(3, 'invalid_recipient'), row(4, 'invalid_recipient')]])
    const l = list()
    await l.show(target)
    expect(served.asked).toEqual([`GET ${MESSAGES}?channel=sms&state=failed&limit=200`])
    expect(l.rows.value.map((r) => r.error_code)).toEqual(['invalid_recipient', 'invalid_recipient', 'invalid_recipient'])
  })

  it('looks on to the next page until it has found every message the statistics counted', async () => {
    const served = pages([[row(1, 'invalid_recipient'), row(2, 'other')], [row(3, 'other')], [row(4, 'invalid_recipient'), row(5, 'invalid_recipient')]])
    const l = list()
    await l.show(target)
    expect(served.asked).toHaveLength(3)
    expect(l.rows.value).toHaveLength(3)
    expect(l.next.value).toBeNull()
    expect(l.status.value).toBe('ready')
  })

  it('stops when it has found them all, though the API has more pages: there is nothing more to find', async () => {
    const served = pages([[row(1, 'invalid_recipient'), row(2, 'invalid_recipient'), row(3, 'invalid_recipient')], [row(4, 'other')]])
    const l = list()
    await l.show(target)
    expect(served.asked).toHaveLength(1)
    expect(l.next.value).toBeNull()
  })

  it('looks at a bounded number of pages and offers "show more" for the rest, which carries on from where it stopped', async () => {
    const empty = Array.from({ length: 12 }, (_, i) => [row(100 + i, 'other')])
    const served = pages([...empty.slice(0, 11), [row(1, 'invalid_recipient'), row(2, 'invalid_recipient'), row(3, 'invalid_recipient')]])
    const l = list()
    await l.show(target)
    expect(served.asked).toHaveLength(10)
    expect(l.rows.value).toHaveLength(0)
    expect(l.next.value).toBe('p10')
    await l.more()
    expect(served.asked).toHaveLength(12)
    expect(l.rows.value).toHaveLength(3)
    expect(l.next.value).toBeNull()
  })

  it('is empty, not an error, when none of the messages has the code', async () => {
    pages([[row(1, 'other')]])
    const l = list()
    await l.show(target)
    expect(l.rows.value).toEqual([])
    expect(l.status.value).toBe('ready')
  })

  it('without a count it looks through every page, because it cannot know when it has them all', async () => {
    const served = pages([[row(1, 'invalid_recipient')], [row(2, 'other')], [row(3, 'invalid_recipient')]])
    const l = list()
    await l.show({ channel: 'sms', state: 'failed', code: 'invalid_recipient' })
    expect(served.asked).toHaveLength(3)
    expect(l.rows.value).toHaveLength(2)
  })

  it('drops the answer of a target that was replaced before it came', async () => {
    let release: () => void = () => undefined
    const held = new Promise<void>((r) => (release = r))
    serve({ [MESSAGES]: async (url) => (url.searchParams.get('state') === 'failed' ? (await held, { messages: [row(1, 'invalid_recipient')], next: null }) : { messages: [], next: null }) })
    const l = list()
    const first = l.show(target)
    await flushPromises()
    await l.show({ channel: 'sms', state: 'skipped' })
    release()
    await first
    expect(l.rows.value).toEqual([])
  })
})
