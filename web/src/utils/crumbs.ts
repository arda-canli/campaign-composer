import type { RouteLocationRaw } from 'vue-router'
import { defineMessages } from '@/i18n'

export interface Crumb {
  label: string
  /** Present when the crumb is a link. */
  to?: RouteLocationRaw
  /** The page the visitor is on. */
  current?: true
}

// Until a screen knows the campaign's name, the id's first group stands in for it.
const short = (id: unknown) => String(id ?? '').slice(0, 8)

const m = defineMessages(
  {
    campaigns: 'Campaigns',
    health: 'Health',
    campaign: (id: string) => `Campaign ${id}`,
    message: (id: string) => `Message ${id}`,
    label: { new: 'New campaign', compose: 'Compose', review: 'Review', approve: 'Approve', live: 'Live send', report: 'Report' },
  },
  {
    campaigns: 'Kampanyalar',
    health: 'Sistem durumu',
    campaign: (id: string) => `Kampanya ${id}`,
    message: (id: string) => `Mesaj ${id}`,
    label: { new: 'Yeni kampanya', compose: 'Oluştur', review: 'İncele', approve: 'Onayla', live: 'Canlı gönderim', report: 'Rapor' },
  },
)

/** The breadcrumb trail of a route in the app shell. Unknown routes have none. */
export function crumbsFor(name: string, params: Record<string, unknown>): Crumb[] {
  const list: Crumb = { label: m().campaigns, to: { name: 'campaigns' } }
  switch (name) {
    case 'campaigns':
      return [{ label: m().campaigns, current: true }]
    case 'system':
      return [{ label: m().health, current: true }]
    case 'new':
      return [list, { label: m().label.new, current: true }]
    case 'compose':
    case 'review':
    case 'approve':
    case 'live':
    case 'report':
      return [list, { label: m().campaign(short(params.id)) }, { label: m().label[name], current: true }]
    case 'message':
      return [
        list,
        { label: m().campaign(short(params.id)), to: { name: 'live', params: { id: String(params.id) } } },
        { label: m().message(short(params.mid)), current: true },
      ]
    default:
      return []
  }
}
