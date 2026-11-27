import type { Snapshot } from './types'

export type LiveState = 'connecting' | 'open' | 'lost'

export interface LiveHandle {
  close(): void
}

/** Consecutive errors after which the page says the connection is lost. */
const LOST_AFTER = 3

/**
 * Follows a campaign's status (GET .../live, server-sent events) and reports
 * each snapshot. This one is a GET, so EventSource fits and the session cookie
 * rides along on its own.
 *
 * Reconnecting is the browser's job and it is good at it, so we do not
 * reconnect ourselves. What the browser cannot do is tell the marketer: after
 * three errors in a row `onState('lost')` fires (and `'open'` again if it
 * recovers), so the dashboard can say its numbers are stale instead of looking
 * frozen. A non-200 answer (a 401, a 404) makes the browser give up for good
 * with no retry, so that case is reported as lost at once.
 */
export function liveStream(
  campaignId: string,
  onSnapshot: (snapshot: Snapshot) => void,
  onState?: (state: LiveState) => void,
): LiveHandle {
  let closed = false
  let errors = 0
  let state: LiveState | null = null

  const setState = (next: LiveState) => {
    if (closed || next === state) return
    state = next
    onState?.(next)
  }

  const source = new EventSource(`/v1/campaigns/${encodeURIComponent(campaignId)}/live`)
  setState('connecting')

  source.onopen = () => {
    errors = 0
    setState('open')
  }

  source.addEventListener('status', (event) => {
    if (closed) return
    let snapshot: Snapshot
    try {
      snapshot = JSON.parse(event.data) as Snapshot
    } catch {
      // One torn frame must not blind the dashboard: the next push, at most a
      // heartbeat away, carries the whole state again.
      return
    }
    errors = 0
    setState('open')
    onSnapshot(snapshot)
  })

  source.onerror = () => {
    if (closed) return
    errors++
    if (source.readyState === EventSource.CLOSED || errors >= LOST_AFTER) setState('lost')
  }

  return {
    close() {
      closed = true
      source.close()
    },
  }
}
