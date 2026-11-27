import type { RouteLocationRaw } from 'vue-router'

export interface Crumb {
  label: string
  /** Present when the crumb is a link. */
  to?: RouteLocationRaw
  /** The page the visitor is on. */
  current?: true
}

// Until a screen knows the campaign's name, the id's first group stands in for it.
const short = (id: unknown) => String(id ?? '').slice(0, 8)

const LABEL: Record<string, string> = {
  new: 'New campaign',
  compose: 'Compose',
  review: 'Review',
  approve: 'Approve',
  live: 'Live send',
  report: 'Report',
}

/** The breadcrumb trail of a route in the app shell. Unknown routes have none. */
export function crumbsFor(name: string, params: Record<string, unknown>): Crumb[] {
  const list: Crumb = { label: 'Campaigns', to: { name: 'campaigns' } }
  switch (name) {
    case 'campaigns':
      return [{ label: 'Campaigns', current: true }]
    case 'system':
      return [{ label: 'System', current: true }]
    case 'new':
      return [list, { label: LABEL.new as string, current: true }]
    case 'compose':
    case 'review':
    case 'approve':
    case 'live':
    case 'report':
      return [list, { label: `Campaign ${short(params.id)}` }, { label: LABEL[name] as string, current: true }]
    case 'message':
      return [
        list,
        { label: `Campaign ${short(params.id)}`, to: { name: 'live', params: { id: String(params.id) } } },
        { label: `Message ${short(params.mid)}`, current: true },
      ]
    default:
      return []
  }
}
