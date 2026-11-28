import { request } from './request'
import type {
  AppInfo,
  Campaign,
  CampaignList,
  Check,
  ComposeCancel,
  ComposeRuns,
  DemoCredentials,
  DraftPatch,
  DraftSave,
  Funnel,
  MessageDetail,
  MessageList,
  MessageQuery,
  ProposalAnswer,
  ProviderStats,
  RunStats,
  Sample,
  Session,
  SystemStatus,
} from './types'

// One function per route of the backend, in the order of docs/plan/frontend-plan.md §2.
// Ids go through encodeURIComponent: they are uuids today, but a path built from
// a value must never be able to climb out of its segment.
const seg = encodeURIComponent
const campaignPath = (id: string) => `/v1/campaigns/${seg(id)}`

// Session. A 401 here is an answer (not signed in, wrong password), not a lost
// session, so it must not trigger the redirect to /signin.
export const whoami = (signal?: AbortSignal) =>
  request<Session>('/v1/session', { onUnauthorized: 'ignore', signal })

export const signIn = (username: string, password: string) =>
  request<Session>('/v1/session', { method: 'POST', body: { username, password }, onUnauthorized: 'ignore' })

/**
 * The demo account the api offers for the sign-in form, or null. The route exists only when the demo
 * stack turns it on, so a 404 (and every other failure, or an answer of the wrong shape) just means
 * "nothing to pre-fill": this never throws to the screen.
 */
export async function getDemoCredentials(signal?: AbortSignal): Promise<DemoCredentials | null> {
  try {
    const got = await request<Partial<DemoCredentials> | null>('/v1/session/demo', { onUnauthorized: 'ignore', signal })
    return typeof got?.username === 'string' && typeof got.password === 'string' ? { username: got.username, password: got.password } : null
  } catch {
    return null
  }
}

export const signOut = () => request<void>('/v1/session', { method: 'DELETE', onUnauthorized: 'ignore' })

// The app and the services.
export const getApp = (signal?: AbortSignal) => request<AppInfo>('/v1/app', { signal })
export const getSystem = (signal?: AbortSignal) => request<SystemStatus>('/v1/system', { signal })

// Campaigns.
export const listCampaigns = (q: { limit?: number; before?: string } = {}, signal?: AbortSignal) =>
  request<CampaignList>('/v1/campaigns', { query: q, signal })

export const createCampaign = (brief: string) => request<Campaign>('/v1/campaigns', { method: 'POST', body: { brief } })

export const getCampaign = (id: string, signal?: AbortSignal) => request<Campaign>(campaignPath(id), { signal })

export const patchCampaign = (id: string, edit: DraftSave) =>
  request<Campaign>(campaignPath(id), { method: 'PATCH', body: edit })

/** The dry run behind the live counters: never saves. */
export const checkCampaign = (id: string, edit: DraftPatch, signal?: AbortSignal) =>
  request<Check>(`${campaignPath(id)}/check`, { method: 'POST', body: edit, signal })

/**
 * Signs the campaign. Without `sendAt` it is sent now (202, `approving`); with an RFC 3339 `sendAt` it
 * is scheduled (202, `scheduled`). The key is left out, not null, when there is no time: the backend
 * reads a present key as a schedule.
 */
export const approveCampaign = (id: string, version: number, sendAt?: string) =>
  request<Campaign>(`${campaignPath(id)}/approve`, { method: 'POST', body: sendAt === undefined ? { version } : { version, send_at: sendAt } })

/** Takes a scheduled campaign back to an unapproved draft; 409 unless it is scheduled at exactly this version. */
export const unscheduleCampaign = (id: string, version: number) =>
  request<Campaign>(`${campaignPath(id)}/unschedule`, { method: 'POST', body: { version } })

// The Stop button of the compose screen. The run is started with composeStream (compose.ts); this
// stops it, and it answers 409 `conflict` when no run of this campaign is live on the server.
export const cancelCompose = (id: string) => request<ComposeCancel>(`${campaignPath(id)}/compose/cancel`, { method: 'POST' })

// Messages.
export const listMessages = (id: string, q: MessageQuery = {}, signal?: AbortSignal) =>
  request<MessageList>(`${campaignPath(id)}/messages`, { query: { ...q }, signal })

export const getMessage = (id: string, messageId: string, signal?: AbortSignal) =>
  request<MessageDetail>(`${campaignPath(id)}/messages/${seg(messageId)}`, { signal })

export const getProviderStats = (id: string, signal?: AbortSignal) =>
  request<ProviderStats>(`${campaignPath(id)}/provider-stats`, { signal })

// The insight routes (T13): where the audience narrows, a few real recipients, and how a run went.
export const getFunnel = (id: string, signal?: AbortSignal) => request<Funnel>(`${campaignPath(id)}/funnel`, { signal })

export const getSample = (id: string, limit?: number, signal?: AbortSignal) =>
  request<Sample>(`${campaignPath(id)}/sample`, { query: { limit }, signal })

export const getCampaignStats = (id: string, signal?: AbortSignal) => request<RunStats>(`${campaignPath(id)}/stats`, { signal })

// The draft Claude last proposed, which the marketer's own edits do not change (T15).
export const getProposal = (id: string, signal?: AbortSignal) => request<ProposalAnswer>(`${campaignPath(id)}/proposal`, { signal })

// How each compose run went and what it cost: the report's account of how the campaign was drafted (T15).
export const getComposeRuns = (id: string, signal?: AbortSignal) => request<ComposeRuns>(`${campaignPath(id)}/runs`, { signal })
