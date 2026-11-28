import * as api from '@/api'
import { ApiError, ClientCode, type Campaign } from '@/api'

/** What cancelling a schedule came to. `changed`: it is no longer scheduled (it started, or was cancelled elsewhere). */
export type Unscheduled =
  | { kind: 'draft'; campaign: Campaign }
  | { kind: 'changed'; campaign: Campaign | null }
  | { kind: 'failed'; error: ApiError }

const asApiError = (e: unknown): ApiError => (e instanceof ApiError ? e : new ApiError({ status: 0, code: ClientCode.Network }))

/**
 * Cancels a schedule (`POST …/unschedule`). The server accepts it only for the version the marketer
 * was looking at, and it refuses with a 409 once the campaign has started, which is the race between
 * the cancel and the clock decided in one place. A screen that has the campaign passes its version;
 * a list row has none (the list carries no version), so the campaign is read first, and what is read
 * must still be scheduled for the cancel to be sent at all.
 */
export async function cancelSchedule(id: string, version?: number): Promise<Unscheduled> {
  let at = version
  if (at === undefined) {
    let got: Campaign
    try {
      got = await api.getCampaign(id)
    } catch (e) {
      return { kind: 'failed', error: asApiError(e) }
    }
    if (got.status !== 'scheduled') return { kind: 'changed', campaign: got }
    at = got.version
  }
  try {
    return { kind: 'draft', campaign: await api.unscheduleCampaign(id, at) }
  } catch (e) {
    const error = asApiError(e)
    if (error.status !== 409) return { kind: 'failed', error }
    try {
      return { kind: 'changed', campaign: await api.getCampaign(id) }
    } catch {
      return { kind: 'changed', campaign: null }
    }
  }
}
