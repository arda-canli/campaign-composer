import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  BRIEF,
  campaignOf,
  CART_DESCRIPTION,
  checkOf,
  CID,
  customer,
  ev,
  funnelOf,
  happyRun,
  sampleOf,
  savedCampaign,
  SMS,
} from '@/test/composeFixtures'
import { composeResponse, liveCompose } from '@/test/composeStream'
import { problemResponse } from '@/test/helpers'
import { serve, type Served } from '@/test/serve'
import { outcomeOf } from './composeRun'
import { useComposeStore } from './compose'

const NOW = new Date('2026-11-27T12:00:00Z')
const COMPOSE = `POST /v1/campaigns/${CID}/compose`
const CANCEL = `POST /v1/campaigns/${CID}/compose/cancel`

beforeEach(() => {
  setActivePinia(createPinia())
  // Only the clock is the test's (the time of a turn); promises and streams stay real.
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
})
afterEach(() => vi.useRealTimers())

/** The backend of the screen. Anything a test does not plan for fails loudly (a request it did not mean). */
function backend(extra: Parameters<typeof serve>[0] = {}): Served {
  return serve({
    'POST /v1/campaigns': () => campaignOf(),
    [`/v1/campaigns/${CID}`]: () => campaignOf(),
    [`/v1/campaigns/${CID}/funnel`]: () => funnelOf(),
    [`/v1/campaigns/${CID}/sample`]: () => sampleOf(),
    [`POST /v1/campaigns/${CID}/check`]: () => checkOf(),
    ...extra,
  })
}

/** The JSON body of the n-th request to a route. */
function bodyOf(served: Served, key: string, n = 0): unknown {
  const [method, path] = key.split(' ') as [string, string]
  const calls = served.mock.mock.calls.filter(([url, init]) => String(url).split('?')[0] === path && (init?.method ?? 'GET') === method)
  const init = calls[n]?.[1]
  return init?.body === undefined ? undefined : JSON.parse(String(init.body))
}
const asked = (served: Served, method: string, path: string) => served.to(path, method).length
/** The reads of exactly this path: `served.to` matches by prefix, which would count the funnel and the sample too. */
const readsOf = (served: Served, path: string) => served.asked.filter((a) => a.split('?')[0] === `GET ${path}`)

async function opened(extra: Parameters<typeof serve>[0] = {}) {
  const served = backend(extra)
  const store = useComposeStore()
  await store.open(CID)
  return { served, store }
}

