// What the review and approve screens read, as the backend answers it: Claude's last proposal, the
// draft's problems, and a backend whose PATCH behaves like the real one (it echoes the edit with the
// next version). Built on the compose fixtures, so the two screens talk about the same campaign.
import type { AppInfo, Campaign, Check, DraftSave, Issue, Proposal, ProposalAnswer, Warning } from '@/api'
import { BODY, CART_DESCRIPTION, CART_RULE, checkOf, CID, customer, sampleOf, savedCampaign, SMS, SUBJECT } from './composeFixtures'
import { appInfo } from './fixtures'
import { jsonResponse, problemResponse } from './helpers'
import { serve, type Handler, type Served } from './serve'

export { CID }

export const PATH = `/v1/campaigns/${CID}`

export const proposalOf = (over: Partial<Proposal> = {}): Proposal => ({
  name: 'Sepet hatırlatma (İstanbul) · %30',
  rule: CART_RULE,
  rule_description: CART_DESCRIPTION,
  sms_body: SMS,
  email_subject: SUBJECT,
  email_body: BODY,
  language: null,
  alt_language: null,
  alt_sms_body: null,
  alt_email_subject: null,
  alt_email_body: null,
  ...over,
})
export const proposalAnswer = (over: Partial<Proposal> = {}): ProposalAnswer => ({ proposal: proposalOf(over) })
export const NO_PROPOSAL: ProposalAnswer = { proposal: null }

export const issue = (field: string, code: string, message: string): Issue => ({ field, code, message })
export const warning = (code: string, message: string): Warning => ({ code, message })

/** The server's own wording for a copy that is too long for its longest first name (internal/content/validate.go). */
export const TOO_LONG_SMS = issue('sms_body', 'too_long_worst_case', 'sms body could reach 163 characters for the recipients with the longest values, over the limit of 160')

/** A refused draft, as problems.go writes it: a 422 with the issues and warnings. */
export const invalidDraft = (issues: Issue[], warnings: Warning[] = []): Response =>
  problemResponse(422, { code: 'invalid_draft', detail: 'the draft has problems; nothing was saved', issues, warnings })

export const conflict = (): Response =>
  problemResponse(409, { code: 'conflict', detail: 'the campaign changed or is no longer a draft; reload it and try again' })

/** A failing check, the way the API answers it for an over-long SMS. */
export const failingCheck = (issues: Issue[] = [TOO_LONG_SMS], over: Partial<Check> = {}): Check =>
  checkOf({ ok: false, issues, worst_case: { sms_body: 163, email_subject: 53 }, sms: { encoding: 'UCS-2', parts: 3, chars: 163 }, ...over })

/** What PATCH does to a campaign: the edit applied, the version one higher. */
export function patched(c: Campaign, edit: DraftSave): Campaign {
  const { version: _version, ...fields } = edit
  return { ...c, ...fields, version: c.version + 1 }
}

export interface DraftBackend {
  served: Served
  /** The campaign as the server holds it now; a test can replace it between requests. */
  server: { campaign: Campaign }
}

/**
 * The backend of the review: GET and PATCH on one campaign that really changes, the check, the
 * sample and the proposal. Anything a test does not plan for fails loudly.
 */
export function draftBackend(extra: Record<string, Handler> = {}, campaign: Campaign = savedCampaign()): DraftBackend {
  const server = { campaign }
  const served = serve({
    [PATH]: () => server.campaign,
    [`PATCH ${PATH}`]: (_u, init) => {
      server.campaign = patched(server.campaign, JSON.parse(String(init?.body)) as DraftSave)
      return server.campaign
    },
    [`POST ${PATH}/check`]: () => checkOf(),
    [`${PATH}/sample`]: () => sampleOf([customer(), customer({ first_name: 'Mert', last_initial: 'A', email: 'm***@example.com', email_consent: false }), customer({ first_name: 'Gülşahnur', last_initial: 'Y', email: 'g***@example.com' })]),
    [`${PATH}/proposal`]: () => proposalAnswer(),
    ...extra,
  })
  return { served, server }
}

/** A response that is held until the test lets it go, and that fails like a real fetch when the request was aborted meanwhile. */
export function held<T>(init: RequestInit | undefined): { handler: Promise<Response>; release: (body: T, status?: number) => void } {
  let release!: (body: T, status?: number) => void
  const handler = new Promise<Response>((resolve, reject) => {
    release = (body, status = 200) => {
      if (init?.signal?.aborted) reject(new DOMException('The operation was aborted.', 'AbortError'))
      else resolve(jsonResponse(body, status))
    }
    init?.signal?.addEventListener('abort', () => reject(new DOMException('The operation was aborted.', 'AbortError')))
  })
  return { handler, release }
}

// --- the sign-off ------------------------------------------------------------------------------------

/** What the server answers a signature with (202): the campaign approving, with who approved it and when. */
export const approvedCampaign = (over: Partial<Campaign> = {}): Campaign =>
  savedCampaign({ status: 'approving', version: 3, approved_by: 'Elif K.', approved_at: '2026-11-27T12:00:05Z', ...over })

/** What the server answers to an approve with a `send_at`: signed, and waiting for its time (D-023). */
export const scheduledCampaign = (over: Partial<Campaign> = {}): Campaign =>
  savedCampaign({ status: 'scheduled', version: 3, approved_by: 'Elif K.', approved_at: '2026-11-27T12:00:05Z', send_at: '2026-11-27T14:00:00Z', ...over })

export const UNSCHEDULE = `POST ${PATH}/unschedule`

/** A campaign that cannot be approved as it stands, as approve.go writes it: the issues, the rule's issues and a reason. */
export const notApprovable = (issues: Issue[], ruleIssues: Issue[] = [], reason = ''): Response =>
  problemResponse(422, { code: 'not_approvable', detail: 'the campaign cannot be approved as it stands', issues, rule_issues: ruleIssues, reason })

export const APPROVE = `POST ${PATH}/approve`

/** The backend of the sign-off: the campaign, the server's check of it, and an approval that works unless a test says otherwise. */
export function approveBackend(extra: Record<string, Handler> = {}, campaign: Campaign = savedCampaign(), app: AppInfo = appInfo()): DraftBackend {
  const server = { campaign }
  const served = serve({
    '/v1/app': () => app,
    [PATH]: () => server.campaign,
    [`POST ${PATH}/check`]: () => checkOf(),
    [APPROVE]: () => jsonResponse(approvedCampaign(), 202),
    ...extra,
  })
  return { served, server }
}
