import { request } from './request'
import type {
  AppInfo,
  Campaign,
  CampaignList,
  Check,
  DraftPatch,
  DraftSave,
  MessageDetail,
  MessageList,
  MessageQuery,
  ProviderStats,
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

export const approveCampaign = (id: string, version: number) =>
  request<Campaign>(`${campaignPath(id)}/approve`, { method: 'POST', body: { version } })

// Messages.
export const listMessages = (id: string, q: MessageQuery = {}, signal?: AbortSignal) =>
  request<MessageList>(`${campaignPath(id)}/messages`, { query: { ...q }, signal })

export const getMessage = (id: string, messageId: string, signal?: AbortSignal) =>
  request<MessageDetail>(`${campaignPath(id)}/messages/${seg(messageId)}`, { signal })

export const getProviderStats = (id: string, signal?: AbortSignal) =>
  request<ProviderStats>(`${campaignPath(id)}/provider-stats`, { signal })