describe('createCampaign (FE4 row 2: the brief)', () => {
  it('creates the campaign from the brief as typed and remembers it', async () => {
    const served = backend()
    const store = useComposeStore()
    const id = await store.createCampaign(BRIEF)
    expect(id).toBe(CID)
    expect(bodyOf(served, 'POST /v1/campaigns')).toEqual({ brief: BRIEF })
    expect(store.campaignId).toBe(CID)
    expect(store.campaign?.brief).toBe(BRIEF)
    expect(store.creating).toBe(false)
    expect(store.briefError).toBeNull()
  })

  it('sends the brief trimmed, which is what the campaign then keeps', async () => {
    const served = backend()
    await useComposeStore().createCampaign(`  ${BRIEF}\n`)
    expect(bodyOf(served, 'POST /v1/campaigns')).toEqual({ brief: BRIEF })
  })

  it('refuses an empty brief without asking the server, and says what to write', async () => {
    const served = backend()
    const store = useComposeStore()
    expect(await store.createCampaign('  \n ')).toBeNull()
    expect(store.briefError).toBe('Write one sentence about who should hear from you and why.')
    expect(served.asked).toEqual([])
  })

  it('refuses a brief of more than 1,000 characters, counted as the server counts them (code points)', async () => {
    const served = backend()
    const store = useComposeStore()
    expect(await store.createCampaign('a'.repeat(1001))).toBeNull()
    expect(store.briefError).toBe('The brief is 1,001 characters; the limit is 1,000.')
    expect(served.asked).toEqual([])
    // 1,000 characters outside the BMP are 2,000 UTF-16 units and still within the limit.
    expect(await store.createCampaign('😀'.repeat(1000))).toBe(CID)
  })

  it('a second press with the same brief uses the campaign it already made (a retry after a failed first run)', async () => {
    const served = backend()
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    expect(await store.createCampaign(BRIEF)).toBe(CID)
    expect(asked(served, 'POST', '/v1/campaigns')).toBe(1)
  })

  it('an edited brief is a new campaign: the stored brief of the old one cannot be changed', async () => {
    const other = '0190e000-0000-7000-8000-0000000000c2'
    let n = 0
    const served = backend({ 'POST /v1/campaigns': () => campaignOf({ id: n++ === 0 ? CID : other }) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    expect(await store.createCampaign('Another brief')).toBe(other)
    expect(asked(served, 'POST', '/v1/campaigns')).toBe(2)
    expect(store.campaignId).toBe(other)
  })

  it('shows the server\'s own sentence when it refuses the brief', async () => {
    backend({
      'POST /v1/campaigns': () =>
        problemResponse(422, { code: 'invalid_request', detail: 'the request has problems', errors: [{ field: 'brief', code: 'required', message: 'write what the campaign should do' }] }),
    })
    const store = useComposeStore()
    expect(await store.createCampaign(BRIEF)).toBeNull()
    expect(store.briefError).toBe('write what the campaign should do')
    expect(store.creating).toBe(false)
  })

  it('any other failure is said in words, not as a status', async () => {
    backend({ 'POST /v1/campaigns': () => problemResponse(500, { code: 'internal', detail: 'something went wrong on our side; try again' }) })
    const store = useComposeStore()
    expect(await store.createCampaign(BRIEF)).toBeNull()
    expect(store.briefError).toBe('something went wrong on our side; try again')
  })
})

describe('compose a brief (FE4 row 2, row 3: the run, live)', () => {
  it('starts the stream with exactly {brief} and puts the run in the thread with the time it was sent', async () => {
    const served = backend({ [COMPOSE]: () => composeResponse(happyRun()) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    expect(bodyOf(served, COMPOSE)).toEqual({ brief: BRIEF })
    expect(store.runs).toHaveLength(1)
    expect(store.runs[0]).toMatchObject({ kind: 'brief', text: BRIEF, at: NOW.getTime(), runId: 'run-1', end: 'proposed' })
  })

  it('shows the run as it arrives: streaming until the done event, each event on screen as soon as it is read', async () => {
    const live = liveCompose()
    backend({ [COMPOSE]: () => live.response })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    const done = store.compose('brief', BRIEF)
    await flushPromises()
    expect(store.streaming).toBe(true)
    expect(store.last?.runId).toBeNull()

    live.push([ev.run(), ev.step(1, 'count_audience', 'start', { summary: CART_DESCRIPTION })])
    await flushPromises()
    expect(store.last?.slip.map((r) => [r.tool, r.state])).toEqual([['count_audience', 'running']])
    live.push([ev.step(1, 'count_audience', 'done'), ev.audience()])
    await flushPromises()
    expect(store.last?.audiences[0]).toMatchObject({ total: 1284, sms: 1102, email: 968 })
    expect(store.streaming).toBe(true)

    live.push([ev.draft('sms_body', 'Selam {{first'), ev.draft('sms_body', SMS)])
    await flushPromises()
    expect(store.last?.drafts.sms_body?.text).toBe(SMS)

    live.push([ev.validation(true, 0), ev.proposal(), ev.done('proposed')])
    live.close()
    await done
    expect(store.streaming).toBe(false)
    expect(outcomeOf(store.last!)).toBe('proposed')
  })

  it('what Claude proposed becomes the proposal on screen, and the conversation exists from then on', async () => {
    backend({ [COMPOSE]: () => composeResponse(happyRun()) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    expect(store.hasConversation).toBe(false)
    expect(store.proposal).toBeNull()
    await store.compose('brief', BRIEF)
    expect(store.proposal).toMatchObject({ source: 'run', version: 2, count: { total: 1284 } })
    expect(store.hasConversation).toBe(true)
    expect(store.hasSaved).toBe(true)
  })

  it('clears the box the text came from when the run starts, and not before: a refused request keeps what was typed', async () => {
    const live = liveCompose()
    backend({ [COMPOSE]: () => live.response })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    store.refineText = 'make it shorter'
    const done = store.compose('message', 'make it shorter')
    await flushPromises()
    expect(store.refineText).toBe('make it shorter')
    live.push(ev.run())
    await flushPromises()
    expect(store.refineText).toBe('')
    live.push(ev.done('canceled'))
    live.close()
    await done
  })

  it('only one run at a time: a second compose while one streams asks nothing', async () => {
    const live = liveCompose()
    const served = backend({ [COMPOSE]: () => live.response })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    const first = store.compose('brief', BRIEF)
    await flushPromises()
    await store.compose('message', 'again')
    expect(asked(served, 'POST', `/v1/campaigns/${CID}/compose`)).toBe(1)
    live.push(ev.done('canceled'))
    live.close()
    await first
  })

  it('asks nothing before there is a campaign', async () => {
    const served = backend()
    await useComposeStore().compose('brief', BRIEF)
    expect(served.asked).toEqual([])
  })
})

describe('the proposal\'s insight (FE4 row 5)', () => {
  it('reads the funnel and the sample once the proposal is saved, for the version it was saved as', async () => {
    const served = backend({ [COMPOSE]: () => composeResponse(happyRun()) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    await flushPromises()
    expect(served.to(`/v1/campaigns/${CID}/funnel`)).toHaveLength(1)
    expect(served.to(`/v1/campaigns/${CID}/sample`)).toHaveLength(1)
    expect(served.asked.find((a) => a.includes('/sample'))).toContain('limit=5')
    expect(store.funnel).toMatchObject({ status: 'ready', version: 2 })
    expect(store.funnel.data?.narrowest).toBe(0)
    expect(store.sample).toMatchObject({ status: 'ready', version: 2 })
    expect(store.sample.data?.customers[0]?.first_name).toBe('Elif')
  })

  it('reads them before the proposal only if there is none: a run that does not propose reads nothing', async () => {
    const served = backend({ [COMPOSE]: () => composeResponse([ev.run(), ev.question(), ev.done('question')]) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    await flushPromises()
    expect(served.to(`/v1/campaigns/${CID}/funnel`)).toHaveLength(0)
    expect(store.funnel.status).toBe('idle')
  })

  it('a funnel the crm could not count is an error of its own: the sample and the proposal are still there', async () => {
    backend({
      [COMPOSE]: () => composeResponse(happyRun()),
      [`/v1/campaigns/${CID}/funnel`]: () => problemResponse(503, { code: 'unavailable', detail: 'the audience service could not answer; try again in a moment' }),
    })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    await flushPromises()
    expect(store.funnel).toMatchObject({ status: 'error', data: null })
    expect(store.funnel.error?.status).toBe(503)
    expect(store.sample.status).toBe('ready')
    expect(store.proposal).not.toBeNull()
  })

  it('an answer that comes late for an older proposal is dropped, not shown against the newer one', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    let n = 0
    backend({
      [COMPOSE]: () => composeResponse(happyRun()),
      [`/v1/campaigns/${CID}/funnel`]: async () => {
        const mine = n++
        if (mine === 0) await gate
        return funnelOf({ rule_version: mine === 0 ? 2 : 3 })
      },
    })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    await flushPromises() // the first funnel is waiting at the gate
    await store.compose('message', 'again')
    await flushPromises() // the second, fresh funnel has landed
    expect(store.funnel.data?.rule_version).toBe(3)
    release()
    await flushPromises()
    expect(store.funnel.data?.rule_version).toBe(3)
  })
})

describe('refine and answer (FE4 row 6)', () => {
  const proposed = () => composeResponse(happyRun())

  it('a refinement is sent as {message}, and its run joins the thread after the first', async () => {
    let call = 0
    const served = backend({ [COMPOSE]: () => (call++ === 0 ? proposed() : composeResponse(happyRun({ version: 3 }))) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    store.refineText = '  Make the SMS shorter  '
    await store.refine()
    expect(bodyOf(served, COMPOSE, 1)).toEqual({ message: 'Make the SMS shorter' })
    expect(store.runs.map((r) => [r.kind, r.text])).toEqual([['brief', BRIEF], ['message', 'Make the SMS shorter']])
    // The slip of the second run starts again at call 1: it is a run of its own.
    expect(store.runs[1]?.slip[0]?.key).toBe('1')
    expect(store.proposal?.version).toBe(3)
  })

  it('a blank refinement asks nothing', async () => {
    const served = backend({ [COMPOSE]: () => proposed() })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    store.refineText = '   '
    await store.refine()
    expect(asked(served, 'POST', `/v1/campaigns/${CID}/compose`)).toBe(1)
  })

  it('a question ends the run, shows no proposal, and the answer goes back as {answer}', async () => {
    let call = 0
    const served = backend({
      [COMPOSE]: () => (call++ === 0 ? composeResponse([ev.run(), ev.step(1, 'ask_marketer', 'start'), ev.step(1, 'ask_marketer', 'done'), ev.question('Which city do you mean?'), ev.done('question')]) : proposed()),
    })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    expect(store.last?.question).toBe('Which city do you mean?')
    expect(outcomeOf(store.last!)).toBe('asked')
    expect(store.questionOpen).toBe(true)
    expect(store.proposal).toBeNull()
    expect(store.hasConversation).toBe(true)

    store.answerText = 'İstanbul'
    await store.answer()
    expect(bodyOf(served, COMPOSE, 1)).toEqual({ answer: 'İstanbul' })
    expect(store.questionOpen).toBe(false)
    expect(store.runs).toHaveLength(2)
    expect(store.proposal).not.toBeNull()
  })

  it('a refused answer ("no question pending") means the question is not open', async () => {
    backend({ [COMPOSE]: () => problemResponse(422, { code: 'no_question', detail: 'Claude has not asked anything; send a message instead' }) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    store.answerText = 'İstanbul'
    await store.answer()
    expect(store.questionOpen).toBe(false)
    expect(store.answerText).toBe('İstanbul')
  })
})

describe('Stop (FE4 row 7)', () => {
  async function running() {
    const live = liveCompose()
    const served = backend({ [COMPOSE]: () => live.response, [CANCEL]: () => ({ run_id: 'run-1' }) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    const done = store.compose('brief', BRIEF)
    await flushPromises()
    live.push([ev.run(), ev.step(1, 'count_audience', 'start')])
    await flushPromises()
    return { live, served, store, done }
  }

  it('calls the cancel route, and the run ends on its own stream as stopped, with nothing claimed as saved', async () => {
    const { live, served, store, done } = await running()
    const stopping = store.stop()
    await flushPromises()
    expect(served.to(`/v1/campaigns/${CID}/compose/cancel`, 'POST')).toHaveLength(1)
    expect(store.stopping).toBe(true)
    live.push(ev.done('canceled'))
    live.close()
    await Promise.all([stopping, done])
    expect(outcomeOf(store.last!)).toBe('canceled')
    expect(store.stopping).toBe(false)
    expect(store.hasSaved).toBe(false)
    expect(store.proposal).toBeNull()
  })

  it('asks once however many times it is pressed', async () => {
    const { live, served, store, done } = await running()
    void store.stop()
    void store.stop()
    await flushPromises()
    expect(served.to(`/v1/campaigns/${CID}/compose/cancel`, 'POST')).toHaveLength(1)
    live.push(ev.done('canceled'))
    live.close()
    await done
  })

  it('a run that has just finished answers 409: that is not an error to show', async () => {
    const { live, store, done } = await running()
    backend({
      [COMPOSE]: () => live.response,
      [CANCEL]: () => problemResponse(409, { code: 'conflict', detail: 'no compose run is in progress for this campaign' }),
    })
    await store.stop()
    expect(store.stopError).toBeNull()
    expect(store.stopping).toBe(false)
    live.push(ev.done('canceled'))
    live.close()
    await done
  })

  it('a stop that could not be sent says so, and can be pressed again', async () => {
    const { live, store, done } = await running()
    backend({ [COMPOSE]: () => live.response, [CANCEL]: () => problemResponse(500, { code: 'internal', detail: 'the request could not be processed; try again' }) })
    await store.stop()
    expect(store.stopError).toBe('The run could not be stopped: the request could not be processed; try again')
    expect(store.stopping).toBe(false)
    live.push(ev.done('canceled'))
    live.close()
    await done
  })

  it('has nothing to stop when nothing runs', async () => {
    const served = backend()
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.stop()
    expect(served.to(`/v1/campaigns/${CID}/compose/cancel`, 'POST')).toHaveLength(0)
  })
})

describe('refused before it starts (FE4 row 8)', () => {
  const refused = async (response: () => Response, kind: 'brief' | 'message' = 'brief') => {
    const served = backend({ [COMPOSE]: response })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    store.refineText = 'shorter'
    await store.compose(kind, kind === 'brief' ? BRIEF : 'shorter')
    return { served, store }
  }

  it('409 composing: another run holds the campaign, so this one never began, and the turn it would have been is not left in the thread', async () => {
    const { store } = await refused(() => problemResponse(409, { code: 'composing', detail: 'Claude is already working on this campaign; wait for it to finish' }))
    expect(store.problem).toMatchObject({ status: 409, code: 'composing' })
    expect(store.elsewhere).toBe(true)
    expect(store.recovering).toBe(true)
    expect(store.runs).toEqual([])
    expect(store.streaming).toBe(false)
  })

  it('keeps what was typed when the request was refused', async () => {
    const { store } = await refused(() => problemResponse(503, { code: 'busy', detail: 'too many compose runs are in progress' }, { 'Retry-After': '5' }), 'message')
    expect(store.refineText).toBe('shorter')
    expect(store.problem).toMatchObject({ status: 503, code: 'busy', retryAfter: 5 })
    expect(store.elsewhere).toBe(false)
  })

  it('422 conversation_exists: the server has a conversation, so this is refining from now on', async () => {
    const { store } = await refused(() => problemResponse(422, { code: 'conversation_exists', detail: 'this campaign already has a conversation; send a message to refine it' }))
    expect(store.hasConversation).toBe(true)
    expect(store.problem?.code).toBe('conversation_exists')
  })

  it('422 question_pending: Claude is waiting for an answer this page no longer has the question of', async () => {
    const { store } = await refused(() => problemResponse(422, { code: 'question_pending', detail: 'Claude is waiting for the answer to its question; send an answer' }), 'message')
    expect(store.hasConversation).toBe(true)
    expect(store.questionOpen).toBe(true)
    expect(store.last).toBeNull()
  })

  it('no connection at all: a network problem, nothing started', async () => {
    const served = backend({
      [COMPOSE]: () => {
        throw new TypeError('Failed to fetch')
      },
    })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    expect(store.problem?.code).toBe('network')
    expect(store.runs).toEqual([])
    expect(served.to(`/v1/campaigns/${CID}/compose`, 'POST')).toHaveLength(1)
  })
})

describe('a stream that stops (FE4 row 8)', () => {
  it('closing without a done event is a dropped connection: the run is kept as far as it got, and the page recovers by reading the campaign', async () => {
    const live = liveCompose()
    backend({ [COMPOSE]: () => live.response })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    const done = store.compose('brief', BRIEF)
    await flushPromises()
    live.push([ev.run(), ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'done'), ev.audience()])
    live.close()
    await done
    expect(store.cut).toBe(true)
    expect(store.problem?.code).toBe('stream_ended')
    expect(store.recovering).toBe(true)
    expect(store.streaming).toBe(false)
    expect(store.last?.audiences).toHaveLength(1)
  })

  it('a connection that breaks in the middle is the same', async () => {
    const live = liveCompose()
    backend({ [COMPOSE]: () => live.response })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    const done = store.compose('brief', BRIEF)
    await flushPromises()
    live.push(ev.run())
    await flushPromises()
    live.fail()
    await done
    expect(store.cut).toBe(true)
    expect(store.problem?.code).toBe('network')
  })

  it('a failure the server already reported is not a cut: the run failed, as it said', async () => {
    const live = liveCompose()
    backend({ [COMPOSE]: () => live.response })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    const done = store.compose('brief', BRIEF)
    await flushPromises()
    live.push([ev.run(), ev.error('crm_unavailable', 'The customer database is not reachable right now. Try again in a moment.')])
    live.close()
    await done
    expect(store.cut).toBe(false)
    expect(store.problem).toBeNull()
    expect(outcomeOf(store.last!)).toBe('crm_down')
  })
})

describe('retry: only when asked (FE4 row 8: never an automatic re-run, it spends tokens)', () => {
  it('re-runs the last request on request, and not by itself', async () => {
    let call = 0
    const served = backend({
      [COMPOSE]: () =>
        call++ === 0
          ? composeResponse([ev.run(), ev.step(1, 'count_audience', 'start'), ev.step(1, 'count_audience', 'error'), ev.error('crm_unavailable', 'x'), ev.done('failed')])
          : composeResponse(happyRun()),
    })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    expect(outcomeOf(store.last!)).toBe('crm_down')
    await flushPromises()
    vi.advanceTimersByTime(60_000)
    await flushPromises()
    expect(asked(served, 'POST', `/v1/campaigns/${CID}/compose`)).toBe(1)

    await store.retry()
    expect(asked(served, 'POST', `/v1/campaigns/${CID}/compose`)).toBe(2)
    expect(bodyOf(served, COMPOSE, 1)).toEqual({ brief: BRIEF })
    expect(store.proposal).not.toBeNull()
  })

  it('has nothing to repeat before the first run', async () => {
    const served = backend()
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.retry()
    expect(served.to(`/v1/campaigns/${CID}/compose`, 'POST')).toHaveLength(0)
  })
})

describe('opening a campaign (FE4 behaviour 3: a reload shows the brief and the latest saved proposal)', () => {
  it('a campaign with only a brief shows the brief and asks the crm nothing', async () => {
    const { served, store } = await opened()
    expect(store.loadStatus).toBe('ready')
    expect(store.brief).toBe(BRIEF)
    expect(store.saved).toBeNull()
    expect(store.hasConversation).toBe(false)
    expect(served.asked).toEqual([`GET /v1/campaigns/${CID}`])
  })

  it('a saved draft is shown with the server\'s own check of it, and its funnel and sample', async () => {
    const { served, store } = await opened({ [`/v1/campaigns/${CID}`]: () => savedCampaign() })
    await flushPromises()
    expect(bodyOf(served, `POST /v1/campaigns/${CID}/check`)).toEqual({})
    expect(store.saved).toMatchObject({ source: 'saved', worstCase: { sms_body: 121, email_subject: 53 }, version: 2 })
    expect(store.proposal).toBe(store.saved)
    expect(store.hasConversation).toBe(true)
    expect(store.funnel.status).toBe('ready')
    expect(store.sample.status).toBe('ready')
    expect(store.runs).toEqual([])
  })

  it('a draft whose check the crm could not answer is still shown, without numbers it was not given', async () => {
    const { store } = await opened({
      [`/v1/campaigns/${CID}`]: () => savedCampaign(),
      [`POST /v1/campaigns/${CID}/check`]: () => problemResponse(503, { code: 'unavailable', detail: 'x' }),
    })
    await flushPromises()
    expect(store.saved).toMatchObject({ worstCase: {}, sms: null })
    expect(store.saved?.copy.sms_body).toBe(SMS)
  })

  it('a campaign that something else is composing shows that, and reads nothing around it', async () => {
    const { served, store } = await opened({ [`/v1/campaigns/${CID}`]: () => savedCampaign({ composing: true }) })
    expect(store.elsewhere).toBe(true)
    expect(store.recovering).toBe(true)
    expect(store.problem?.code).toBe('composing')
    expect(served.asked).toEqual([`GET /v1/campaigns/${CID}`])
  })

  it('a campaign that is not there is an error of the page, in words', async () => {
    const served = backend({ [`/v1/campaigns/${CID}`]: () => problemResponse(404, { code: 'not_found', detail: 'no such campaign' }) })
    const store = useComposeStore()
    await store.open(CID)
    expect(store.loadStatus).toBe('error')
    expect(store.loadError?.status).toBe(404)
    expect(served.asked).toHaveLength(1)
  })

  it('opening the campaign it already holds does not read it again (the route changes under a run that has just begun)', async () => {
    const served = backend({ [COMPOSE]: () => composeResponse(happyRun()) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    await store.open(CID)
    expect(readsOf(served, `/v1/campaigns/${CID}`)).toHaveLength(0)
    expect(store.runs).toHaveLength(1)
  })

  it('opening another campaign starts clean', async () => {
    const other = '0190e000-0000-7000-8000-0000000000c2'
    backend({ [COMPOSE]: () => composeResponse(happyRun()), [`/v1/campaigns/${other}`]: () => campaignOf({ id: other, brief: 'Another' }) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    await store.open(other)
    expect(store.campaignId).toBe(other)
    expect(store.runs).toEqual([])
    expect(store.proposal).toBeNull()
    expect(store.brief).toBe('Another')
    expect(store.funnel.status).toBe('idle')
  })

  it('openNew forgets the campaign and starts a brief, with whatever the link brought', async () => {
    backend({ [COMPOSE]: () => composeResponse(happyRun()) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    store.openNew('From the link')
    expect(store.campaignId).toBeNull()
    expect(store.campaign).toBeNull()
    expect(store.runs).toEqual([])
    expect(store.brief).toBe('From the link')
    expect(store.loadStatus).toBe('idle')
  })
})

describe('leaving and coming back', () => {
  it('leaving mid-run closes the connection (the run goes on at the server), and coming back reads the campaign instead of showing half a run', async () => {
    const live = liveCompose()
    let composing = true
    const served = backend({ [COMPOSE]: (_url, init) => live.bind(init?.signal), [`/v1/campaigns/${CID}`]: () => campaignOf({ composing }) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    const done = store.compose('brief', BRIEF)
    await flushPromises()
    live.push([ev.run(), ev.step(1, 'count_audience', 'start')])
    await flushPromises()
    const signal = served.mock.mock.calls.find(([url]) => String(url).endsWith('/compose'))?.[1]?.signal as AbortSignal
    expect(signal.aborted).toBe(false)

    store.leave()
    await done
    expect(signal.aborted).toBe(true)
    expect(store.streaming).toBe(false)
    // An aborted read is the page's own doing: it is neither a dropped connection nor a failure.
    expect(store.cut).toBe(false)
    expect(store.problem).toBeNull()

    await store.open(CID)
    expect(readsOf(served, `/v1/campaigns/${CID}`)).toHaveLength(1)
    expect(store.elsewhere).toBe(true)
    expect(store.runs).toEqual([])
    composing = false
  })

  it('leaving when nothing runs still means coming back reads the campaign again: the draft may have been edited meanwhile (in the review)', async () => {
    const served = backend({ [COMPOSE]: () => composeResponse(happyRun()), [`/v1/campaigns/${CID}`]: () => savedCampaign({ version: 3, sms_body: 'Edited in review' }) })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    await store.compose('brief', BRIEF)
    store.leave()
    await store.open(CID)
    expect(readsOf(served, `/v1/campaigns/${CID}`)).toHaveLength(1)
    expect(store.saved?.copy.sms_body).toBe('Edited in review')
    expect(store.proposal).toBe(store.saved)
    expect(store.runs).toEqual([])
  })
})

describe('refresh: the Reload of a dropped connection or a run held elsewhere', () => {
  it('while the campaign is still being composed it keeps waiting', async () => {
    const { store } = await opened({ [`/v1/campaigns/${CID}`]: () => savedCampaign({ composing: true }) })
    await store.refresh()
    expect(store.elsewhere).toBe(true)
    expect(store.recovering).toBe(true)
  })

  it('once it is done it shows what was saved, and the notice goes away', async () => {
    let composing = true
    const live = liveCompose()
    const served = backend({
      [COMPOSE]: () => live.response,
      [`/v1/campaigns/${CID}`]: () => (composing ? savedCampaign({ composing: true }) : savedCampaign()),
    })
    const store = useComposeStore()
    await store.createCampaign(BRIEF)
    const run = store.compose('brief', BRIEF)
    await flushPromises()
    live.push([ev.run(), ev.step(1, 'count_audience', 'start')])
    live.close()
    await run
    expect(store.cut).toBe(true)

    await store.refresh()
    expect(store.cut).toBe(true) // still composing: nothing to show yet
    composing = false
    await store.refresh()
    await flushPromises()
    expect(store.cut).toBe(false)
    expect(store.elsewhere).toBe(false)
    expect(store.problem).toBeNull()
    expect(store.saved?.source).toBe('saved')
    expect(store.runs).toEqual([])
    expect(served.to(`/v1/campaigns/${CID}/funnel`)).toHaveLength(1)
  })

  it('when the run ended without saving anything, the brief is what is left, and Draft it is possible again', async () => {
    const { store } = await opened({ [`/v1/campaigns/${CID}`]: () => campaignOf({ composing: true }) })
    expect(store.elsewhere).toBe(true)
    backend({ [`/v1/campaigns/${CID}`]: () => campaignOf() })
    await store.refresh()
    expect(store.elsewhere).toBe(false)
    expect(store.saved).toBeNull()
    expect(store.hasSaved).toBe(false)
  })
})

describe('the insight can be read again', () => {
  it('loadInsights reads nothing without a rule', async () => {
    const { served, store } = await opened()
    await store.loadInsights()
    expect(served.to(`/v1/campaigns/${CID}/funnel`)).toHaveLength(0)
  })

  it('a sample customer\'s first name is what the tapes are shown for', async () => {
    const { store } = await opened({
      [`/v1/campaigns/${CID}`]: () => savedCampaign(),
      [`/v1/campaigns/${CID}/sample`]: () => sampleOf([customer({ first_name: 'Zeynep' })]),
    })
    await flushPromises()
    expect(store.sample.data?.customers[0]?.first_name).toBe('Zeynep')
  })
})

